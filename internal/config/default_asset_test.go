package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultConfigAsset(t *testing.T) {
	assetPath := filepath.Join("..", "..", "assets", "config.default.json")
	raw, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatalf("读取默认配置模板失败 (%s): %v", assetPath, err)
	}

	cfg, err := ParseBytes(raw)
	if err != nil {
		t.Fatalf("默认配置模板校验失败: %v", err)
	}

	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.Settings.WindowMode != WindowModeEdgeHide {
		t.Errorf("window_mode = %q, want %q", cfg.Settings.WindowMode, WindowModeEdgeHide)
	}
	if cfg.Settings.SoundEnabled {
		t.Errorf("sound_enabled = true, want false (默认静音)")
	}
	if !cfg.Settings.StartupMissedReminder {
		t.Errorf("startup_missed_reminder = false, want true")
	}
	if cfg.Settings.AutoStart {
		t.Errorf("auto_start = true, want false")
	}

	// 校验 2026 节假日与调休补班表（33 天 off / 6 天 work，含 9/20 补班、9/27 休）
	h2026, ok := cfg.Holidays["2026"]
	if !ok {
		t.Fatalf("缺少 2026 年节假日配置")
	}
	if len(h2026.Off) != 33 {
		t.Errorf("2026 off 天数 = %d, want 33", len(h2026.Off))
	}
	if len(h2026.Work) != 6 {
		t.Errorf("2026 work 天数 = %d, want 6", len(h2026.Work))
	}
	if !slices.Contains(h2026.Work, "2026-09-20") {
		t.Errorf("2026 work 缺少 2026-09-20 补班日")
	}
	if !slices.Contains(h2026.Off, "2026-09-27") {
		t.Errorf("2026 off 缺少 2026-09-27 放假日")
	}

	// 校验 2027 节假日与调休补班表（29 天 off / 5 天 work，含 1/31 补班）
	h2027, ok := cfg.Holidays["2027"]
	if !ok {
		t.Fatalf("缺少 2027 年节假日配置")
	}
	if len(h2027.Off) != 29 {
		t.Errorf("2027 off 天数 = %d, want 29", len(h2027.Off))
	}
	if len(h2027.Work) != 5 {
		t.Errorf("2027 work 天数 = %d, want 5", len(h2027.Work))
	}
	if !slices.Contains(h2027.Work, "2027-01-31") {
		t.Errorf("2027 work 缺少 2027-01-31 补班日")
	}

	// 校验覆盖全部 5 类 schedule.type、正负 nth_workday、SOP 子步骤及年月占位符
	seenTypes := make(map[string]bool)
	hasPositiveNth := false
	hasNegativeNth := false
	hasYYYY := false
	hasMM := false
	hasYYYYMM := false
	hasSteps := false

	for _, task := range cfg.Tasks {
		seenTypes[task.Schedule.Type] = true
		if task.Schedule.Type == ScheduleTypeNthWorkday {
			if task.Schedule.Nth > 0 {
				hasPositiveNth = true
			} else if task.Schedule.Nth < 0 {
				hasNegativeNth = true
			}
		}
		if len(task.Steps) > 0 {
			hasSteps = true
		}
		for _, p := range task.Paths {
			if strings.Contains(p.Path, "{YYYY}") {
				hasYYYY = true
			}
			if strings.Contains(p.Path, "{MM}") {
				hasMM = true
			}
			if strings.Contains(p.Path, "{YYYYMM}") {
				hasYYYYMM = true
			}
		}
	}

	requiredTypes := []string{
		ScheduleTypeFixedDays,
		ScheduleTypeNthWorkday,
		ScheduleTypeWindow,
		ScheduleTypeAfterTask,
		ScheduleTypeManualRecurring,
	}
	for _, rt := range requiredTypes {
		if !seenTypes[rt] {
			t.Errorf("默认配置模板缺少 schedule.type = %q 的示例任务", rt)
		}
	}
	if !hasPositiveNth || !hasNegativeNth {
		t.Errorf("默认配置模板应同时包含正数与负数 nth_workday（pos=%v, neg=%v）", hasPositiveNth, hasNegativeNth)
	}
	if !hasSteps {
		t.Errorf("默认配置模板应包含 SOP 子步骤示例")
	}
	if !hasYYYY || !hasMM || !hasYYYYMM {
		t.Errorf("默认配置模板路径应覆盖 {YYYY}/{MM}/{YYYYMM} 占位符（YYYY=%v, MM=%v, YYYYMM=%v）", hasYYYY, hasMM, hasYYYYMM)
	}
}
