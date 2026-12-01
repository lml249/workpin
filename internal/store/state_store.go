package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"workpin/internal/core"
)

const (
	mainStateFileName    = "data.json"
	tmpStateFileName     = "data.json.tmp"
	backupDirName        = "backups"
	defaultMaxBackups    = 5
	defaultBackupInteval = 10 * time.Minute
)

// LoadResult 描述 StateStore.Open 启动加载或自愈的结果。
type LoadResult struct {
	Fresh          bool
	Recovered      bool
	ReadOnlyRepair bool
	BackupFile     string
	CorruptCopy    string
	Notice         string
}

type storeOptions struct {
	maxBackups     int
	backupInterval time.Duration
	hooks          ioHooks
}

// Option 用于配置 StateStore 行为。
type Option func(*storeOptions)

// WithMaxBackups 设置 backups 目录最多保留的历史备份份数（默认 5）。
func WithMaxBackups(n int) Option {
	return func(o *storeOptions) {
		if n >= 0 {
			o.maxBackups = n
		}
	}
}

// WithBackupInterval 设置滚动备份的最小时间间隔（默认 10 分钟；设为 0 时每次覆盖合法主文件均备份）。
func WithBackupInterval(d time.Duration) Option {
	return func(o *storeOptions) {
		if d >= 0 {
			o.backupInterval = d
		}
	}
}

// ioHooks 仅用于同包单元测试在关键落盘节点注入故障。
type ioHooks struct {
	writeTmp func(path string, data []byte) error
	syncTmp  func(f *os.File) error
	backup   func(src, dst string) error
	replace  func(from, to string) error
}

func withIOHooks(h ioHooks) Option {
	return func(o *storeOptions) {
		o.hooks = h
	}
}

// StateStore 负责 data.json 的串行读写、原子持久化、滚动备份与损坏自愈。
type StateStore struct {
	mu              sync.Mutex
	dirLock         *DirLock
	dir             string
	mainPath        string
	tmpPath         string
	backupDir       string
	maxBackups      int
	backupInterval  time.Duration
	hooks           ioHooks
	committed       *core.State
	lastBackupAt    time.Time
	readOnlyRepair  bool
	closed          bool
	lastNonFatalErr error
}

// Open 打开指定数据目录的 StateStore，默认获取并持有该目录的跨进程独占锁（DirLock）。
// 若目录已被其他实例锁定，直接返回 ErrDirLocked。
// 若主文件损坏或缺失但存在合法备份，自动自愈恢复；若主文件损坏且无任何合法备份，进入只读修复模式。
func Open(dir string, now time.Time, opts ...Option) (*StateStore, LoadResult, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, LoadResult{}, errors.New("数据目录路径不能为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, LoadResult{}, fmt.Errorf("创建数据目录失败: %w", err)
	}

	lock, err := AcquireDirLock(dir)
	if err != nil {
		return nil, LoadResult{}, err
	}
	keepLock := false
	defer func() {
		if !keepLock {
			_ = lock.Release()
		}
	}()

	cfg := storeOptions{
		maxBackups:     defaultMaxBackups,
		backupInterval: defaultBackupInteval,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	s := &StateStore{
		dirLock:        lock,
		dir:            dir,
		mainPath:       filepath.Join(dir, mainStateFileName),
		tmpPath:        filepath.Join(dir, tmpStateFileName),
		backupDir:      filepath.Join(dir, backupDirName),
		maxBackups:     cfg.maxBackups,
		backupInterval: cfg.backupInterval,
		hooks:          cfg.hooks,
		committed:      core.NewEmptyState(),
	}

	raw, err := os.ReadFile(s.mainPath)
	if err == nil {
		st, parseErr := parseAndValidateState(raw)
		if parseErr == nil {
			s.committed = st
			keepLock = true
			return s, LoadResult{}, nil
		}

		// 主文件存在但损坏：先完整保留现场，绝不抹除。
		corruptPath, copyErr := preserveCorruptFile(s.dir, raw, now)
		if copyErr != nil {
			return nil, LoadResult{}, fmt.Errorf("主数据文件损坏且保留损坏副本失败: %w", copyErr)
		}

		recoveredState, backupPath, found := s.findLatestValidBackup()
		if !found {
			s.readOnlyRepair = true
			s.committed = core.NewEmptyState()
			res := LoadResult{
				ReadOnlyRepair: true,
				CorruptCopy:    corruptPath,
				Notice: fmt.Sprintf(
					"主数据文件已损坏且未找到可用备份，已保留损坏原件至 %s 并进入只读修复模式，禁止写入以防止数据被覆盖。",
					filepath.Base(corruptPath),
				),
			}
			keepLock = true
			return s, res, fmt.Errorf("%w: 原始解析错误: %v", ErrCorruptNoBackup, parseErr)
		}

		if err := s.writeMainAtomicWithoutBackup(recoveredState); err != nil {
			return nil, LoadResult{}, fmt.Errorf("从备份 %s 写回主文件失败: %w", filepath.Base(backupPath), err)
		}
		s.committed = recoveredState
		res := LoadResult{
			Recovered:   true,
			BackupFile:  backupPath,
			CorruptCopy: corruptPath,
			Notice: fmt.Sprintf(
				"检测到数据文件损坏，已保留原件至 %s，并自动从备份 %s 恢复。",
				filepath.Base(corruptPath),
				filepath.Base(backupPath),
			),
		}
		keepLock = true
		return s, res, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, LoadResult{}, fmt.Errorf("读取主数据文件失败: %w", err)
	}

	// 主文件不存在：检查 backups/ 是否有合法备份可自愈恢复。
	recoveredState, backupPath, found := s.findLatestValidBackup()
	if found {
		if err := s.writeMainAtomicWithoutBackup(recoveredState); err != nil {
			return nil, LoadResult{}, fmt.Errorf("主文件缺失，从备份 %s 写回主文件失败: %w", filepath.Base(backupPath), err)
		}
		s.committed = recoveredState
		res := LoadResult{
			Recovered:  true,
			BackupFile: backupPath,
			Notice:     fmt.Sprintf("检测到主数据文件缺失，已自动从备份 %s 恢复。", filepath.Base(backupPath)),
		}
		keepLock = true
		return s, res, nil
	}

	// 空目录首次打开，无主文件且无可用备份。
	s.committed = core.NewEmptyState()
	keepLock = true
	return s, LoadResult{Fresh: true}, nil
}

// Close 幂等标记关闭并释放 StateStore 持有的目录独占锁。
func (s *StateStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.dirLock == nil {
		return nil
	}
	lock := s.dirLock
	s.dirLock = nil
	return lock.Release()
}

// StateSnapshot 返回当前已提交状态的深拷贝，防止调用方绕过锁直接污染内存镜像。
func (s *StateStore) StateSnapshot() *core.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneState(s.committed)
}

// ReadOnlyRepair 返回当前是否处于只读修复模式。
func (s *StateStore) ReadOnlyRepair() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readOnlyRepair
}

// LastNonFatalError 返回最近一次非致命告警（如旧备份清理失败）。
func (s *StateStore) LastNonFatalError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastNonFatalErr
}

// Save 原子持久化传入状态。失败时保持最后一次已提交内存态与磁盘主文件原样不变。
func (s *StateStore) Save(state *core.State, now time.Time) error {
	if state == nil {
		return errors.New("保存状态不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrStoreClosed
	}
	if s.readOnlyRepair {
		return ErrReadOnlyRepair
	}

	candidate := cloneState(state)
	return s.commitLocked(candidate, now)
}

// Update 在持锁状态下对当前已提交状态深拷贝后交给 fn 修改并原子持久化。
// 若 fn 返回错误或落盘失败，保持最后一次已提交内存状态与磁盘 data.json 原样不变。
func (s *StateStore) Update(now time.Time, fn func(*core.State) error) error {
	if fn == nil {
		return errors.New("更新回调函数不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrStoreClosed
	}
	if s.readOnlyRepair {
		return ErrReadOnlyRepair
	}

	candidate := cloneState(s.committed)
	if err := fn(candidate); err != nil {
		return err
	}
	return s.commitLocked(candidate, now)
}

func (s *StateStore) commitLocked(candidate *core.State, now time.Time) error {
	normalizeState(candidate)
	candidate.SchemaVersion = core.StateSchemaVersion
	candidate.UpdatedAt = now.Format(time.RFC3339)

	encoded, err := marshalState(candidate)
	if err != nil {
		return err
	}

	// 1 & 2. 写入同目录临时文件 data.json.tmp 并 Sync 刷盘后 Close。
	if err := s.writeAndSyncTmp(encoded); err != nil {
		_ = os.Remove(s.tmpPath)
		return err
	}

	// 3. 滚动备份：若现有 data.json 存在且内容合法，且满足备份触发条件，原子写入 backups/。
	//    写备份前先比对最新一份合法备份内容哈希，内容相同则无需重复写入。
	didBackup := false
	createdBackupPath := ""
	if s.maxBackups > 0 && s.shouldBackupLocked(now) {
		if existingRaw, readErr := os.ReadFile(s.mainPath); readErr == nil {
			if _, validErr := parseAndValidateState(existingRaw); validErr == nil {
				existingHash := sha256.Sum256(existingRaw)
				if !s.latestValidBackupMatchesHash(existingHash) {
					if mkErr := os.MkdirAll(s.backupDir, 0o755); mkErr != nil {
						_ = os.Remove(s.tmpPath)
						return fmt.Errorf("创建备份目录失败: %w", mkErr)
					}
					dstPath := nextBackupPath(s.backupDir, now)
					if err := s.writeBackup(existingRaw, dstPath); err != nil {
						_ = os.Remove(s.tmpPath)
						return fmt.Errorf("写入滚动备份失败: %w", err)
					}
					createdBackupPath = dstPath
					didBackup = true
				}
			}
		}
	}

	// 4. 原子替换主文件。若替换失败，立即清理本次刚创建的备份文件，防止重试挤掉历史备份。
	replaceFn := atomicReplace
	if s.hooks.replace != nil {
		replaceFn = s.hooks.replace
	}
	if err := replaceFn(s.tmpPath, s.mainPath); err != nil {
		_ = os.Remove(s.tmpPath)
		if createdBackupPath != "" {
			_ = os.Remove(createdBackupPath)
		}
		return err
	}

	// 提交内存镜像。
	s.committed = candidate
	if didBackup {
		s.lastBackupAt = now
	}

	// 5. 滚动清理超出 maxBackups 的旧备份（清理失败不回滚已提交主文件）。
	if s.maxBackups > 0 {
		if pruneErr := s.pruneOldBackupsLocked(); pruneErr != nil {
			s.lastNonFatalErr = pruneErr
		} else {
			s.lastNonFatalErr = nil
		}
	}

	return nil
}

func (s *StateStore) writeMainAtomicWithoutBackup(st *core.State) error {
	candidate := cloneState(st)
	normalizeState(candidate)
	candidate.SchemaVersion = core.StateSchemaVersion

	encoded, err := marshalState(candidate)
	if err != nil {
		return err
	}
	if err := s.writeAndSyncTmp(encoded); err != nil {
		_ = os.Remove(s.tmpPath)
		return err
	}
	replaceFn := atomicReplace
	if s.hooks.replace != nil {
		replaceFn = s.hooks.replace
	}
	if err := replaceFn(s.tmpPath, s.mainPath); err != nil {
		_ = os.Remove(s.tmpPath)
		return err
	}
	return nil
}

func (s *StateStore) writeAndSyncTmp(data []byte) error {
	if s.hooks.writeTmp != nil {
		if err := s.hooks.writeTmp(s.tmpPath, data); err != nil {
			return fmt.Errorf("写入临时文件失败: %w", err)
		}
		if s.hooks.syncTmp != nil {
			f, err := os.OpenFile(s.tmpPath, os.O_RDWR, 0o600)
			if err != nil {
				return fmt.Errorf("打开临时文件准备刷盘失败: %w", err)
			}
			syncErr := s.hooks.syncTmp(f)
			closeErr := f.Close()
			if syncErr != nil {
				return fmt.Errorf("临时文件刷盘失败: %w", syncErr)
			}
			if closeErr != nil {
				return fmt.Errorf("关闭临时文件失败: %w", closeErr)
			}
		}
		return nil
	}

	f, err := os.OpenFile(s.tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("写入临时文件失败: %w", err)
	}

	if s.hooks.syncTmp != nil {
		if err := s.hooks.syncTmp(f); err != nil {
			_ = f.Close()
			return fmt.Errorf("临时文件刷盘失败: %w", err)
		}
	} else {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return fmt.Errorf("临时文件刷盘失败: %w", err)
		}
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	return nil
}

func (s *StateStore) writeBackup(raw []byte, dstPath string) error {
	if s.hooks.backup != nil {
		return s.hooks.backup(s.mainPath, dstPath)
	}

	tmpFile, err := os.CreateTemp(s.backupDir, ".data.backup.*.tmp")
	if err != nil {
		return fmt.Errorf("创建备份临时文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()

	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("写入备份临时文件失败: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("备份临时文件刷盘失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭备份临时文件失败: %w", err)
	}
	if err := atomicReplace(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("提交备份文件失败: %w", err)
	}
	return nil
}

func (s *StateStore) shouldBackupLocked(now time.Time) bool {
	if s.lastBackupAt.IsZero() {
		return true
	}
	if s.backupInterval == 0 {
		return true
	}
	if !sameLocalDay(s.lastBackupAt, now) {
		return true
	}
	return now.Sub(s.lastBackupAt) >= s.backupInterval
}

func sameLocalDay(a, b time.Time) bool {
	ay, am, ad := a.In(b.Location()).Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func (s *StateStore) latestValidBackupMatchesHash(targetHash [32]byte) bool {
	files, err := listBackupFilesDesc(s.backupDir)
	if err != nil || len(files) == 0 {
		return false
	}
	for _, fullPath := range files {
		raw, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			continue
		}
		if _, parseErr := parseAndValidateState(raw); parseErr != nil {
			continue
		}
		return sha256.Sum256(raw) == targetHash
	}
	return false
}

func (s *StateStore) findLatestValidBackup() (*core.State, string, bool) {
	files, err := listBackupFilesDesc(s.backupDir)
	if err != nil || len(files) == 0 {
		return nil, "", false
	}

	for _, fullPath := range files {
		raw, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			continue
		}
		st, parseErr := parseAndValidateState(raw)
		if parseErr != nil {
			continue
		}
		return st, fullPath, true
	}
	return nil, "", false
}

func (s *StateStore) pruneOldBackupsLocked() error {
	files, err := listBackupFilesDesc(s.backupDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("列出历史备份失败: %w", err)
	}

	if len(files) <= s.maxBackups {
		return nil
	}

	var errs []error
	for _, oldPath := range files[s.maxBackups:] {
		if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("清理旧备份 %s 失败: %w", filepath.Base(oldPath), err))
		}
	}
	return errors.Join(errs...)
}

func listBackupFilesDesc(backupDir string) ([]string, error) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, err
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".tmp") {
			continue
		}
		if !strings.HasPrefix(name, "data.") || !strings.HasSuffix(name, ".json") {
			continue
		}
		names = append(names, name)
	}

	sort.Slice(names, func(i, j int) bool {
		return compareBackupNames(names[i], names[j]) > 0
	})

	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(backupDir, name))
	}
	return paths, nil
}

// compareBackupNames 比较两个 backups/data.*.json 文件名的新旧顺序。
// 同秒内无序号（data.YYYYMMDD-HHMMSS.json）视为序号 0，带 -NN 序号者排在其后。
func compareBackupNames(a, b string) int {
	tsA, seqA, okA := parseBackupName(a)
	tsB, seqB, okB := parseBackupName(b)
	if okA && okB {
		if tsA != tsB {
			if tsA < tsB {
				return -1
			}
			return 1
		}
		if seqA != seqB {
			if seqA < seqB {
				return -1
			}
			return 1
		}
		return 0
	}

	coreA := strings.TrimSuffix(a, ".json")
	coreB := strings.TrimSuffix(b, ".json")
	if coreA < coreB {
		return -1
	}
	if coreA > coreB {
		return 1
	}
	return 0
}

func parseBackupName(name string) (ts string, seq int, ok bool) {
	if !strings.HasPrefix(name, "data.") || !strings.HasSuffix(name, ".json") {
		return "", 0, false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(name, "data."), ".json")
	// YYYYMMDD-HHMMSS 长度固定为 15。
	if len(body) < 15 || body[8] != '-' {
		return "", 0, false
	}
	tsPart := body[:15]
	rest := body[15:]
	if rest == "" {
		return tsPart, 0, true
	}
	if rest[0] != '-' {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[1:])
	if err != nil || n < 0 {
		return "", 0, false
	}
	return tsPart, n, true
}

func nextBackupPath(backupDir string, now time.Time) string {
	stamp := now.Format("20060102-150405")
	entries, err := os.ReadDir(backupDir)
	maxSeq := -1
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			ts, seq, ok := parseBackupName(entry.Name())
			if ok && ts == stamp && seq > maxSeq {
				maxSeq = seq
			}
		}
	}

	if maxSeq < 0 {
		return filepath.Join(backupDir, fmt.Sprintf("data.%s.json", stamp))
	}
	for seq := maxSeq + 1; ; seq++ {
		candidate := filepath.Join(backupDir, fmt.Sprintf("data.%s-%02d.json", stamp, seq))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}

func preserveCorruptFile(dir string, raw []byte, now time.Time) (string, error) {
	stamp := now.Format("20060102-150405")
	for seq := 0; ; seq++ {
		var name string
		if seq == 0 {
			name = fmt.Sprintf("data.json.corrupt.%s", stamp)
		} else {
			name = fmt.Sprintf("data.json.corrupt.%s-%02d", stamp, seq)
		}
		target := filepath.Join(dir, name)
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", fmt.Errorf("创建损坏副本文件失败: %w", err)
		}
		if _, err := f.Write(raw); err != nil {
			_ = f.Close()
			_ = os.Remove(target)
			return "", fmt.Errorf("写入损坏副本文件失败: %w", err)
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			_ = os.Remove(target)
			return "", fmt.Errorf("刷盘损坏副本文件失败: %w", err)
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(target)
			return "", fmt.Errorf("关闭损坏副本文件失败: %w", err)
		}
		return target, nil
	}
}

func marshalState(st *core.State) ([]byte, error) {
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化运行状态失败: %w", err)
	}
	encoded = append(encoded, '\n')
	return encoded, nil
}

func parseAndValidateState(raw []byte) (*core.State, error) {
	payload := raw
	if bytes.HasPrefix(payload, []byte{0xEF, 0xBB, 0xBF}) {
		payload = payload[3:]
	}
	if len(bytes.TrimSpace(payload)) == 0 {
		return nil, errors.New("数据文件内容为空")
	}

	top, err := decodeStrictTopLevelObject(payload)
	if err != nil {
		return nil, err
	}

	if v, ok := top["schema_version"]; !ok {
		return nil, errors.New("缺少必填顶层字段 schema_version")
	} else if !isJSONNumber(v) {
		return nil, errors.New("顶层字段 schema_version 必须为 JSON 数字")
	}
	if v, ok := top["months"]; !ok {
		return nil, errors.New("缺少必填顶层容器 months")
	} else if trimmed := bytes.TrimSpace(v); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("顶层字段 months 必须为非 null 的 JSON 对象")
	}
	if v, ok := top["manual_todos"]; !ok {
		return nil, errors.New("缺少必填顶层容器 manual_todos")
	} else if trimmed := bytes.TrimSpace(v); len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("顶层字段 manual_todos 必须为非 null 的 JSON 数组")
	}

	var st core.State
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}

	if st.SchemaVersion != core.StateSchemaVersion {
		return nil, fmt.Errorf("不支持的数据 schema_version: %d（期望 %d）", st.SchemaVersion, core.StateSchemaVersion)
	}

	for monthKey, tasks := range st.Months {
		for taskKey, progress := range tasks {
			if progress == nil {
				return nil, fmt.Errorf("月份 %s 任务 %s 状态为空对象", monthKey, taskKey)
			}
		}
	}
	for i, todo := range st.ManualTodos {
		if todo == nil {
			return nil, fmt.Errorf("manual_todos[%d] 为空对象", i)
		}
	}

	normalizeState(&st)
	return &st, nil
}

func decodeStrictTopLevelObject(payload []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("数据文件顶层必须为 JSON 对象")
	}

	top := make(map[string]json.RawMessage)
	seenLower := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("JSON 解析失败: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("数据文件顶层键必须为字符串")
		}
		lowerKey := strings.ToLower(key)
		if key != lowerKey {
			return nil, fmt.Errorf("顶层字段 %q 必须使用小写形式 %q", key, lowerKey)
		}
		if _, dup := seenLower[lowerKey]; dup {
			return nil, fmt.Errorf("顶层存在重复字段 %q", key)
		}

		var rawVal json.RawMessage
		if err := dec.Decode(&rawVal); err != nil {
			return nil, fmt.Errorf("JSON 解析失败: %w", err)
		}
		seenLower[lowerKey] = struct{}{}
		top[key] = rawVal
	}

	endTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, errors.New("JSON 对象结束符异常")
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("JSON 末尾存在多余非法数据")
	}
	return top, nil
}

func isJSONNumber(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	c := trimmed[0]
	return c == '-' || (c >= '0' && c <= '9')
}

func normalizeState(st *core.State) {
	if st.Months == nil {
		st.Months = make(map[string]map[string]*core.TaskProgress)
	}
	for monthKey, tasks := range st.Months {
		if tasks == nil {
			st.Months[monthKey] = make(map[string]*core.TaskProgress)
			continue
		}
		for _, progress := range tasks {
			if progress != nil && progress.StepsDone == nil {
				progress.StepsDone = make([]string, 0)
			}
		}
	}
	if st.ManualTodos == nil {
		st.ManualTodos = make([]*core.ManualTodo, 0)
	}
}

func cloneState(src *core.State) *core.State {
	if src == nil {
		return core.NewEmptyState()
	}

	dst := &core.State{
		SchemaVersion: src.SchemaVersion,
		UpdatedAt:     src.UpdatedAt,
		UIState:       src.UIState,
		Months:        make(map[string]map[string]*core.TaskProgress, len(src.Months)),
		ManualTodos:   make([]*core.ManualTodo, 0, len(src.ManualTodos)),
	}
	if len(src.ManualSeq) > 0 {
		dst.ManualSeq = make(map[string]int, len(src.ManualSeq))
		for k, v := range src.ManualSeq {
			dst.ManualSeq[k] = v
		}
	}

	for monthKey, tasks := range src.Months {
		monthCopy := make(map[string]*core.TaskProgress, len(tasks))
		for taskKey, progress := range tasks {
			if progress == nil {
				continue
			}
			pCopy := *progress
			pCopy.CompletedAt = cloneStringPtr(progress.CompletedAt)
			pCopy.SnoozedUntil = cloneStringPtr(progress.SnoozedUntil)
			pCopy.MutedDate = cloneStringPtr(progress.MutedDate)
			if progress.StepsDone != nil {
				pCopy.StepsDone = append([]string(nil), progress.StepsDone...)
			} else {
				pCopy.StepsDone = make([]string, 0)
			}
			if progress.StepsSnapshot != nil {
				pCopy.StepsSnapshot = append([]core.StepSnapshot(nil), progress.StepsSnapshot...)
			}
			monthCopy[taskKey] = &pCopy
		}
		dst.Months[monthKey] = monthCopy
	}

	for _, todo := range src.ManualTodos {
		if todo == nil {
			continue
		}
		tCopy := *todo
		tCopy.DueDate = cloneStringPtr(todo.DueDate)
		tCopy.CompletedAt = cloneStringPtr(todo.CompletedAt)
		tCopy.FromMonth = cloneStringPtr(todo.FromMonth)
		tCopy.FromKey = cloneStringPtr(todo.FromKey)
		dst.ManualTodos = append(dst.ManualTodos, &tCopy)
	}

	return dst
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
