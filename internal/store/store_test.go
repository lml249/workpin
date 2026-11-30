package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"workpin/internal/core"
)

func strPtr(s string) *string {
	v := s
	return &v
}

func TestStateStore_FreshSaveAndReloadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 9, 30, 0, 0, loc)

	s, res, err := Open(dir, t0)
	if err != nil {
		t.Fatalf("Open 空目录失败: %v", err)
	}
	defer s.Close()
	if !res.Fresh || res.Recovered || res.ReadOnlyRepair {
		t.Fatalf("期望 Fresh=true，实际 %+v", res)
	}

	// 验证 StateSnapshot 深拷贝不会污染内部状态。
	snap := s.StateSnapshot()
	snap.UIState.WindowMode = "pin_top"
	core.EnsureMonth(snap, "2026-11")["dirty"] = &core.TaskProgress{Status: core.StatusDone}
	if got := s.StateSnapshot(); len(got.Months) != 0 || got.UIState.WindowMode != "" {
		t.Fatalf("StateSnapshot 修改意外污染了内部状态: %+v", got)
	}

	// 写入包含中文、#dNN、@1、manual_todos 的完整状态。
	t1 := t0.Add(5 * time.Minute)
	err = s.Update(t1, func(st *core.State) error {
		st.UIState = core.UIState{
			WindowMode: "edge_hide",
			EdgeSide:   "right",
			X:          1560,
			Y:          120,
			Height:     680,
		}
		m := core.EnsureMonth(st, "2026-11")
		m[core.FixedDayInstanceKey("periodic_notice_dispatch", 10)] = &core.TaskProgress{
			Status:      core.StatusDone,
			CompletedAt: strPtr("2026-11-10T10:30:00+08:00"),
			StepsDone:   []string{"s1", "s2"},
		}
		m[core.ManualInstanceKey("adhoc_record_creation", 1)] = &core.TaskProgress{
			Status:        core.StatusInProgress,
			Note:          "第四季度临时专项建档",
			TitleSnapshot: "常规专项建档流程",
			StepsSnapshot: []core.StepSnapshot{
				{ID: "s1", Text: "核对申请要素", Required: true},
				{ID: "s2", Text: "建立台账记录", Required: true},
			},
			StepsDone:    []string{"s1"},
			SnoozedUntil: strPtr("2026-11-25T16:00:00+08:00"),
			MutedDate:    strPtr("2026-11-25"),
		}
		st.ManualTodos = append(st.ManualTodos, &core.ManualTodo{
			ID:        "todo_20261125_01",
			Title:     "核对会议纪要并整理下周待办清单",
			DueDate:   strPtr("2026-11-26"),
			Done:      false,
			Order:     1,
			CreatedAt: "2026-11-25T09:10:00+08:00",
			FromMonth: strPtr("2026-10"),
			FromKey:   strPtr("late_month_doc_reconcile"),
		})
		return nil
	})
	if err != nil {
		t.Fatalf("Update 落盘失败: %v", err)
	}

	// 验证临时文件已清理。
	if _, err := os.Stat(filepath.Join(dir, tmpStateFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("data.json.tmp 应已替换并消失，stat err=%v", err)
	}

	// 关闭旧实例释放目录锁，再重启重新打开，验证完整往返一致。
	if err := s.Close(); err != nil {
		t.Fatalf("关闭首个 StateStore 失败: %v", err)
	}
	s2, res2, err := Open(dir, t1.Add(time.Minute))
	if err != nil {
		t.Fatalf("重启 Open 失败: %v", err)
	}
	defer s2.Close()
	if res2.Fresh || res2.Recovered || res2.ReadOnlyRepair {
		t.Fatalf("正常重启不应触发 Fresh/Recovered/ReadOnlyRepair，实际 %+v", res2)
	}

	got := s2.StateSnapshot()
	if got.SchemaVersion != core.StateSchemaVersion {
		t.Fatalf("schema_version 不匹配: %d", got.SchemaVersion)
	}
	if got.UpdatedAt != t1.Format(time.RFC3339) {
		t.Fatalf("updated_at 不匹配: got=%q want=%q", got.UpdatedAt, t1.Format(time.RFC3339))
	}
	if got.UIState.X != 1560 || got.UIState.Height != 680 {
		t.Fatalf("ui_state 不匹配: %+v", got.UIState)
	}

	fixedKey := "periodic_notice_dispatch#d10"
	pFixed := got.Months["2026-11"][fixedKey]
	if pFixed == nil || pFixed.Status != core.StatusDone || len(pFixed.StepsDone) != 2 {
		t.Fatalf("#d10 实例未正确恢复: %+v", pFixed)
	}

	manualKey := "adhoc_record_creation@1"
	pManual := got.Months["2026-11"][manualKey]
	if pManual == nil || pManual.Note != "第四季度临时专项建档" || len(pManual.StepsSnapshot) != 2 {
		t.Fatalf("@1 实例未正确恢复: %+v", pManual)
	}
	if pManual.SnoozedUntil == nil || *pManual.SnoozedUntil != "2026-11-25T16:00:00+08:00" {
		t.Fatalf("SnoozedUntil 未正确恢复: %+v", pManual.SnoozedUntil)
	}
	if pManual.MutedDate == nil || *pManual.MutedDate != "2026-11-25" {
		t.Fatalf("MutedDate 未正确恢复: %+v", pManual.MutedDate)
	}

	if len(got.ManualTodos) != 1 {
		t.Fatalf("ManualTodos 数量不匹配: %d", len(got.ManualTodos))
	}
	todo := got.ManualTodos[0]
	if todo.Title != "核对会议纪要并整理下周待办清单" || todo.FromMonth == nil || *todo.FromMonth != "2026-10" || todo.FromKey == nil || *todo.FromKey != "late_month_doc_reconcile" {
		t.Fatalf("ManualTodo 字段未正确恢复: %+v", todo)
	}
}

func TestStateStore_BackupRollingMaxFiveAndThrottle(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	t.Run("间隔0写入8次仅保留最新5份备份", func(t *testing.T) {
		dir := t.TempDir()
		baseTime := time.Date(2026, 11, 25, 10, 0, 0, 0, loc)
		s, _, err := Open(dir, baseTime, WithMaxBackups(5), WithBackupInterval(0))
		if err != nil {
			t.Fatalf("Open 失败: %v", err)
		}
		defer s.Close()

		// 写入 8 个版本 v1..v8；第 1 次写入前无旧主文件不产生备份，
		// 第 2..8 次写入各把前一个版本 v1..v7 备份下来，共产生 7 份备份，
		// 滚动清理后应恰剩最新 5 份：v3, v4, v5, v6, v7（按倒序为 v7..v3）。
		for i := 1; i <= 8; i++ {
			ts := baseTime.Add(time.Duration(i) * time.Second)
			err := s.Update(ts, func(st *core.State) error {
				st.UIState.Height = 500 + i
				return nil
			})
			if err != nil {
				t.Fatalf("第 %d 次 Update 失败: %v", i, err)
			}
		}

		backupFiles, err := listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if err != nil {
			t.Fatalf("列出备份文件失败: %v", err)
		}
		if len(backupFiles) != 5 {
			t.Fatalf("期望保留 5 份备份，实际 %d 份: %v", len(backupFiles), backupFiles)
		}

		// 逐一校验内容为最新 5 个被覆盖版本：v7, v6, v5, v4, v3。
		expectedHeights := []int{507, 506, 505, 504, 503}
		for idx, path := range backupFiles {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("读取备份 %s 失败: %v", path, err)
			}
			st, err := parseAndValidateState(raw)
			if err != nil {
				t.Fatalf("解析备份 %s 失败: %v", path, err)
			}
			if st.UIState.Height != expectedHeights[idx] {
				t.Fatalf("备份[%d] (%s) 版本不符: got height=%d, want %d", idx, filepath.Base(path), st.UIState.Height, expectedHeights[idx])
			}
		}
	})

	t.Run("同秒多次写入序号递增且排序正确", func(t *testing.T) {
		dir := t.TempDir()
		sameSec := time.Date(2026, 11, 25, 10, 0, 0, 0, loc)
		s, _, err := Open(dir, sameSec, WithMaxBackups(5), WithBackupInterval(0))
		if err != nil {
			t.Fatalf("Open 失败: %v", err)
		}
		defer s.Close()

		for i := 1; i <= 8; i++ {
			if err := s.Update(sameSec, func(st *core.State) error {
				st.UIState.Height = 600 + i
				return nil
			}); err != nil {
				t.Fatalf("同秒第 %d 次写入失败: %v", i, err)
			}
		}

		backupFiles, err := listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if err != nil {
			t.Fatalf("列出备份文件失败: %v", err)
		}
		if len(backupFiles) != 5 {
			t.Fatalf("期望 5 份备份，实际 %d: %v", len(backupFiles), backupFiles)
		}
		expectedHeights := []int{607, 606, 605, 604, 603}
		for idx, path := range backupFiles {
			raw, _ := os.ReadFile(path)
			st, err := parseAndValidateState(raw)
			if err != nil {
				t.Fatalf("解析同秒备份失败: %v", err)
			}
			if st.UIState.Height != expectedHeights[idx] {
				t.Fatalf("同秒备份[%d] (%s) 顺序错误: got=%d want=%d", idx, filepath.Base(path), st.UIState.Height, expectedHeights[idx])
			}
		}
	})

	t.Run("10分钟节流与跨自然日触发", func(t *testing.T) {
		dir := t.TempDir()
		t0 := time.Date(2026, 11, 25, 23, 55, 0, 0, loc)
		s, _, err := Open(dir, t0, WithMaxBackups(5), WithBackupInterval(10*time.Minute))
		if err != nil {
			t.Fatalf("Open 失败: %v", err)
		}
		defer s.Close()

		// 第 1 次写入：尚无主文件，0 备份。
		if err := s.Update(t0, func(st *core.State) error { st.UIState.Height = 1; return nil }); err != nil {
			t.Fatal(err)
		}
		// 第 2 次写入（+1m）：首次备份触发 -> 1 份备份。
		if err := s.Update(t0.Add(1*time.Minute), func(st *core.State) error { st.UIState.Height = 2; return nil }); err != nil {
			t.Fatal(err)
		}
		// 第 3 次写入（+3m，距上次备份 2m < 10m 且同日）：节流跳过 -> 仍 1 份备份。
		if err := s.Update(t0.Add(3*time.Minute), func(st *core.State) error { st.UIState.Height = 3; return nil }); err != nil {
			t.Fatal(err)
		}
		files, _ := listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if len(files) != 1 {
			t.Fatalf("节流期内不应新增备份，实际 %d 份", len(files))
		}

		// 第 4 次写入（次日 00:01，仅距上次备份 5m 但已跨本地自然日）：应触发备份 -> 2 份。
		nextDay := time.Date(2026, 11, 26, 0, 1, 0, 0, loc)
		if err := s.Update(nextDay, func(st *core.State) error { st.UIState.Height = 4; return nil }); err != nil {
			t.Fatal(err)
		}
		files, _ = listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if len(files) != 2 {
			t.Fatalf("跨自然日首次写入应触发备份，实际 %d 份", len(files))
		}

		// 第 5 次写入（+10m）：超过间隔应触发备份 -> 3 份。
		if err := s.Update(nextDay.Add(10*time.Minute), func(st *core.State) error { st.UIState.Height = 5; return nil }); err != nil {
			t.Fatal(err)
		}
		files, _ = listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if len(files) != 3 {
			t.Fatalf("超过 10 分钟应触发备份，实际 %d 份", len(files))
		}
	})
}

func TestStateStore_FaultInjectionAllFourStages(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 11, 0, 0, 0, loc)

	cases := []struct {
		name  string
		hooks ioHooks
	}{
		{
			name: "writeTmp失败",
			hooks: ioHooks{
				writeTmp: func(path string, data []byte) error {
					// 模拟写了一半后失败并留下半成品文件。
					_ = os.WriteFile(path, data[:10], 0o600)
					return errors.New("injected writeTmp error")
				},
			},
		},
		{
			name: "syncTmp失败",
			hooks: ioHooks{
				syncTmp: func(f *os.File) error {
					return errors.New("injected syncTmp error")
				},
			},
		},
		{
			name: "backup失败",
			hooks: ioHooks{
				backup: func(src, dst string) error {
					return errors.New("injected backup error")
				},
			},
		},
		{
			name: "replace失败",
			hooks: ioHooks{
				replace: func(from, to string) error {
					return errors.New("injected replace error")
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			// 先正常写入一份已提交基准状态。
			sBase, _, err := Open(dir, t0, WithBackupInterval(0))
			if err != nil {
				t.Fatalf("Open 基准失败: %v", err)
			}
			if err := sBase.Update(t0, func(st *core.State) error {
				st.UIState.Height = 777
				core.EnsureMonth(st, "2026-11")["base_task"] = &core.TaskProgress{
					Status:    core.StatusDone,
					StepsDone: []string{"s1"},
				}
				return nil
			}); err != nil {
				t.Fatalf("写入基准状态失败: %v", err)
			}
			mainPath := filepath.Join(dir, mainStateFileName)
			origBytes, err := os.ReadFile(mainPath)
			if err != nil {
				t.Fatalf("读取基准 data.json 失败: %v", err)
			}

			// 用注入故障钩子重新打开并尝试 Update。
			if err := sBase.Close(); err != nil {
				t.Fatalf("关闭基准 StateStore 失败: %v", err)
			}
			sFault, _, err := Open(dir, t0.Add(time.Minute), WithBackupInterval(0), withIOHooks(tc.hooks))
			if err != nil {
				t.Fatalf("带故障钩子 Open 失败: %v", err)
			}
			defer sFault.Close()
			err = sFault.Update(t0.Add(2*time.Minute), func(st *core.State) error {
				st.UIState.Height = 999
				st.Months["2026-11"]["base_task"].Status = core.StatusPending
				return nil
			})
			if err == nil {
				t.Fatalf("期望阶段 %s 返回错误，实际 nil", tc.name)
			}

			// 校验 1：内存镜像保持原样不变。
			snap := sFault.StateSnapshot()
			if snap.UIState.Height != 777 || snap.Months["2026-11"]["base_task"].Status != core.StatusDone {
				t.Fatalf("故障后内存状态被污染: %+v", snap)
			}

			// 校验 2：磁盘 data.json 字节级完好无损。
			afterBytes, err := os.ReadFile(mainPath)
			if err != nil {
				t.Fatalf("读取故障后 data.json 失败: %v", err)
			}
			if !bytes.Equal(origBytes, afterBytes) {
				t.Fatalf("故障后磁盘 data.json 内容发生篡改")
			}

			// 校验 3：data.json.tmp 已被清理。
			if _, err := os.Stat(filepath.Join(dir, tmpStateFileName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("故障后 data.json.tmp 未被清理: err=%v", err)
			}
		})
	}
}

func TestStateStore_CorruptSelfHealingAndReadOnlyRepair(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, loc)

	t.Run("主文件截断且最新备份损坏时回退至次新合法备份", func(t *testing.T) {
		dir := t.TempDir()
		s, _, err := Open(dir, t0, WithBackupInterval(0))
		if err != nil {
			t.Fatal(err)
		}
		// 写入 v1, v2, v3 -> backups/ 有 v1、v2 两份合法备份。
		for i := 1; i <= 3; i++ {
			if err := s.Update(t0.Add(time.Duration(i)*time.Second), func(st *core.State) error {
				st.UIState.Height = 100 * i
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}

		backupDir := filepath.Join(dir, backupDirName)
		// 放入一个 .tmp 文件和非 .json 文件确保被跳过。
		_ = os.WriteFile(filepath.Join(backupDir, "data.20991231-235959.json.tmp"), []byte("{bad"), 0o600)
		_ = os.WriteFile(filepath.Join(backupDir, "readme.txt"), []byte("ignore"), 0o600)

		// 故意破坏最新一份备份（v2），使系统必须继续向前找到次新合法备份（v1）。
		files, err := listBackupFilesDesc(backupDir)
		if err != nil || len(files) < 2 {
			t.Fatalf("期望至少 2 份备份，实际 %v (err=%v)", files, err)
		}
		if err := os.WriteFile(files[0], []byte(`{"schema_version": 1, "truncated`), 0o600); err != nil {
			t.Fatal(err)
		}

		// 破坏主文件 data.json。
		corruptContent := []byte(`{"schema_version": 1, "months": {`)
		mainPath := filepath.Join(dir, mainStateFileName)
		if err := os.WriteFile(mainPath, corruptContent, 0o600); err != nil {
			t.Fatal(err)
		}

		// 重新打开应自动保留 .corrupt.* 并从次新合法备份（v1, height=100）恢复。
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		sRec, res, err := Open(dir, t0.Add(10*time.Second))
		if err != nil {
			t.Fatalf("期望自愈成功，实际错误: %v", err)
		}
		defer sRec.Close()
		if !res.Recovered || res.ReadOnlyRepair || res.CorruptCopy == "" || res.BackupFile == "" || res.Notice == "" {
			t.Fatalf("自愈 LoadResult 不完整: %+v", res)
		}
		if filepath.Clean(res.BackupFile) != filepath.Clean(files[1]) {
			t.Fatalf("应从次新备份 %s 恢复，实际 %s", files[1], res.BackupFile)
		}
		// 校验损坏原件完整保留。
		savedCorrupt, err := os.ReadFile(res.CorruptCopy)
		if err != nil || !bytes.Equal(savedCorrupt, corruptContent) {
			t.Fatalf("损坏原件未完整保留: err=%v content=%q", err, string(savedCorrupt))
		}
		// 校验内存与写回后的主文件均为 v1 (height=100)。
		if got := sRec.StateSnapshot().UIState.Height; got != 100 {
			t.Fatalf("恢复状态不符: got height=%d want=100", got)
		}
		mainRaw, err := os.ReadFile(mainPath)
		if err != nil {
			t.Fatal(err)
		}
		reloaded, err := parseAndValidateState(mainRaw)
		if err != nil || reloaded.UIState.Height != 100 {
			t.Fatalf("写回主文件校验失败: err=%v state=%+v", err, reloaded)
		}
	})

	t.Run("错误schema_version且全部备份损坏时进入ReadOnlyRepair并拒绝写入", func(t *testing.T) {
		dir := t.TempDir()
		mainPath := filepath.Join(dir, mainStateFileName)
		backupDir := filepath.Join(dir, backupDirName)
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			t.Fatal(err)
		}

		badMain := []byte(`{"schema_version": 999, "months": {}, "manual_todos": []}`)
		if err := os.WriteFile(mainPath, badMain, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(backupDir, "data.20261125-115900.json"), []byte("not-json"), 0o600); err != nil {
			t.Fatal(err)
		}

		s, res, err := Open(dir, t0)
		if s != nil {
			defer s.Close()
		}
		if !errors.Is(err, ErrCorruptNoBackup) {
			t.Fatalf("期望返回 ErrCorruptNoBackup，实际 %v", err)
		}
		if !res.ReadOnlyRepair || res.Recovered || res.CorruptCopy == "" || !s.ReadOnlyRepair() {
			t.Fatalf("期望进入 ReadOnlyRepair 模式，实际 res=%+v", res)
		}

		// 磁盘原始主文件未被静默覆盖为空状态。
		afterMain, _ := os.ReadFile(mainPath)
		if !bytes.Equal(afterMain, badMain) {
			t.Fatalf("ReadOnlyRepair 模式下不应覆盖磁盘主文件")
		}

		// Save 和 Update 均必须被拒绝并返回 ErrReadOnlyRepair。
		if err := s.Save(core.NewEmptyState(), t0); !errors.Is(err, ErrReadOnlyRepair) {
			t.Fatalf("期望 Save 返回 ErrReadOnlyRepair，实际 %v", err)
		}
		if err := s.Update(t0, func(st *core.State) error { return nil }); !errors.Is(err, ErrReadOnlyRepair) {
			t.Fatalf("期望 Update 返回 ErrReadOnlyRepair，实际 %v", err)
		}
	})

	t.Run("主文件丢失但backups存在合法备份时自动恢复", func(t *testing.T) {
		dir := t.TempDir()
		s, _, err := Open(dir, t0, WithBackupInterval(0))
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Update(t0, func(st *core.State) error { st.UIState.Height = 420; return nil })
		_ = s.Update(t0.Add(time.Second), func(st *core.State) error { st.UIState.Height = 430; return nil })

		// 删除主文件 data.json，仅保留 backups/。
		if err := os.Remove(filepath.Join(dir, mainStateFileName)); err != nil {
			t.Fatal(err)
		}

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		sRec, res, err := Open(dir, t0.Add(5*time.Second))
		if err != nil {
			t.Fatalf("主文件丢失从备份恢复失败: %v", err)
		}
		defer sRec.Close()
		if !res.Recovered || res.CorruptCopy != "" || res.BackupFile == "" {
			t.Fatalf("LoadResult 不符合预期: %+v", res)
		}
		if sRec.StateSnapshot().UIState.Height != 420 {
			t.Fatalf("期望恢复为备份版本 420，实际 %d", sRec.StateSnapshot().UIState.Height)
		}
	})
}

func TestStateStore_ConcurrentUpdatesRaceSafety(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 13, 0, 0, 0, loc)

	s, _, err := Open(dir, t0, WithMaxBackups(5), WithBackupInterval(0))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const workers = 12
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("task_%02d", i)
			if err := s.Update(t0.Add(time.Duration(i)*time.Second), func(st *core.State) error {
				core.EnsureMonth(st, "2026-11")[key] = &core.TaskProgress{
					Status:    core.StatusDone,
					StepsDone: []string{"s1"},
				}
				return nil
			}); err != nil {
				errCh <- err
				return
			}
			_ = s.StateSnapshot()
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发 Update 出错: %v", err)
	}

	snap := s.StateSnapshot()
	if got := len(snap.Months["2026-11"]); got != workers {
		t.Fatalf("并发写入丢失更新: got=%d want=%d", got, workers)
	}
}

func TestDirLock_ExclusiveConflictAndRelease(t *testing.T) {
	dir := t.TempDir()

	lock1, err := AcquireDirLock(dir)
	if err != nil {
		t.Fatalf("首次获取 DirLock 失败: %v", err)
	}

	// 二次冲突必须立即返回 ErrDirLocked。
	lock2, err := AcquireDirLock(dir)
	if !errors.Is(err, ErrDirLocked) {
		if lock2 != nil {
			_ = lock2.Release()
		}
		t.Fatalf("期望二次获取返回 ErrDirLocked，实际 err=%v", err)
	}

	// 释放后幂等再调用 Release 不应报错。
	if err := lock1.Release(); err != nil {
		t.Fatalf("释放 lock1 失败: %v", err)
	}
	if err := lock1.Release(); err != nil {
		t.Fatalf("重复释放 lock1 不应报错: %v", err)
	}

	// 释放后应能重新成功获取。
	lock3, err := AcquireDirLock(dir)
	if err != nil {
		t.Fatalf("释放后重新获取 DirLock 失败: %v", err)
	}
	if err := lock3.Release(); err != nil {
		t.Fatalf("释放 lock3 失败: %v", err)
	}
}

func TestStateStore_OpenAcquiresDirLockAndCloseReleases(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 14, 0, 0, 0, loc)

	st1, _, err := Open(dir, t0)
	if err != nil {
		t.Fatalf("st1 Open 失败: %v", err)
	}

	// 同目录再次 Open 必须立即返回 ErrDirLocked。
	stDup, _, err := Open(dir, t0.Add(time.Second))
	if !errors.Is(err, ErrDirLocked) {
		if stDup != nil {
			_ = stDup.Close()
		}
		t.Fatalf("期望重复 Open 返回 ErrDirLocked，实际 err=%v", err)
	}

	// st1 保存数据后释放锁（验证 Close 幂等）。
	if err := st1.Update(t0.Add(2*time.Second), func(st *core.State) error {
		st.UIState.Height = 640
		core.EnsureMonth(st, "2026-11")["lock_task"] = &core.TaskProgress{
			Status:    core.StatusDone,
			StepsDone: []string{"s1"},
		}
		return nil
	}); err != nil {
		t.Fatalf("st1 Update 失败: %v", err)
	}
	if err := st1.Close(); err != nil {
		t.Fatalf("st1 Close 失败: %v", err)
	}
	if err := st1.Close(); err != nil {
		t.Fatalf("st1 重复 Close 不应报错: %v", err)
	}

	// st1 关闭后，st2 应可正常 Open 并读取 st1 保存的最新数据。
	st2, _, err := Open(dir, t0.Add(3*time.Second))
	if err != nil {
		t.Fatalf("st1 Close 后 st2 Open 失败: %v", err)
	}
	defer st2.Close()

	snap := st2.StateSnapshot()
	if snap.UIState.Height != 640 || snap.Months["2026-11"]["lock_task"] == nil || snap.Months["2026-11"]["lock_task"].Status != core.StatusDone {
		t.Fatalf("st2 未读取到 st1 最新数据: %+v", snap)
	}
}

func TestStateStore_ReplaceFailureRetriesPreserveFiveDistinctBackups(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 15, 0, 0, 0, loc)

	// 先正常写入 6 次（v1..v6），形成主文件 v6 + 5 份互不相同的历史备份 v1..v5。
	sInit, _, err := Open(dir, t0, WithMaxBackups(5), WithBackupInterval(0))
	if err != nil {
		t.Fatalf("初始化 Open 失败: %v", err)
	}
	for i := 1; i <= 6; i++ {
		if err := sInit.Update(t0.Add(time.Duration(i)*time.Second), func(st *core.State) error {
			st.UIState.Height = 100 + i
			return nil
		}); err != nil {
			t.Fatalf("写入 v%d 失败: %v", i, err)
		}
	}
	if err := sInit.Close(); err != nil {
		t.Fatal(err)
	}

	// 重新打开并注入 replace 钩子：前 4 次失败，第 5 次成功。
	replaceCalls := 0
	sRetry, _, err := Open(dir, t0.Add(10*time.Second), WithMaxBackups(5), WithBackupInterval(0), withIOHooks(ioHooks{
		replace: func(from, to string) error {
			replaceCalls++
			if replaceCalls <= 4 {
				return fmt.Errorf("injected replace failure #%d", replaceCalls)
			}
			return atomicReplace(from, to)
		},
	}))
	if err != nil {
		t.Fatalf("重试 Open 失败: %v", err)
	}
	defer sRetry.Close()

	// 连续 4 次失败尝试写入 v7。
	for attempt := 1; attempt <= 4; attempt++ {
		err := sRetry.Update(t0.Add(time.Duration(20+attempt)*time.Second), func(st *core.State) error {
			st.UIState.Height = 107
			return nil
		})
		if err == nil {
			t.Fatalf("第 %d 次重试应注入失败", attempt)
		}
		// 每次失败后备份目录中仍应仅保留原有 5 份备份（v5..v1），无孤立重复备份。
		files, listErr := listBackupFilesDesc(filepath.Join(dir, backupDirName))
		if listErr != nil {
			t.Fatalf("列出备份失败: %v", listErr)
		}
		if len(files) != 5 {
			t.Fatalf("第 %d 次失败后备份数异常: got=%d want=5 (%v)", attempt, len(files), files)
		}
	}

	// 第 5 次成功写入 v7。
	if err := sRetry.Update(t0.Add(30*time.Second), func(st *core.State) error {
		st.UIState.Height = 107
		return nil
	}); err != nil {
		t.Fatalf("第 5 次重试应成功，实际失败: %v", err)
	}

	// 校验主文件为 v7，backups/ 仍保留 5 份互不相同的最新历史快照：v6, v5, v4, v3, v2。
	if got := sRetry.StateSnapshot().UIState.Height; got != 107 {
		t.Fatalf("主文件版本异常: got=%d want=107", got)
	}
	files, err := listBackupFilesDesc(filepath.Join(dir, backupDirName))
	if err != nil {
		t.Fatalf("列出最终备份失败: %v", err)
	}
	if len(files) != 5 {
		t.Fatalf("期望最终保留 5 份备份，实际 %d 份: %v", len(files), files)
	}
	expectedHeights := []int{106, 105, 104, 103, 102}
	for idx, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取备份 %s 失败: %v", path, err)
		}
		st, err := parseAndValidateState(raw)
		if err != nil {
			t.Fatalf("解析备份 %s 失败: %v", path, err)
		}
		if st.UIState.Height != expectedHeights[idx] {
			t.Fatalf("备份[%d] (%s) 版本不符: got=%d want=%d", idx, filepath.Base(path), st.UIState.Height, expectedHeights[idx])
		}
	}
}

func TestStateStore_IncompleteLatestBackupSkippedForOlderFullBackup(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 16, 0, 0, 0, loc)

	backupDir := filepath.Join(dir, backupDirName)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 次新备份：包含真实任务进度与临时待办。
	fullBackup := `{
  "schema_version": 1,
  "updated_at": "2026-11-25T15:50:00+08:00",
  "ui_state": { "height": 680 },
  "months": {
    "2026-11": {
      "monthly_report": {
        "status": "done",
        "completed_at": "2026-11-25T15:40:00+08:00",
        "steps_done": ["s1"]
      }
    }
  },
  "manual_todos": [
    {
      "id": "todo_20261125_01",
      "title": "核对真实待办",
      "done": false,
      "order": 1,
      "created_at": "2026-11-25T15:00:00+08:00"
    }
  ]
}`
	fullBackupPath := filepath.Join(backupDir, "data.20261125-155000.json")
	if err := os.WriteFile(fullBackupPath, []byte(fullBackup), 0o600); err != nil {
		t.Fatal(err)
	}

	// 最新备份：残缺 JSON，仅含 {"schema_version":1}，缺少 months 和 manual_todos。
	incompleteLatestPath := filepath.Join(backupDir, "data.20261125-155900.json")
	if err := os.WriteFile(incompleteLatestPath, []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 主文件损坏。
	if err := os.WriteFile(filepath.Join(dir, mainStateFileName), []byte(`{"schema_version":1, broken`), 0o600); err != nil {
		t.Fatal(err)
	}

	st, res, err := Open(dir, t0)
	if err != nil {
		t.Fatalf("期望跳过残缺最新备份并恢复次新完整备份，实际错误: %v", err)
	}
	defer st.Close()

	if !res.Recovered || filepath.Clean(res.BackupFile) != filepath.Clean(fullBackupPath) {
		t.Fatalf("应从次新完整备份 %s 恢复，实际 res=%+v", fullBackupPath, res)
	}
	snap := st.StateSnapshot()
	if snap.Months["2026-11"]["monthly_report"] == nil || snap.Months["2026-11"]["monthly_report"].Status != core.StatusDone {
		t.Fatalf("未恢复真实任务进度: %+v", snap.Months)
	}
	if len(snap.ManualTodos) != 1 || snap.ManualTodos[0].Title != "核对真实待办" {
		t.Fatalf("未恢复真实临时待办: %+v", snap.ManualTodos)
	}
}

func TestStateStore_ClosedRejectsSubsequentWrites(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 16, 30, 0, 0, loc)

	st1, _, err := Open(dir, t0)
	if err != nil {
		t.Fatalf("st1 Open 失败: %v", err)
	}
	if err := st1.Update(t0.Add(time.Second), func(st *core.State) error {
		st.UIState.Height = 600
		return nil
	}); err != nil {
		t.Fatalf("st1 初始 Update 失败: %v", err)
	}
	if err := st1.Close(); err != nil {
		t.Fatalf("st1 Close 失败: %v", err)
	}

	// st1 关闭后，st2 打开同一目录并写入新待办。
	st2, _, err := Open(dir, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("st2 Open 失败: %v", err)
	}
	if err := st2.Update(t0.Add(3*time.Second), func(st *core.State) error {
		st.UIState.Height = 720
		_, addErr := core.AddManualTodo(st, "st2 新写入待办", nil, t0.Add(3*time.Second))
		return addErr
	}); err != nil {
		t.Fatalf("st2 Update 失败: %v", err)
	}

	// 再调用已关闭的 st1.Save 与 st1.Update，均必须返回 ErrStoreClosed。
	staleState := st1.StateSnapshot()
	staleState.UIState.Height = 500
	if err := st1.Save(staleState, t0.Add(4*time.Second)); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("已关闭的 st1.Save 必须返回 ErrStoreClosed，实际 err=%v", err)
	}
	if err := st1.Update(t0.Add(5*time.Second), func(st *core.State) error {
		st.UIState.Height = 501
		return nil
	}); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("已关闭的 st1.Update 必须返回 ErrStoreClosed，实际 err=%v", err)
	}

	// 校验 st2 内存与磁盘数据完好无损。
	snap2 := st2.StateSnapshot()
	if snap2.UIState.Height != 720 || len(snap2.ManualTodos) != 1 || snap2.ManualTodos[0].Title != "st2 新写入待办" {
		t.Fatalf("st2 内存状态被意外破坏: %+v", snap2)
	}
	if err := st2.Close(); err != nil {
		t.Fatalf("st2 Close 失败: %v", err)
	}

	st3, _, err := Open(dir, t0.Add(6*time.Second))
	if err != nil {
		t.Fatalf("st3 Open 失败: %v", err)
	}
	defer st3.Close()
	snap3 := st3.StateSnapshot()
	if snap3.UIState.Height != 720 || len(snap3.ManualTodos) != 1 || snap3.ManualTodos[0].Title != "st2 新写入待办" {
		t.Fatalf("磁盘数据被已关闭的 st1 覆盖: %+v", snap3)
	}
}

func TestStateStore_RejectsCaseAliasAndDuplicateTopLevelKeysInBackup(t *testing.T) {
	cases := []struct {
		name      string
		badBackup string
	}{
		{
			name:      "uppercase_months_alias_null",
			badBackup: `{"schema_version":1,"months":{"2026-11":{"t1":{"status":"done","steps_done":[]}}},"MONTHS":null,"manual_todos":[]}`,
		},
		{
			name:      "duplicate_lowercase_months",
			badBackup: `{"schema_version":1,"months":{"2026-11":{"t1":{"status":"done","steps_done":[]}}},"months":{},"manual_todos":[]}`,
		},
		{
			name:      "mixed_case_manual_todos",
			badBackup: `{"schema_version":1,"months":{},"Manual_Todos":[]}`,
		},
	}

	loc := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 11, 25, 17, 0, 0, 0, loc)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			backupDir := filepath.Join(dir, backupDirName)
			if err := os.MkdirAll(backupDir, 0o755); err != nil {
				t.Fatal(err)
			}

			goodBackup := `{
  "schema_version": 1,
  "updated_at": "2026-11-25T16:50:00+08:00",
  "ui_state": { "height": 700 },
  "months": {
    "2026-11": {
      "safe_task": { "status": "done", "steps_done": ["s1"] }
    }
  },
  "manual_todos": [
    {
      "id": "todo_20261125_01",
      "title": "安全旧备份待办",
      "done": false,
      "order": 1,
      "created_at": "2026-11-25T16:00:00+08:00"
    }
  ]
}`
			goodPath := filepath.Join(backupDir, "data.20261125-165000.json")
			if err := os.WriteFile(goodPath, []byte(goodBackup), 0o600); err != nil {
				t.Fatal(err)
			}

			badLatestPath := filepath.Join(backupDir, "data.20261125-165900.json")
			if err := os.WriteFile(badLatestPath, []byte(tc.badBackup), 0o600); err != nil {
				t.Fatal(err)
			}

			// 主文件损坏，触发备份自愈。
			if err := os.WriteFile(filepath.Join(dir, mainStateFileName), []byte(`{"broken`), 0o600); err != nil {
				t.Fatal(err)
			}

			st, res, err := Open(dir, t0)
			if err != nil {
				t.Fatalf("期望跳过非法最新备份并恢复更早合法备份，实际 err=%v", err)
			}
			defer st.Close()

			if !res.Recovered || filepath.Clean(res.BackupFile) != filepath.Clean(goodPath) {
				t.Fatalf("应从更早合法备份 %s 恢复，实际 res=%+v", goodPath, res)
			}
			snap := st.StateSnapshot()
			if snap.Months["2026-11"]["safe_task"] == nil || len(snap.ManualTodos) != 1 || snap.ManualTodos[0].Title != "安全旧备份待办" {
				t.Fatalf("恢复数据不符: %+v", snap)
			}
		})
	}
}
