package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultSettingsAndImplicitDefaults(t *testing.T) {
	raw := []byte(`{
		"schema_version": 1,
		"settings": {},
		"holidays": {},
		"tasks": [
			{
				"id": "t1",
				"title": "默认字段测试",
				"schedule": {
					"type": "fixed_days",
					"days": [10]
				},
				"steps": [
					{"id": "s1", "text": "步骤一"}
				]
			},
			{
				"id": "t2",
				"title": "显式关闭测试",
				"enabled": false,
				"schedule": {
					"type": "window",
					"start_day": 1,
					"end_day": "month_end",
					"daily_remind": false
				},
				"steps": [
					{"id": "s1", "text": "可选步骤", "required": false}
				]
			}
		]
	}`)

	cfg, err := ParseBytes(raw)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}

	wantDef := DefaultSettings()
	if cfg.Settings != wantDef {
		t.Fatalf("settings mismatch: got %+v, want %+v", cfg.Settings, wantDef)
	}

	if !cfg.Tasks[0].IsEnabled() {
		t.Errorf("tasks[0] enabled should default to true")
	}
	if cfg.Tasks[0].Priority != PriorityNormal {
		t.Errorf("tasks[0] priority = %q, want %q", cfg.Tasks[0].Priority, PriorityNormal)
	}
	if cfg.Tasks[0].Schedule.OverflowStrategy != OverflowLastDayOfMonth {
		t.Errorf("overflow_strategy = %q, want %q", cfg.Tasks[0].Schedule.OverflowStrategy, OverflowLastDayOfMonth)
	}
	if cfg.Tasks[0].Schedule.HolidayAdjust != HolidayAdjustKeep {
		t.Errorf("holiday_adjust = %q, want %q", cfg.Tasks[0].Schedule.HolidayAdjust, HolidayAdjustKeep)
	}
	if !cfg.Tasks[0].Steps[0].IsRequired() {
		t.Errorf("tasks[0].steps[0].required should default to true")
	}

	if cfg.Tasks[1].IsEnabled() {
		t.Errorf("tasks[1] explicit enabled=false should be false")
	}
	if cfg.Tasks[1].Schedule.IsDailyRemind() {
		t.Errorf("tasks[1] explicit daily_remind=false should be false")
	}
	if cfg.Tasks[1].Steps[0].IsRequired() {
		t.Errorf("tasks[1].steps[0] explicit required=false should be false")
	}
}

func TestEndDayJSONRoundTrip(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		want      EndDay
		wantMarsh string
		wantErr   bool
	}{
		{"integer", `25`, EndDayNumber(25), `25`, false},
		{"month_end", `"month_end"`, EndDayMonthEnd(), `"month_end"`, false},
		{"null", `null`, EndDay{}, `null`, false},
		{"invalid_string", `"end"`, EndDay{}, "", true},
		{"float", `25.5`, EndDay{}, "", true},
		{"bool", `true`, EndDay{}, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got EndDay
			err := json.Unmarshal([]byte(tc.input), &got)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("marshal error: %v", err)
			}
			if string(b) != tc.wantMarsh {
				t.Fatalf("marshal = %s, want %s", string(b), tc.wantMarsh)
			}
		})
	}
}

func TestValidateErrors(t *testing.T) {
	baseValid := func() *Config {
		return &Config{
			SchemaVersion: 1,
			Settings:      DefaultSettings(),
			Holidays: map[string]YearHolidays{
				"2026": {
					Off:  []string{"2026-01-01"},
					Work: []string{"2026-01-04"},
				},
			},
			Tasks: []Task{
				{
					ID:    "base_task",
					Title: "基础任务",
					Schedule: Schedule{
						Type: ScheduleTypeFixedDays,
						Days: []int{10},
					},
				},
			},
		}
	}

	cases := []struct {
		name        string
		mutate      func(*Config)
		wantContain string
	}{
		{
			name:        "bad_schema_version",
			mutate:      func(c *Config) { c.SchemaVersion = 2 },
			wantContain: "schema_version",
		},
		{
			name:        "bad_window_mode",
			mutate:      func(c *Config) { c.Settings.WindowMode = "floating" },
			wantContain: "settings.window_mode",
		},
		{
			name:        "bad_edge_side",
			mutate:      func(c *Config) { c.Settings.EdgeSide = "top" },
			wantContain: "settings.edge_side",
		},
		{
			name:        "negative_auto_hide_delay",
			mutate:      func(c *Config) { c.Settings.AutoHideDelayMS = -1 },
			wantContain: "settings.auto_hide_delay_ms",
		},
		{
			name:        "opacity_too_low",
			mutate:      func(c *Config) { c.Settings.Opacity = 0.5 },
			wantContain: "settings.opacity",
		},
		{
			name:        "opacity_too_high",
			mutate:      func(c *Config) { c.Settings.Opacity = 1.1 },
			wantContain: "settings.opacity",
		},
		{
			name:        "bad_default_remind_time",
			mutate:      func(c *Config) { c.Settings.DefaultRemindTime = "24:00" },
			wantContain: "settings.default_remind_time",
		},
		{
			name: "bad_holiday_year_key",
			mutate: func(c *Config) {
				c.Holidays["26"] = YearHolidays{}
			},
			wantContain: "holidays.26",
		},
		{
			name: "holiday_wrong_year",
			mutate: func(c *Config) {
				c.Holidays["2026"] = YearHolidays{Off: []string{"2027-01-01"}}
			},
			wantContain: "holidays.2026.off[0]",
		},
		{
			name: "holiday_invalid_date",
			mutate: func(c *Config) {
				c.Holidays["2026"] = YearHolidays{Off: []string{"2026-02-29"}}
			},
			wantContain: "holidays.2026.off[0]",
		},
		{
			name: "holiday_off_work_overlap",
			mutate: func(c *Config) {
				c.Holidays["2026"] = YearHolidays{
					Off:  []string{"2026-09-25"},
					Work: []string{"2026-09-25"},
				}
			},
			wantContain: "holidays.2026.work[0]",
		},
		{
			name: "task_id_illegal_hash",
			mutate: func(c *Config) {
				c.Tasks[0].ID = "bad#id"
			},
			wantContain: "tasks[0].id",
		},
		{
			name: "task_id_illegal_at",
			mutate: func(c *Config) {
				c.Tasks[0].ID = "bad@id"
			},
			wantContain: "tasks[0].id",
		},
		{
			name: "task_id_duplicate",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks, Task{
					ID:       "base_task",
					Title:    "重复",
					Schedule: Schedule{Type: ScheduleTypeManualRecurring},
				})
			},
			wantContain: "tasks[1].id",
		},
		{
			name: "task_empty_title",
			mutate: func(c *Config) {
				c.Tasks[0].Title = "   "
			},
			wantContain: "tasks[0].title",
		},
		{
			name: "task_bad_priority",
			mutate: func(c *Config) {
				c.Tasks[0].Priority = "urgent"
			},
			wantContain: "tasks[0].priority",
		},
		{
			name: "task_bad_remind_time",
			mutate: func(c *Config) {
				c.Tasks[0].RemindTime = "9:30"
			},
			wantContain: "tasks[0].remind_time",
		},
		{
			name: "task_duplicate_step_id",
			mutate: func(c *Config) {
				c.Tasks[0].Steps = []Step{
					{ID: "s1", Text: "A"},
					{ID: "s1", Text: "B"},
				}
			},
			wantContain: "tasks[0].steps[1].id",
		},
		{
			name: "task_empty_path",
			mutate: func(c *Config) {
				c.Tasks[0].Paths = []PathItem{{Label: "目录", Path: ""}}
			},
			wantContain: "tasks[0].paths[0].path",
		},
		{
			name: "fixed_days_empty",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule.Days = nil
			},
			wantContain: "tasks[0].schedule.days",
		},
		{
			name: "fixed_days_duplicate_day",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule.Days = []int{10, 15, 10}
			},
			wantContain: "tasks[0].schedule.days[2]",
		},
		{
			name: "fixed_days_out_of_range",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule.Days = []int{32}
			},
			wantContain: "tasks[0].schedule.days[0]",
		},
		{
			name: "nth_workday_zero",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule = Schedule{Type: ScheduleTypeNthWorkday, Nth: 0}
			},
			wantContain: "tasks[0].schedule.nth",
		},
		{
			name: "nth_workday_out_of_range",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule = Schedule{Type: ScheduleTypeNthWorkday, Nth: 32}
			},
			wantContain: "tasks[0].schedule.nth",
		},
		{
			name: "window_end_before_start",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule = Schedule{
					Type:     ScheduleTypeWindow,
					StartDay: 20,
					EndDay:   EndDayNumber(15),
				}
			},
			wantContain: "tasks[0].schedule.end_day",
		},
		{
			name: "window_missing_end_day",
			mutate: func(c *Config) {
				c.Tasks[0].Schedule = Schedule{
					Type:     ScheduleTypeWindow,
					StartDay: 10,
				}
			},
			wantContain: "tasks[0].schedule.end_day",
		},
		{
			name: "after_task_missing_target",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks, Task{
					ID:    "dep1",
					Title: "后继",
					Schedule: Schedule{
						Type:      ScheduleTypeAfterTask,
						DependsOn: "non_existent",
					},
				})
			},
			wantContain: "tasks[1].schedule.depends_on",
		},
		{
			name: "after_task_self_depend",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks, Task{
					ID:    "self_dep",
					Title: "自依赖",
					Schedule: Schedule{
						Type:      ScheduleTypeAfterTask,
						DependsOn: "self_dep",
					},
				})
			},
			wantContain: "不能依赖自身",
		},
		{
			name: "after_task_depend_manual_recurring",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks,
					Task{
						ID:       "tpl",
						Title:    "模板",
						Schedule: Schedule{Type: ScheduleTypeManualRecurring},
					},
					Task{
						ID:    "after_tpl",
						Title: "依赖模板",
						Schedule: Schedule{
							Type:      ScheduleTypeAfterTask,
							DependsOn: "tpl",
						},
					},
				)
			},
			wantContain: "manual_recurring",
		},
		{
			name: "after_task_cycle_3_nodes",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks,
					Task{ID: "a", Title: "A", Schedule: Schedule{Type: ScheduleTypeAfterTask, DependsOn: "b"}},
					Task{ID: "b", Title: "B", Schedule: Schedule{Type: ScheduleTypeAfterTask, DependsOn: "c"}},
					Task{ID: "c", Title: "C", Schedule: Schedule{Type: ScheduleTypeAfterTask, DependsOn: "a"}},
				)
			},
			wantContain: "循环依赖",
		},
		{
			name: "after_task_negative_offset",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks, Task{
					ID:    "neg",
					Title: "负偏移",
					Schedule: Schedule{
						Type:           ScheduleTypeAfterTask,
						DependsOn:      "base_task",
						OffsetWorkdays: -1,
					},
				})
			},
			wantContain: "tasks[1].schedule.offset_workdays",
		},
		{
			name: "after_task_offset_exceeds_max",
			mutate: func(c *Config) {
				c.Tasks = append(c.Tasks, Task{
					ID:    "too_far",
					Title: "超限偏移",
					Schedule: Schedule{
						Type:           ScheduleTypeAfterTask,
						DependsOn:      "base_task",
						OffsetWorkdays: 367,
					},
				})
			},
			wantContain: "tasks[1].schedule.offset_workdays",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseValid()
			tc.mutate(cfg)
			err := Validate(cfg)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantContain)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantContain)
			}
		})
	}
}

func TestParseBytesSyntaxErrorLineColAndBOM(t *testing.T) {
	// 第 3 行第 18 列存在非法逗号后的右花括号。
	badJSON := "{\n  \"schema_version\": 1,\n  \"settings\": { , }\n}\n"
	_, err := ParseBytes([]byte(badJSON))
	if err == nil {
		t.Fatalf("expected syntax error, got nil")
	}
	var synErr *SyntaxError
	if !errors.As(err, &synErr) {
		t.Fatalf("expected *SyntaxError, got %T: %v", err, err)
	}
	if synErr.Line != 3 || synErr.Column != 17 {
		t.Fatalf("got 第 %d 行 第 %d 列, want 第 3 行 第 17 列 (msg=%s)", synErr.Line, synErr.Column, synErr.Error())
	}
	if !strings.Contains(synErr.Error(), "第 3 行 第 17 列") {
		t.Fatalf("error message missing line/col: %s", synErr.Error())
	}

	// 带 UTF-8 BOM 的合法 JSON 应正常解析。
	validWithBOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"schema_version":1,"settings":{},"holidays":{},"tasks":[]}`)...)
	cfg, err := ParseBytes(validWithBOM)
	if err != nil {
		t.Fatalf("ParseBytes with UTF-8 BOM failed: %v", err)
	}
	if cfg.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", cfg.SchemaVersion)
	}
}

func TestLoadFileReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := []byte(`{"schema_version":1,"settings":{},"holidays":{},"tasks":[]}`)
	if err := os.WriteFile(path, content, 0o444); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	cfg, hash, err := LoadFileReadOnly(path)
	if err != nil {
		t.Fatalf("LoadFileReadOnly failed on read-only file: %v", err)
	}
	if cfg.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", cfg.SchemaVersion)
	}
	wantHash := sha256.Sum256(content)
	if hash != wantHash {
		t.Fatalf("hash mismatch: got %x, want %x", hash, wantHash)
	}
}

func TestParseBytesRejectsMissingOrNullTopLevelContainers(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantFields []string
	}{
		{
			name:       "only_schema_version",
			raw:        `{"schema_version":1}`,
			wantFields: []string{"settings", "holidays", "tasks"},
		},
		{
			name:       "missing_settings",
			raw:        `{"schema_version":1,"holidays":{},"tasks":[]}`,
			wantFields: []string{"settings"},
		},
		{
			name:       "missing_holidays",
			raw:        `{"schema_version":1,"settings":{},"tasks":[]}`,
			wantFields: []string{"holidays"},
		},
		{
			name:       "missing_tasks",
			raw:        `{"schema_version":1,"settings":{},"holidays":{}}`,
			wantFields: []string{"tasks"},
		},
		{
			name:       "tasks_null",
			raw:        `{"schema_version":1,"settings":{},"holidays":{},"tasks":null}`,
			wantFields: []string{"tasks"},
		},
		{
			name:       "holidays_null",
			raw:        `{"schema_version":1,"settings":{},"holidays":null,"tasks":[]}`,
			wantFields: []string{"holidays"},
		},
		{
			name:       "settings_null",
			raw:        `{"schema_version":1,"settings":null,"holidays":{},"tasks":[]}`,
			wantFields: []string{"settings"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseBytes([]byte(tc.raw))
			if err == nil || cfg != nil {
				t.Fatalf("expected error for %s, got cfg=%+v err=%v", tc.name, cfg, err)
			}
			var vErrs ValidationErrors
			if !errors.As(err, &vErrs) {
				t.Fatalf("expected ValidationErrors, got %T: %v", err, err)
			}
			for _, field := range tc.wantFields {
				found := false
				for _, ve := range vErrs {
					if ve.Field == field {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected structured error for field %q, got %v", field, vErrs)
				}
			}
		})
	}
}

func TestParseBytesRejectsCaseAliasAndDuplicateTopLevelKeys(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "uppercase_tasks_alias_null",
			raw:  `{"schema_version":1,"settings":{},"holidays":{},"tasks":[{"id":"t1","title":"正常","schedule":{"type":"manual_recurring"}}],"TASKS":null}`,
		},
		{
			name: "duplicate_lowercase_tasks",
			raw:  `{"schema_version":1,"settings":{},"holidays":{},"tasks":[{"id":"t1","title":"正常","schedule":{"type":"manual_recurring"}}],"tasks":[]}`,
		},
		{
			name: "mixed_case_settings",
			raw:  `{"schema_version":1,"Settings":{},"holidays":{},"tasks":[]}`,
		},
		{
			name: "mixed_case_schema_version",
			raw:  `{"Schema_Version":1,"settings":{},"holidays":{},"tasks":[]}`,
		},
		{
			name: "trailing_json_value",
			raw:  `{"schema_version":1,"settings":{},"holidays":{},"tasks":[]} {}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseBytes([]byte(tc.raw))
			if err == nil || cfg != nil {
				t.Fatalf("expected error for %s, got cfg=%+v err=%v", tc.name, cfg, err)
			}
		})
	}
}

func TestValidateAfterTaskOffsetBoundary366(t *testing.T) {
	raw := []byte(`{
		"schema_version": 1,
		"settings": {},
		"holidays": {},
		"tasks": [
			{"id": "base", "title": "前置", "schedule": {"type": "fixed_days", "days": [1]}},
			{"id": "max_ok", "title": "边界366", "schedule": {"type": "after_task", "depends_on": "base", "offset_workdays": 366}}
		]
	}`)
	if _, err := ParseBytes(raw); err != nil {
		t.Fatalf("offset_workdays=366 should be valid, got %v", err)
	}
}

func TestValidateAfterTaskEndDayAndDailyRemind(t *testing.T) {
	validRaw := []byte(`{
		"schema_version": 1,
		"settings": {},
		"holidays": {},
		"tasks": [
			{"id": "base", "title": "月度前置汇总", "schedule": {"type": "fixed_days", "days": [5]}},
			{
				"id": "after_num",
				"title": "按固定截止日窗口跟进",
				"schedule": {
					"type": "after_task",
					"depends_on": "base",
					"end_day": 25
				}
			},
			{
				"id": "after_month_end",
				"title": "至月底窗口归档",
				"schedule": {
					"type": "after_task",
					"depends_on": "base",
					"end_day": "month_end",
					"daily_remind": false
				}
			},
			{
				"id": "after_legacy",
				"title": "传统单日后继",
				"schedule": {
					"type": "after_task",
					"depends_on": "base"
				}
			}
		]
	}`)
	cfg, err := ParseBytes(validRaw)
	if err != nil {
		t.Fatalf("valid after_task with end_day should pass, got %v", err)
	}
	if !cfg.Tasks[1].Schedule.EndDay.Set || cfg.Tasks[1].Schedule.EndDay.Day != 25 || !cfg.Tasks[1].Schedule.IsDailyRemind() {
		t.Fatalf("after_num schedule mismatch: %+v", cfg.Tasks[1].Schedule)
	}
	if !cfg.Tasks[2].Schedule.EndDay.Set || !cfg.Tasks[2].Schedule.EndDay.MonthEnd || cfg.Tasks[2].Schedule.IsDailyRemind() {
		t.Fatalf("after_month_end schedule mismatch: %+v", cfg.Tasks[2].Schedule)
	}
	if cfg.Tasks[3].Schedule.EndDay.Set {
		t.Fatalf("after_legacy should not have EndDay.Set=true")
	}

	invalidCases := []struct {
		name        string
		raw         string
		wantContain string
	}{
		{
			name: "end_day_zero",
			raw: `{
				"schema_version": 1, "settings": {}, "holidays": {},
				"tasks": [
					{"id": "base", "title": "前置", "schedule": {"type": "fixed_days", "days": [1]}},
					{"id": "bad0", "title": "零日", "schedule": {"type": "after_task", "depends_on": "base", "end_day": 0}}
				]
			}`,
			wantContain: "tasks[1].schedule.end_day",
		},
		{
			name: "end_day_32",
			raw: `{
				"schema_version": 1, "settings": {}, "holidays": {},
				"tasks": [
					{"id": "base", "title": "前置", "schedule": {"type": "fixed_days", "days": [1]}},
					{"id": "bad32", "title": "超限日", "schedule": {"type": "after_task", "depends_on": "base", "end_day": 32}}
				]
			}`,
			wantContain: "tasks[1].schedule.end_day",
		},
		{
			name: "end_day_bad_string",
			raw: `{
				"schema_version": 1, "settings": {}, "holidays": {},
				"tasks": [
					{"id": "base", "title": "前置", "schedule": {"type": "fixed_days", "days": [1]}},
					{"id": "badstr", "title": "非法串", "schedule": {"type": "after_task", "depends_on": "base", "end_day": "next_month"}}
				]
			}`,
			wantContain: "end_day",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBytes([]byte(tc.raw))
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantContain)
			}
		})
	}
}
