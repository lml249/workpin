package core

import (
	"testing"
	"time"

	"workpin/internal/config"
)

func officialHolidays2026And2027() map[string]config.YearHolidays {
	return map[string]config.YearHolidays{
		"2026": {
			Off: []string{
				"2026-01-01", "2026-01-02", "2026-01-03",
				"2026-02-15", "2026-02-16", "2026-02-17", "2026-02-18", "2026-02-19",
				"2026-02-20", "2026-02-21", "2026-02-22", "2026-02-23",
				"2026-04-04", "2026-04-05", "2026-04-06",
				"2026-05-01", "2026-05-02", "2026-05-03", "2026-05-04", "2026-05-05",
				"2026-06-19", "2026-06-20", "2026-06-21",
				"2026-09-25", "2026-09-26", "2026-09-27",
				"2026-10-01", "2026-10-02", "2026-10-03", "2026-10-04", "2026-10-05", "2026-10-06", "2026-10-07",
			},
			Work: []string{
				"2026-01-04", "2026-02-14", "2026-02-28", "2026-05-09", "2026-09-20", "2026-10-10",
			},
		},
		"2027": {
			Off: []string{
				"2027-01-01", "2027-01-02", "2027-01-03",
				"2027-02-05", "2027-02-06", "2027-02-07", "2027-02-08", "2027-02-09",
				"2027-02-10", "2027-02-11", "2027-02-12", "2027-02-13",
				"2027-04-03", "2027-04-04", "2027-04-05",
				"2027-05-01", "2027-05-02", "2027-05-03", "2027-05-04", "2027-05-05",
				"2027-06-09", "2027-09-15",
				"2027-10-01", "2027-10-02", "2027-10-03", "2027-10-04", "2027-10-05", "2027-10-06", "2027-10-07",
			},
			Work: []string{
				"2027-01-31", "2027-02-14", "2027-05-08", "2027-09-26", "2027-10-09",
			},
		},
	}
}

func TestHolidayCalendar2026And2027Official(t *testing.T) {
	cal := NewHolidayCalendar(officialHolidays2026And2027())

	cases := []struct {
		date string
		want bool
		desc string
	}{
		{"2026-09-20", true, "2026-09-20 周日调休补班，必须为工作日"},
		{"2026-09-27", false, "2026-09-27 中秋放假，必须为休息日"},
		{"2027-01-31", true, "2027-01-31 周日春节调休补班，必须为工作日"},
		{"2026-01-01", false, "2026 元旦放假"},
		{"2026-01-04", true, "2026-01-04 周日补班"},
		{"2026-02-14", true, "2026-02-14 周六春节前补班"},
		{"2026-02-16", false, "2026 春节法定假期"},
		{"2026-02-28", true, "2026-02-28 周六春节后补班"},
		{"2027-02-14", true, "2027-02-14 周日春节补班"},
		{"2026-10-10", true, "2026-10-10 周六国庆补班"},
		{"2026-11-25", true, "常规周三工作日"},
		{"2026-11-28", false, "常规周六休息日"},
	}

	for _, tc := range cases {
		d, err := ParseDate(tc.date)
		if err != nil {
			t.Fatalf("ParseDate(%s): %v", tc.date, err)
		}
		if got := cal.IsWorkday(d); got != tc.want {
			t.Errorf("%s (%s): IsWorkday = %v, want %v", tc.date, tc.desc, got, tc.want)
		}
	}

	if !cal.HasYear(2026) || !cal.HasYear(2027) {
		t.Fatalf("expected HasYear(2026) and HasYear(2027) to be true")
	}
	if cal.HasYear(2028) {
		t.Fatalf("expected HasYear(2028) to be false")
	}

	// 缺失年份 2028 自动按周一至周五兜底。
	missing := cal.MissingYears(2028, 2026, 2028)
	if len(missing) != 1 || missing[0] != 2028 {
		t.Fatalf("MissingYears = %v, want [2028]", missing)
	}
	// 2028-02-29 是周二（闰年），应为工作日；2028-02-26 是周六，应为休息日。
	if !cal.IsWorkday(NewDate(2028, time.February, 29)) {
		t.Errorf("2028-02-29 (Tue) should be workday by fallback")
	}
	if cal.IsWorkday(NewDate(2028, time.February, 26)) {
		t.Errorf("2028-02-26 (Sat) should be rest day by fallback")
	}
}

func TestLeapYearAndOverflowClamp(t *testing.T) {
	if got := DaysInMonth(2026, time.February); got != 28 {
		t.Errorf("2026-02 DaysInMonth = %d, want 28", got)
	}
	if got := DaysInMonth(2028, time.February); got != 29 {
		t.Errorf("2028-02 DaysInMonth = %d, want 29", got)
	}
	if got := ClampDay(2026, time.February, 31); !got.Equal(NewDate(2026, time.February, 28)) {
		t.Errorf("ClampDay(2026-02, 31) = %s, want 2026-02-28", got)
	}
	if got := ClampDay(2028, time.February, 31); !got.Equal(NewDate(2028, time.February, 29)) {
		t.Errorf("ClampDay(2028-02, 31) = %s, want 2028-02-29", got)
	}
}

func TestShiftToWorkdayClampedInMonth(t *testing.T) {
	cal := NewHolidayCalendar(officialHolidays2026And2027())

	// 2026-05-31 是周日，本月无更晚工作日，next_workday 应反向回退到 2026-05-29（周五）。
	d, ok := cal.ShiftToWorkday(NewDate(2026, time.May, 31), config.HolidayAdjustNextWorkday)
	if !ok || !d.Equal(NewDate(2026, time.May, 29)) {
		t.Fatalf("next_workday month-end fallback = (%s, %v), want (2026-05-29, true)", d, ok)
	}

	// 2026-01-01~03 均为元旦放假，prev_workday 在月初无更早工作日，应反向回退到 2026-01-04（周日调休补班）。
	d, ok = cal.ShiftToWorkday(NewDate(2026, time.January, 1), config.HolidayAdjustPrevWorkday)
	if !ok || !d.Equal(NewDate(2026, time.January, 4)) {
		t.Fatalf("prev_workday month-start fallback = (%s, %v), want (2026-01-04, true)", d, ok)
	}

	// 整月无工作日兜底：将 2026-02 全部 28 天标为 off。
	allOff := make([]string, 0, 28)
	for day := 1; day <= 28; day++ {
		allOff = append(allOff, NewDate(2026, time.February, day).String())
	}
	zeroCal := NewHolidayCalendar(map[string]config.YearHolidays{
		"2026": {Off: allOff},
	})
	clamped := NewDate(2026, time.February, 15)
	d, ok = zeroCal.ShiftToWorkday(clamped, config.HolidayAdjustNextWorkday)
	if ok || !d.Equal(clamped) {
		t.Fatalf("all-off month fallback = (%s, %v), want (%s, false)", d, ok, clamped)
	}
}

func TestWorkdayIndexAndAddWorkdaysCrossMonth(t *testing.T) {
	cal := NewHolidayCalendar(officialHolidays2026And2027())

	// 2026-01-01~03 休，2026-01-04 补班为本月第 1 个工作日。
	if got := cal.WorkdayIndex(NewDate(2026, time.January, 3)); got != 0 {
		t.Errorf("2026-01-03 WorkdayIndex = %d, want 0", got)
	}
	if got := cal.WorkdayIndex(NewDate(2026, time.January, 4)); got != 1 {
		t.Errorf("2026-01-04 WorkdayIndex = %d, want 1", got)
	}

	// 2026-09-30 后数 2 个工作日：10-01..10-07 放假，第 1 个是 10-08，第 2 个是 10-09。
	got := cal.AddWorkdays(NewDate(2026, time.September, 30), 2)
	want := NewDate(2026, time.October, 9)
	if !got.Equal(want) {
		t.Errorf("AddWorkdays(2026-09-30, 2) = %s, want %s", got, want)
	}
}
