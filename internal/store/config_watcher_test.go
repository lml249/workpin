package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const validConfigV1 = `{
  "schema_version": 1,
  "settings": {
    "window_mode": "edge_hide",
    "edge_side": "right",
    "auto_hide_delay_ms": 400,
    "opacity": 0.95,
    "sound_enabled": false,
    "default_remind_time": "09:30",
    "startup_missed_reminder": true,
    "auto_start": false
  },
  "holidays": {
    "2026": {
      "off": ["2026-01-01"],
      "work": ["2026-01-04"]
    }
  },
  "tasks": [
    {
      "id": "monthly_archive",
      "title": "月初归档 V1",
      "schedule": {
        "type": "nth_workday",
        "nth": 1
      }
    }
  ]
}
`

const validConfigV2 = `{
  "schema_version": 1,
  "settings": {
    "window_mode": "pin_top",
    "edge_side": "left",
    "auto_hide_delay_ms": 500,
    "opacity": 0.9,
    "sound_enabled": false,
    "default_remind_time": "10:00",
    "startup_missed_reminder": true,
    "auto_start": false
  },
  "holidays": {
    "2026": {
      "off": ["2026-01-01"],
      "work": ["2026-01-04"]
    }
  },
  "tasks": [
    {
      "id": "monthly_archive",
      "title": "月初归档 V2",
      "schedule": {
        "type": "nth_workday",
        "nth": 2
      }
    }
  ]
}
`

const brokenConfigSyntaxA = `{
  "schema_version": 1,
  "settings": { "window_mode": "edge_hide", },
  "holidays": {},
  "tasks": []
}`

const brokenConfigSyntaxB = `{
  "schema_version": 99,
  "settings": {},
  "holidays": {},
  "tasks": []
}`

func writeConfigFile(t *testing.T, path string, content string, modTime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入测试配置文件失败: %v", err)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatalf("设置配置文件时间戳失败: %v", err)
		}
	}
}

func TestConfigWatcher_InitialDoubleCheckBadConfigAndRecovery(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t0 := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)

	writeConfigFile(t, cfgPath, validConfigV1, t0)

	w := NewConfigWatcher(cfgPath)
	cfg, err := w.LoadInitial()
	if err != nil {
		t.Fatalf("LoadInitial 失败: %v", err)
	}
	if cfg == nil || cfg.Tasks[0].Title != "月初归档 V1" {
		t.Fatalf("初始配置内容不符: %+v", cfg)
	}

	// 无变更时 Poll 不应触发重载或报错。
	res := w.Poll()
	if res.Reloaded || res.Pending || res.Err != nil || res.ShouldNotifyError {
		t.Fatalf("无变更 Poll 结果异常: %+v", res)
	}

	// 写入新合法配置 V2：
	// 第 1 次 Poll 应进入 Pending（防半写等待稳定），当前配置仍为 V1。
	writeConfigFile(t, cfgPath, validConfigV2, t0.Add(2*time.Second))
	res1 := w.Poll()
	if !res1.Pending || res1.Reloaded || res1.Err != nil {
		t.Fatalf("首次检测到变更应返回 Pending=true，实际 %+v", res1)
	}
	if w.Current().Tasks[0].Title != "月初归档 V1" {
		t.Fatalf("Pending 阶段不应切换生效配置")
	}

	// 第 2 次 Poll 摘要与上次一致：即使 Stat 未变也应完成热重载，切换为 V2。
	res2 := w.Poll()
	if !res2.Reloaded || res2.Pending || res2.Err != nil || res2.Config == nil {
		t.Fatalf("二次同摘要应触发 Reloaded=true，实际 %+v", res2)
	}
	if w.Current().Tasks[0].Title != "月初归档 V2" || w.Current().Settings.WindowMode != "pin_top" {
		t.Fatalf("热重载后配置未生效: %+v", w.Current())
	}

	// 写入坏配置 A：
	// 第 1 次 Poll 进入 Pending；第 2 次 Poll 稳定后解析失败，保留内存中 V2 且 ShouldNotifyError=true。
	writeConfigFile(t, cfgPath, brokenConfigSyntaxA, t0.Add(4*time.Second))
	resBad1 := w.Poll()
	if !resBad1.Pending || resBad1.Err != nil {
		t.Fatalf("坏配置首次 Poll 应先 Pending 防半写，实际 %+v", resBad1)
	}
	resBad2 := w.Poll()
	if resBad2.Err == nil || !resBad2.ShouldNotifyError || resBad2.Reloaded {
		t.Fatalf("坏配置稳定后应报错并通知一次，实际 %+v", resBad2)
	}
	if w.Current() == nil || w.Current().Tasks[0].Title != "月初归档 V2" {
		t.Fatalf("坏配置不应破坏内存中原有有效配置")
	}

	// 同一坏配置 A 再次 Poll（未改动）：不应重复弹窗。
	resBad3 := w.Poll()
	if resBad3.ShouldNotifyError || resBad3.Reloaded {
		t.Fatalf("同一坏配置不应重复弹窗: %+v", resBad3)
	}

	// 即使仅刷新了坏配置 A 的时间戳（内容摘要不变），稳定后也不应重复弹窗。
	writeConfigFile(t, cfgPath, brokenConfigSyntaxA, t0.Add(6*time.Second))
	_ = w.Poll() // pending
	resBadTouch := w.Poll()
	if resBadTouch.Err == nil || resBadTouch.ShouldNotifyError {
		t.Fatalf("相同坏摘要刷新时间戳后不应重复弹窗: %+v", resBadTouch)
	}

	// 替换为新的坏配置 B（摘要不同）：稳定后应再次通知。
	writeConfigFile(t, cfgPath, brokenConfigSyntaxB, t0.Add(8*time.Second))
	_ = w.Poll() // pending
	resBadB := w.Poll()
	if resBadB.Err == nil || !resBadB.ShouldNotifyError {
		t.Fatalf("新坏配置摘要应触发通知: %+v", resBadB)
	}
	if w.Current().Tasks[0].Title != "月初归档 V2" {
		t.Fatalf("连续坏配置后内存中有效配置仍应保留 V2")
	}

	// 修正为合法配置 V1：两次 Poll 稳定后恢复生效并清空坏配置记忆。
	writeConfigFile(t, cfgPath, validConfigV1, t0.Add(10*time.Second))
	if r := w.Poll(); !r.Pending {
		t.Fatalf("修正配置首次 Poll 应 Pending，实际 %+v", r)
	}
	if r := w.Poll(); !r.Reloaded || r.Err != nil {
		t.Fatalf("修正配置二次 Poll 应生效，实际 %+v", r)
	}
	if w.Current().Tasks[0].Title != "月初归档 V1" || w.LastError() != nil {
		t.Fatalf("修正后配置或错误状态未恢复: cfg=%+v err=%v", w.Current(), w.LastError())
	}
}

func TestConfigWatcher_ReadOnlyPermissionAndManualReloadSameTimestamp(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	fixedTS := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

	writeConfigFile(t, cfgPath, validConfigV1, fixedTS)
	// 将配置文件设为只读权限 0444，验证严格只读加载正常工作。
	if err := os.Chmod(cfgPath, 0o444); err != nil {
		t.Fatalf("设置 0444 权限失败: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(cfgPath, 0o600)
	})

	w := NewConfigWatcher(cfgPath)
	cfg, err := w.LoadInitial()
	if err != nil {
		t.Fatalf("只读权限 0444 下 LoadInitial 失败: %v", err)
	}
	if cfg.Tasks[0].Title != "月初归档 V1" {
		t.Fatalf("只读配置内容异常: %+v", cfg)
	}

	// 模拟外部覆盖文件但保留了完全相同的 ModTime（且修改权限后恢复 0444）。
	if err := os.Chmod(cfgPath, 0o600); err != nil {
		t.Fatal(err)
	}
	// 构造与 V1 等长或不等长但时间戳完全一致的内容，这里用 V2（即使大小也相同，ReloadNow 也会强读）。
	sameLenV1Edited := `{
  "schema_version": 1,
  "settings": {
    "window_mode": "edge_hide",
    "edge_side": "right",
    "auto_hide_delay_ms": 400,
    "opacity": 0.95,
    "sound_enabled": false,
    "default_remind_time": "09:30",
    "startup_missed_reminder": true,
    "auto_start": false
  },
  "holidays": {
    "2026": {
      "off": ["2026-01-01"],
      "work": ["2026-01-04"]
    }
  },
  "tasks": [
    {
      "id": "monthly_archive",
      "title": "月初归档 V9",
      "schedule": {
        "type": "nth_workday",
        "nth": 1
      }
    }
  ]
}
`
	if len(sameLenV1Edited) != len(validConfigV1) {
		t.Fatalf("测试前提错误：期望等长字节 %d vs %d", len(sameLenV1Edited), len(validConfigV1))
	}
	writeConfigFile(t, cfgPath, sameLenV1Edited, fixedTS)
	if err := os.Chmod(cfgPath, 0o444); err != nil {
		t.Fatal(err)
	}

	// 同大小同时间戳，自动 Poll 不会察觉；手动 ReloadNow 必须立即捕捉并生效。
	if r := w.Poll(); r.Reloaded || r.Pending {
		t.Fatalf("同大小同时间戳 Poll 应跳过读取，实际 %+v", r)
	}
	res := w.ReloadNow()
	if !res.Reloaded || res.Err != nil || w.Current().Tasks[0].Title != "月初归档 V9" {
		t.Fatalf("ReloadNow 未捕捉同时间戳覆写: res=%+v current=%+v", res, w.Current())
	}
}

func TestConfigWatcher_LoadInitialBrokenKeepsNilCurrent(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeConfigFile(t, cfgPath, brokenConfigSyntaxA, time.Now())

	w := NewConfigWatcher(cfgPath)
	cfg, err := w.LoadInitial()
	if err == nil || cfg != nil || w.Current() != nil {
		t.Fatalf("初始坏配置应返回错误且 Current()==nil，实际 cfg=%v err=%v", cfg, err)
	}

	// 用户修复文件后，双检 Poll 应自动加载生效。
	writeConfigFile(t, cfgPath, validConfigV1, time.Now().Add(2*time.Second))
	if r := w.Poll(); !r.Pending {
		t.Fatalf("修复后首次 Poll 应 Pending，实际 %+v", r)
	}
	if r := w.Poll(); !r.Reloaded || r.Err != nil || w.Current() == nil {
		t.Fatalf("修复后二次 Poll 应成功加载，实际 %+v", r)
	}
}

func TestConfigWatcher_RejectsIncompleteTopLevelConfigAndKeepsCurrent(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t0 := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)

	writeConfigFile(t, cfgPath, validConfigV1, t0)
	w := NewConfigWatcher(cfgPath)
	if _, err := w.LoadInitial(); err != nil {
		t.Fatalf("LoadInitial 失败: %v", err)
	}

	badPayloads := []string{
		`{"schema_version":1}`,
		`{"schema_version":1,"settings":{},"holidays":{},"tasks":null}`,
		`{"schema_version":1,"settings":{},"holidays":null,"tasks":[]}`,
	}
	for i, bad := range badPayloads {
		writeConfigFile(t, cfgPath, bad, t0.Add(time.Duration(i+1)*2*time.Second))
		if r1 := w.Poll(); !r1.Pending {
			t.Fatalf("case %d 首次 Poll 应 Pending，实际 %+v", i, r1)
		}
		r2 := w.Poll()
		if r2.Err == nil || r2.Reloaded {
			t.Fatalf("case %d 残缺配置必须被拒绝，实际 %+v", i, r2)
		}
		if w.Current() == nil || len(w.Current().Tasks) != 1 || w.Current().Tasks[0].Title != "月初归档 V1" {
			t.Fatalf("case %d 内存中上一份有效配置被污染: %+v", i, w.Current())
		}
	}
}

func TestConfigWatcher_RejectsCaseAliasAndDuplicateTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t0 := time.Date(2026, 11, 25, 11, 30, 0, 0, time.UTC)

	writeConfigFile(t, cfgPath, validConfigV1, t0)
	w := NewConfigWatcher(cfgPath)
	if _, err := w.LoadInitial(); err != nil {
		t.Fatalf("LoadInitial 失败: %v", err)
	}

	badPayloads := []string{
		`{"schema_version":1,"settings":{},"holidays":{},"tasks":[{"id":"t1","title":"X","schedule":{"type":"manual_recurring"}}],"TASKS":null}`,
		`{"schema_version":1,"settings":{},"holidays":{},"tasks":[{"id":"t1","title":"X","schedule":{"type":"manual_recurring"}}],"tasks":[]}`,
		`{"schema_version":1,"Settings":{},"holidays":{},"tasks":[]}`,
	}

	for i, bad := range badPayloads {
		writeConfigFile(t, cfgPath, bad, t0.Add(time.Duration(i+1)*2*time.Second))
		if r1 := w.Poll(); !r1.Pending {
			t.Fatalf("case %d 首次 Poll 应 Pending，实际 %+v", i, r1)
		}
		r2 := w.Poll()
		if r2.Err == nil || r2.Reloaded {
			t.Fatalf("case %d 大小写别名或重复键配置必须被拒绝，实际 %+v", i, r2)
		}
		if w.Current() == nil || len(w.Current().Tasks) != 1 || w.Current().Tasks[0].Title != "月初归档 V1" {
			t.Fatalf("case %d 内存中原有有效配置必须保持不变: %+v", i, w.Current())
		}
	}
}
