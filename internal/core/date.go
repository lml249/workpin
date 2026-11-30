package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Date 表示不含时分秒的纯日历日期值类型。
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// NewDate 构造指定年月日的 Date。
func NewDate(year int, month time.Month, day int) Date {
	return Date{Year: year, Month: month, Day: day}
}

// DateFromTime 从 time.Time 提取本地日历日期。
func DateFromTime(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// ParseDate 严格解析 YYYY-MM-DD 格式日期。
func ParseDate(s string) (Date, error) {
	if len(s) != 10 {
		return Date{}, fmt.Errorf("非法日期格式 %q，期望 YYYY-MM-DD", s)
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Format("2006-01-02") != s {
		return Date{}, fmt.Errorf("非法日历日期 %q", s)
	}
	return DateFromTime(t), nil
}

// IsZero 返回日期是否为零值。
func (d Date) IsZero() bool {
	return d.Year == 0 && d.Month == 0 && d.Day == 0
}

// Format 按 Go 时间布局格式化日期（如 "2006-01-02"）。
func (d Date) Format(layout string) string {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Format(layout)
}

// String 返回标准 YYYY-MM-DD 字符串。
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// MonthKey 返回 YYYY-MM 归档月份键。
func (d Date) MonthKey() string {
	return FormatMonthKey(d.Year, d.Month)
}

// Equal 判断两日期是否相等。
func (d Date) Equal(other Date) bool {
	return d.Year == other.Year && d.Month == other.Month && d.Day == other.Day
}

// Compare 比较两日期：d < other 返回 -1，相等返回 0，d > other 返回 1。
func (d Date) Compare(other Date) int {
	if d.Year != other.Year {
		if d.Year < other.Year {
			return -1
		}
		return 1
	}
	if d.Month != other.Month {
		if d.Month < other.Month {
			return -1
		}
		return 1
	}
	if d.Day != other.Day {
		if d.Day < other.Day {
			return -1
		}
		return 1
	}
	return 0
}

// Before 判断 d 是否严格早于 other。
func (d Date) Before(other Date) bool {
	return d.Compare(other) < 0
}

// After 判断 d 是否严格晚于 other。
func (d Date) After(other Date) bool {
	return d.Compare(other) > 0
}

// AddDays 返回加减指定天数后的新日期。
func (d Date) AddDays(days int) Date {
	t := time.Date(d.Year, d.Month, d.Day+days, 0, 0, 0, 0, time.UTC)
	return DateFromTime(t)
}

// Weekday 返回该日期对应的星期几。
func (d Date) Weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Weekday()
}

// LocalMidnight 返回指定时区的当日 00:00:00 时刻（loc 为 nil 时使用 time.Local）。
func (d Date) LocalMidnight(loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// AtTime 将当日与 HH:MM 时刻拼接为指定时区的 time.Time。
func (d Date) AtTime(hhmm string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.Local
	}
	parts := strings.Split(hhmm, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return time.Time{}, fmt.Errorf("非法时刻 %q，期望 HH:MM", hhmm)
	}
	hh, err1 := strconv.Atoi(parts[0])
	mm, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return time.Time{}, fmt.Errorf("非法时刻 %q，期望 00:00~23:59", hhmm)
	}
	return time.Date(d.Year, d.Month, d.Day, hh, mm, 0, 0, loc), nil
}

// DaysInMonth 返回指定年月的总天数（自动处理闰年 2 月 29 天）。
func DaysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// LastDayOfMonth 返回指定年月的最后一天。
func LastDayOfMonth(year int, month time.Month) Date {
	return NewDate(year, month, DaysInMonth(year, month))
}

// ClampDay 将目标日号夹取到指定年月的合法范围 [1, DaysInMonth]。
func ClampDay(year int, month time.Month, day int) Date {
	if day < 1 {
		day = 1
	}
	maxDay := DaysInMonth(year, month)
	if day > maxDay {
		day = maxDay
	}
	return NewDate(year, month, day)
}

// PrevMonth 返回上一个自然年和月。
func PrevMonth(year int, month time.Month) (int, time.Month) {
	if month == time.January {
		return year - 1, time.December
	}
	return year, month - 1
}

// NextMonth 返回下一个自然年和月。
func NextMonth(year int, month time.Month) (int, time.Month) {
	if month == time.December {
		return year + 1, time.January
	}
	return year, month + 1
}

// FormatMonthKey 将年月格式化为 YYYY-MM。
func FormatMonthKey(year int, month time.Month) string {
	return fmt.Sprintf("%04d-%02d", year, int(month))
}

// ParseMonthKey 解析 YYYY-MM 月份键。
func ParseMonthKey(key string) (int, time.Month, error) {
	if len(key) != 7 || key[4] != '-' {
		return 0, 0, fmt.Errorf("非法月份键 %q，期望 YYYY-MM", key)
	}
	year, err1 := strconv.Atoi(key[0:4])
	mon, err2 := strconv.Atoi(key[5:7])
	if err1 != nil || err2 != nil || mon < 1 || mon > 12 {
		return 0, 0, fmt.Errorf("非法月份键 %q", key)
	}
	return year, time.Month(mon), nil
}
