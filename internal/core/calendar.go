package core

import (
	"sort"
	"strconv"
	"time"

	"workpin/internal/config"
)

// HolidayCalendar 负责节假日表加载、四级工作日判定与工作日序列计算。
type HolidayCalendar struct {
	configuredYears map[int]bool
	workDays        map[Date]struct{}
	offDays         map[Date]struct{}
}

// NewHolidayCalendar 根据配置中的 holidays 构造日历实例。
func NewHolidayCalendar(holidays map[string]config.YearHolidays) *HolidayCalendar {
	cal := &HolidayCalendar{
		configuredYears: make(map[int]bool, len(holidays)),
		workDays:        make(map[Date]struct{}),
		offDays:         make(map[Date]struct{}),
	}

	for yearKey, yh := range holidays {
		if y, err := strconv.Atoi(yearKey); err == nil {
			cal.configuredYears[y] = true
		}
		for _, raw := range yh.Off {
			if d, err := ParseDate(raw); err == nil {
				cal.offDays[d] = struct{}{}
			}
		}
		for _, raw := range yh.Work {
			if d, err := ParseDate(raw); err == nil {
				cal.workDays[d] = struct{}{}
			}
		}
	}
	return cal
}

// HasYear 返回配置中是否包含指定年份的节假日表。
func (c *HolidayCalendar) HasYear(year int) bool {
	if c == nil {
		return false
	}
	return c.configuredYears[year]
}

// MissingYears 返回传入年份中未配置节假日表的去重升序列表。
func (c *HolidayCalendar) MissingYears(years ...int) []int {
	seen := make(map[int]struct{}, len(years))
	var missing []int
	for _, y := range years {
		if _, ok := seen[y]; ok {
			continue
		}
		seen[y] = struct{}{}
		if !c.HasYear(y) {
			missing = append(missing, y)
		}
	}
	sort.Ints(missing)
	return missing
}

// IsWorkday 严格按四级优先级判定日期是否为工作日：
// 1. holidays[year].work -> 工作日
// 2. holidays[year].off  -> 休息日
// 3. 周六/周日           -> 休息日
// 4. 周一至周五          -> 工作日
func (c *HolidayCalendar) IsWorkday(d Date) bool {
	if c != nil {
		if _, ok := c.workDays[d]; ok {
			return true
		}
		if _, ok := c.offDays[d]; ok {
			return false
		}
	}
	wd := d.Weekday()
	return wd != time.Saturday && wd != time.Sunday
}

// MonthWorkdays 返回指定年月内所有工作日的升序切片。
func (c *HolidayCalendar) MonthWorkdays(year int, month time.Month) []Date {
	total := DaysInMonth(year, month)
	res := make([]Date, 0, total)
	for day := 1; day <= total; day++ {
		d := NewDate(year, month, day)
		if c.IsWorkday(d) {
			res = append(res, d)
		}
	}
	return res
}

// WorkdayIndex 返回指定日期是当月第几个工作日（1-based）；若当日为休息日则返回 0。
func (c *HolidayCalendar) WorkdayIndex(d Date) int {
	if !c.IsWorkday(d) {
		return 0
	}
	idx := 0
	for day := 1; day <= d.Day; day++ {
		if c.IsWorkday(NewDate(d.Year, d.Month, day)) {
			idx++
		}
	}
	return idx
}

// ShiftToWorkday 按 fixed_days 节假日策略将日期调整到当月内最近工作日（严禁跨月）。
// 第二个返回值 ok 为 false 表示整月无任何工作日（兜底保留原日期）。
func (c *HolidayCalendar) ShiftToWorkday(d Date, adjust string) (Date, bool) {
	if adjust == "" || adjust == config.HolidayAdjustKeep {
		return d, true
	}
	if c.IsWorkday(d) {
		return d, true
	}

	maxDay := DaysInMonth(d.Year, d.Month)

	findLater := func() (Date, bool) {
		for day := d.Day + 1; day <= maxDay; day++ {
			cand := NewDate(d.Year, d.Month, day)
			if c.IsWorkday(cand) {
				return cand, true
			}
		}
		return Date{}, false
	}

	findEarlier := func() (Date, bool) {
		for day := d.Day - 1; day >= 1; day-- {
			cand := NewDate(d.Year, d.Month, day)
			if c.IsWorkday(cand) {
				return cand, true
			}
		}
		return Date{}, false
	}

	switch adjust {
	case config.HolidayAdjustNextWorkday:
		if found, ok := findLater(); ok {
			return found, true
		}
		if found, ok := findEarlier(); ok {
			return found, true
		}
		return d, false

	case config.HolidayAdjustPrevWorkday:
		if found, ok := findEarlier(); ok {
			return found, true
		}
		if found, ok := findLater(); ok {
			return found, true
		}
		return d, false

	default:
		return d, true
	}
}

// AddWorkdays 从 after 的次日起计数第 offset 个工作日（允许自然跨月/跨年）。
// 若 offset <= 0，直接返回 after。
func (c *HolidayCalendar) AddWorkdays(after Date, offset int) Date {
	if offset <= 0 {
		return after
	}
	cur := after
	count := 0
	// 安全上限防止极端构造数据导致死循环。
	const maxSteps = 3660
	for step := 0; step < maxSteps; step++ {
		cur = cur.AddDays(1)
		if c.IsWorkday(cur) {
			count++
			if count == offset {
				return cur
			}
		}
	}
	return after.AddDays(offset)
}
