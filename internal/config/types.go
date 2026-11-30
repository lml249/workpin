package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	// CurrentSchemaVersion 是当前支持的配置 Schema 版本。
	CurrentSchemaVersion = 1

	WindowModeEdgeHide   = "edge_hide"
	WindowModePinTop     = "pin_top"
	WindowModeDesktopPin = "desktop_pin"

	EdgeSideLeft  = "left"
	EdgeSideRight = "right"

	PriorityHigh   = "high"
	PriorityNormal = "normal"
	PriorityLow    = "low"

	ScheduleTypeFixedDays       = "fixed_days"
	ScheduleTypeNthWorkday      = "nth_workday"
	ScheduleTypeWindow          = "window"
	ScheduleTypeAfterTask       = "after_task"
	ScheduleTypeManualRecurring = "manual_recurring"

	OverflowLastDayOfMonth = "last_day_of_month"

	HolidayAdjustKeep        = "keep"
	HolidayAdjustNextWorkday = "next_workday"
	HolidayAdjustPrevWorkday = "prev_workday"

	EndDayMonthEndLiteral = "month_end"
)

// Config 表示 config.json 的完整只读配置结构。
type Config struct {
	SchemaVersion int                     `json:"schema_version"`
	Settings      Settings                `json:"settings"`
	Holidays      map[string]YearHolidays `json:"holidays"`
	Tasks         []Task                  `json:"tasks"`
}

// Settings 表示全局应用偏好设置。
type Settings struct {
	WindowMode            string  `json:"window_mode"`
	EdgeSide              string  `json:"edge_side"`
	AutoHideDelayMS       int     `json:"auto_hide_delay_ms"`
	Opacity               float64 `json:"opacity"`
	SoundEnabled          bool    `json:"sound_enabled"`
	SoundFile             string  `json:"sound_file"`
	DefaultRemindTime     string  `json:"default_remind_time"`
	StartupMissedReminder bool    `json:"startup_missed_reminder"`
	AutoStart             bool    `json:"auto_start"`
}

// DefaultSettings 返回文档定义的默认全局设置。
func DefaultSettings() Settings {
	return Settings{
		WindowMode:            WindowModeEdgeHide,
		EdgeSide:              EdgeSideRight,
		AutoHideDelayMS:       400,
		Opacity:               0.95,
		SoundEnabled:          false,
		SoundFile:             "",
		DefaultRemindTime:     "09:30",
		StartupMissedReminder: true,
		AutoStart:             false,
	}
}

// YearHolidays 表示单年的法定放假与周末调休补班日期表。
type YearHolidays struct {
	Off  []string `json:"off"`
	Work []string `json:"work"`
}

// Task 表示一条周期性任务定义。
type Task struct {
	ID                  string     `json:"id"`
	Title               string     `json:"title"`
	Category            string     `json:"category,omitempty"`
	Enabled             *bool      `json:"enabled,omitempty"`
	Priority            string     `json:"priority,omitempty"`
	Schedule            Schedule   `json:"schedule"`
	RemindTime          string     `json:"remind_time,omitempty"`
	StrongRemind        bool       `json:"strong_remind,omitempty"`
	Hint                string     `json:"hint,omitempty"`
	Paths               []PathItem `json:"paths,omitempty"`
	Steps               []Step     `json:"steps,omitempty"`
	AutoCompleteOnSteps bool       `json:"auto_complete_on_steps,omitempty"`
}

// IsEnabled 返回任务是否启用（未填写默认 true）。
func (t Task) IsEnabled() bool {
	if t.Enabled == nil {
		return true
	}
	return *t.Enabled
}

// EffectivePriority 返回生效优先级（缺省为 normal）。
func (t Task) EffectivePriority() string {
	if t.Priority == "" {
		return PriorityNormal
	}
	return t.Priority
}

// EffectiveRemindTime 返回生效提醒时刻（缺省继承 settings.default_remind_time）。
func (t Task) EffectiveRemindTime(defaultRemindTime string) string {
	if strings.TrimSpace(t.RemindTime) != "" {
		return t.RemindTime
	}
	return defaultRemindTime
}

// PathItem 表示快捷路径项。
type PathItem struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Step 表示 SOP 子步骤项。
type Step struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Required *bool  `json:"required,omitempty"`
}

// IsRequired 返回子步骤是否必选（未填写默认 true）。
func (s Step) IsRequired() bool {
	if s.Required == nil {
		return true
	}
	return *s.Required
}

// Schedule 表示五类周期调度规则。
type Schedule struct {
	Type             string `json:"type"`
	Days             []int  `json:"days,omitempty"`
	OverflowStrategy string `json:"overflow_strategy,omitempty"`
	HolidayAdjust    string `json:"holiday_adjust,omitempty"`
	Nth              int    `json:"nth,omitempty"`
	StartDay         int    `json:"start_day,omitempty"`
	EndDay           EndDay `json:"end_day,omitempty"`
	DailyRemind      *bool  `json:"daily_remind,omitempty"`
	DependsOn        string `json:"depends_on,omitempty"`
	OffsetWorkdays   int    `json:"offset_workdays,omitempty"`
}

// EffectiveOverflowStrategy 返回小月溢出策略（缺省为 last_day_of_month）。
func (s Schedule) EffectiveOverflowStrategy() string {
	if s.OverflowStrategy == "" {
		return OverflowLastDayOfMonth
	}
	return s.OverflowStrategy
}

// EffectiveHolidayAdjust 返回节假日调整策略（缺省为 keep）。
func (s Schedule) EffectiveHolidayAdjust() string {
	if s.HolidayAdjust == "" {
		return HolidayAdjustKeep
	}
	return s.HolidayAdjust
}

// IsDailyRemind 返回窗口期任务（window 或配置了 end_day 的 after_task）是否每日提醒（缺省为 true）。
func (s Schedule) IsDailyRemind() bool {
	if s.DailyRemind == nil {
		return true
	}
	return *s.DailyRemind
}

// EndDay 表示 window 或带窗口期 after_task 规则的结束日：兼容整数 1..31 或字符串 "month_end"。
type EndDay struct {
	Set      bool
	MonthEnd bool
	Day      int
}

// EndDayNumber 构造整数日号类型的 EndDay。
func EndDayNumber(day int) EndDay {
	return EndDay{Set: true, Day: day}
}

// EndDayMonthEnd 构造 "month_end" 类型的 EndDay。
func EndDayMonthEnd() EndDay {
	return EndDay{Set: true, MonthEnd: true}
}

// MarshalJSON 将 EndDay 编码为整数、"month_end" 或 null。
func (e EndDay) MarshalJSON() ([]byte, error) {
	if !e.Set {
		return []byte("null"), nil
	}
	if e.MonthEnd {
		return json.Marshal(EndDayMonthEndLiteral)
	}
	return []byte(strconv.Itoa(e.Day)), nil
}

// UnmarshalJSON 将 JSON 中的整数或 "month_end" 解码为 EndDay。
func (e *EndDay) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*e = EndDay{}
		return nil
	}

	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("end_day 字符串解析失败: %w", err)
		}
		if s != EndDayMonthEndLiteral {
			return fmt.Errorf("end_day 仅支持 1~31 整数或 %q，收到 %q", EndDayMonthEndLiteral, s)
		}
		*e = EndDayMonthEnd()
		return nil
	}

	// 严格要求纯整数，拒绝小数、布尔值、对象或数组。
	raw := string(trimmed)
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("end_day 必须为 1~31 整数或 %q，收到 %s", EndDayMonthEndLiteral, raw)
	}
	*e = EndDayNumber(n)
	return nil
}

// BoolPtr 返回指向 bool 的指针，便于构造测试配置。
func BoolPtr(v bool) *bool {
	return &v
}
