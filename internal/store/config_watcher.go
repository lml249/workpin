package store

import (
	"crypto/sha256"
	"fmt"
	"os"
	"sync"
	"time"

	"workpin/internal/config"
)

// PollResult 表示 ConfigWatcher.Poll 或 ReloadNow 的执行结果。
type PollResult struct {
	Reloaded          bool
	Pending           bool
	Config            *config.Config
	Err               error
	ShouldNotifyError bool
}

// ConfigWatcher 负责只读加载 config.json、双检防半写热重载及坏配置容错。
type ConfigWatcher struct {
	mu                  sync.Mutex
	path                string
	current             *config.Config
	hasApplied          bool
	appliedHash         [32]byte
	lastSize            int64
	lastModTime         time.Time
	hasStat             bool
	pendingHash         [32]byte
	hasPending          bool
	lastReportedErrHash [32]byte
	hasReportedErrHash  bool
	lastIOErrMsg        string
	lastErr             error
}

// NewConfigWatcher 创建绑定到指定 config.json 路径的只读配置观察器。
func NewConfigWatcher(path string) *ConfigWatcher {
	return &ConfigWatcher{
		path: path,
	}
}

// Current 线程安全地返回当前生效的配置对象（只读使用）。
func (w *ConfigWatcher) Current() *config.Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current
}

// LastError 返回最近一次加载或重载遇到的错误（正常生效时为 nil）。
func (w *ConfigWatcher) LastError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastErr
}

// LoadInitial 启动首次只读加载。
// 若失败则保持 Current() == nil 并记录错误与坏文件摘要，供上层展示初始修复入口。
func (w *ConfigWatcher) LoadInitial() (*config.Config, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	info, statErr := os.Stat(w.path)
	if statErr != nil {
		err := fmt.Errorf("检查配置文件状态失败: %w", statErr)
		w.current = nil
		w.hasApplied = false
		w.hasPending = false
		w.lastErr = err
		w.lastIOErrMsg = err.Error()
		return nil, err
	}

	raw, readErr := readFileReadOnlyShared(w.path)
	if readErr != nil {
		w.current = nil
		w.hasApplied = false
		w.hasPending = false
		w.lastErr = readErr
		w.lastIOErrMsg = readErr.Error()
		return nil, readErr
	}

	w.lastSize = info.Size()
	w.lastModTime = info.ModTime()
	w.hasStat = true
	w.hasPending = false
	w.lastIOErrMsg = ""

	hash := sha256.Sum256(raw)
	cfg, parseErr := config.ParseBytes(raw)
	if parseErr != nil {
		w.current = nil
		w.hasApplied = false
		w.lastErr = parseErr
		w.lastReportedErrHash = hash
		w.hasReportedErrHash = true
		return nil, parseErr
	}

	w.current = cfg
	w.appliedHash = hash
	w.hasApplied = true
	w.hasReportedErrHash = false
	w.lastErr = nil
	return cfg, nil
}

// Poll 周期性检测配置文件变更（建议每 2 秒调用一次）。
// 无变更时仅执行 os.Stat；检测到变更后通过连续两次读取相同 SHA-256 摘要防半写竞态。
func (w *ConfigWatcher) Poll() PollResult {
	w.mu.Lock()
	defer w.mu.Unlock()

	info, statErr := os.Stat(w.path)
	if statErr != nil {
		err := fmt.Errorf("检查配置文件状态失败: %w", statErr)
		w.hasPending = false
		w.lastErr = err
		shouldNotify := w.lastIOErrMsg != err.Error()
		w.lastIOErrMsg = err.Error()
		return PollResult{
			Config:            w.current,
			Err:               err,
			ShouldNotifyError: shouldNotify,
		}
	}

	// 无待确认的 pending 变更且文件 Size/ModTime 均未变化：跳过文件读取。
	if !w.hasPending && w.hasStat && info.Size() == w.lastSize && info.ModTime().Equal(w.lastModTime) {
		return PollResult{Config: w.current}
	}

	raw, readErr := readFileReadOnlyShared(w.path)
	if readErr != nil {
		w.hasPending = false
		w.lastErr = readErr
		shouldNotify := w.lastIOErrMsg != readErr.Error()
		w.lastIOErrMsg = readErr.Error()
		return PollResult{
			Config:            w.current,
			Err:               readErr,
			ShouldNotifyError: shouldNotify,
		}
	}

	w.lastSize = info.Size()
	w.lastModTime = info.ModTime()
	w.hasStat = true
	w.lastIOErrMsg = ""

	hash := sha256.Sum256(raw)

	// 文件内容与当前生效配置完全一致（例如仅修改了时间戳或已还原为旧配置）。
	if w.hasApplied && hash == w.appliedHash {
		w.hasPending = false
		w.hasReportedErrHash = false
		w.lastErr = nil
		return PollResult{Config: w.current}
	}

	// 首次检测到新摘要，或文件仍在写入中（两次采样摘要不一致）：暂存 pending 等待下一次 Poll 确认稳定。
	if !w.hasPending || hash != w.pendingHash {
		w.pendingHash = hash
		w.hasPending = true
		return PollResult{
			Pending: true,
			Config:  w.current,
		}
	}

	// 连续两次采样摘要一致，确认文件已稳定写入，开始解析与校验。
	w.hasPending = false
	cfg, parseErr := config.ParseBytes(raw)
	if parseErr != nil {
		w.lastErr = parseErr
		shouldNotify := !w.hasReportedErrHash || w.lastReportedErrHash != hash
		w.lastReportedErrHash = hash
		w.hasReportedErrHash = true
		return PollResult{
			Config:            w.current,
			Err:               parseErr,
			ShouldNotifyError: shouldNotify,
		}
	}

	w.current = cfg
	w.appliedHash = hash
	w.hasApplied = true
	w.hasReportedErrHash = false
	w.lastErr = nil
	return PollResult{
		Reloaded: true,
		Config:   cfg,
	}
}

// ReloadNow 手动强制只读读取并校验配置文件（绕过时间戳缓存与双检等待）。
// 解析失败时保留内存中上一份有效配置，并返回错误供立即提示。
func (w *ConfigWatcher) ReloadNow() PollResult {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.hasPending = false

	info, statErr := os.Stat(w.path)
	if statErr != nil {
		err := fmt.Errorf("检查配置文件状态失败: %w", statErr)
		w.lastErr = err
		w.lastIOErrMsg = err.Error()
		return PollResult{
			Config:            w.current,
			Err:               err,
			ShouldNotifyError: true,
		}
	}

	raw, readErr := readFileReadOnlyShared(w.path)
	if readErr != nil {
		w.lastErr = readErr
		w.lastIOErrMsg = readErr.Error()
		return PollResult{
			Config:            w.current,
			Err:               readErr,
			ShouldNotifyError: true,
		}
	}

	w.lastSize = info.Size()
	w.lastModTime = info.ModTime()
	w.hasStat = true
	w.lastIOErrMsg = ""

	hash := sha256.Sum256(raw)
	cfg, parseErr := config.ParseBytes(raw)
	if parseErr != nil {
		w.lastErr = parseErr
		w.lastReportedErrHash = hash
		w.hasReportedErrHash = true
		return PollResult{
			Config:            w.current,
			Err:               parseErr,
			ShouldNotifyError: true,
		}
	}

	w.current = cfg
	w.appliedHash = hash
	w.hasApplied = true
	w.hasReportedErrHash = false
	w.lastErr = nil
	return PollResult{
		Reloaded: true,
		Config:   cfg,
	}
}
