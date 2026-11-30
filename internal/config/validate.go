package config

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ValidationError 表示单条带字段路径的配置校验错误。
type ValidationError struct {
	Field   string
	Message string
}

func (e ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// ValidationErrors 聚合多条配置校验错误，按发现顺序输出。
type ValidationErrors []ValidationError

func (errs ValidationErrors) Error() string {
	if len(errs) == 0 {
		return ""
	}
	if len(errs) == 1 {
		return "配置校验失败: " + errs[0].Error()
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("配置校验失败（共 %d 处）:", len(errs)))
	for _, err := range errs {
		b.WriteString("\n- ")
		b.WriteString(err.Error())
	}
	return b.String()
}

// Validate 对配置对象执行完整 Schema 与规则校验，并为缺省枚举字段补齐规范默认值。
func Validate(cfg *Config) error {
	if cfg == nil {
		return ValidationErrors{{Field: "", Message: "配置对象不能为空"}}
	}

	var errs ValidationErrors
	addErr := func(field, format string, args ...any) {
		errs = append(errs, ValidationError{
			Field:   field,
			Message: fmt.Sprintf(format, args...),
		})
	}

	if cfg.SchemaVersion != CurrentSchemaVersion {
		addErr("schema_version", "必须为 %d，当前为 %d", CurrentSchemaVersion, cfg.SchemaVersion)
	}

	validateSettings(&cfg.Settings, addErr)
	validateHolidays(cfg.Holidays, addErr)
	validateTasks(cfg.Tasks, addErr)

	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateSettings(s *Settings, addErr func(field, format string, args ...any)) {
	switch s.WindowMode {
	case WindowModeEdgeHide, WindowModePinTop, WindowModeDesktopPin:
	default:
		addErr("settings.window_mode", "不支持的模式 %q，仅允许 %q|%q|%q",
			s.WindowMode, WindowModeEdgeHide, WindowModePinTop, WindowModeDesktopPin)
	}

	switch s.EdgeSide {
	case EdgeSideLeft, EdgeSideRight:
	default:
		addErr("settings.edge_side", "不支持的贴边方向 %q，仅允许 %q|%q",
			s.EdgeSide, EdgeSideLeft, EdgeSideRight)
	}

	if s.AutoHideDelayMS < 0 {
		addErr("settings.auto_hide_delay_ms", "不能小于 0，当前为 %d", s.AutoHideDelayMS)
	}

	if math.IsNaN(s.Opacity) || math.IsInf(s.Opacity, 0) || s.Opacity < 0.75 || s.Opacity > 1.0 {
		addErr("settings.opacity", "必须在 [0.75, 1.0] 范围内，当前为 %v", s.Opacity)
	}

	if !IsValidHHMM(s.DefaultRemindTime) {
		addErr("settings.default_remind_time", "必须为合法 24 小时制 HH:MM（00:00~23:59），当前为 %q", s.DefaultRemindTime)
	}
}

func validateHolidays(holidays map[string]YearHolidays, addErr func(field, format string, args ...any)) {
	if len(holidays) == 0 {
		return
	}

	years := make([]string, 0, len(holidays))
	for y := range holidays {
		years = append(years, y)
	}
	sort.Strings(years)

	for _, yearKey := range years {
		yh := holidays[yearKey]
		if !isFourDigitYear(yearKey) {
			addErr("holidays."+yearKey, "年份键必须为四位数字（如 \"2026\"）")
			continue
		}

		offSet := make(map[string]struct{}, len(yh.Off))
		for i, raw := range yh.Off {
			field := fmt.Sprintf("holidays.%s.off[%d]", yearKey, i)
			if err := validateHolidayDate(raw, yearKey); err != nil {
				addErr(field, "%s", err.Error())
				continue
			}
			offSet[raw] = struct{}{}
		}

		for i, raw := range yh.Work {
			field := fmt.Sprintf("holidays.%s.work[%d]", yearKey, i)
			if err := validateHolidayDate(raw, yearKey); err != nil {
				addErr(field, "%s", err.Error())
				continue
			}
			if _, conflict := offSet[raw]; conflict {
				addErr(field, "日期 %q 同时出现在 off 与 work 中", raw)
			}
		}
	}
}

func validateTasks(tasks []Task, addErr func(field, format string, args ...any)) {
	taskIndexByID := make(map[string]int, len(tasks))

	for i := range tasks {
		t := &tasks[i]
		prefix := fmt.Sprintf("tasks[%d]", i)

		if t.ID == "" {
			addErr(prefix+".id", "不能为空")
		} else if !isValidTaskID(t.ID) {
			addErr(prefix+".id", "包含非法字符 %q，仅允许 [A-Za-z0-9_-] 且不得包含 # 或 @", t.ID)
		} else if prevIdx, exists := taskIndexByID[t.ID]; exists {
			addErr(prefix+".id", "与 tasks[%d].id (%q) 重复", prevIdx, t.ID)
		} else {
			taskIndexByID[t.ID] = i
		}

		if strings.TrimSpace(t.Title) == "" {
			addErr(prefix+".title", "不能为空")
		}

		if t.Priority == "" {
			t.Priority = PriorityNormal
		} else {
			switch t.Priority {
			case PriorityHigh, PriorityNormal, PriorityLow:
			default:
				addErr(prefix+".priority", "不支持的优先级 %q，仅允许 %q|%q|%q",
					t.Priority, PriorityHigh, PriorityNormal, PriorityLow)
			}
		}

		if t.RemindTime != "" && !IsValidHHMM(t.RemindTime) {
			addErr(prefix+".remind_time", "必须为合法 24 小时制 HH:MM（00:00~23:59），当前为 %q", t.RemindTime)
		}

		for j, p := range t.Paths {
			pPrefix := fmt.Sprintf("%s.paths[%d]", prefix, j)
			if strings.TrimSpace(p.Label) == "" {
				addErr(pPrefix+".label", "不能为空")
			}
			if strings.TrimSpace(p.Path) == "" {
				addErr(pPrefix+".path", "不能为空")
			}
		}

		stepIDs := make(map[string]int, len(t.Steps))
		for j, st := range t.Steps {
			sPrefix := fmt.Sprintf("%s.steps[%d]", prefix, j)
			if strings.TrimSpace(st.ID) == "" {
				addErr(sPrefix+".id", "不能为空")
			} else if prevIdx, exists := stepIDs[st.ID]; exists {
				addErr(sPrefix+".id", "与 steps[%d].id (%q) 重复", prevIdx, st.ID)
			} else {
				stepIDs[st.ID] = j
			}
			if strings.TrimSpace(st.Text) == "" {
				addErr(sPrefix+".text", "不能为空")
			}
		}

		validateSchedule(prefix+".schedule", &t.Schedule, addErr)
	}

	// 第二遍：校验 after_task 依赖目标存在性、自依赖、禁止依赖 manual_recurring 以及成环检测。
	for i := range tasks {
		t := &tasks[i]
		if t.Schedule.Type != ScheduleTypeAfterTask {
			continue
		}
		depField := fmt.Sprintf("tasks[%d].schedule.depends_on", i)
		depID := t.Schedule.DependsOn
		if depID == "" {
			continue // 第一遍已报错
		}
		if t.ID != "" && depID == t.ID {
			addErr(depField, "不能依赖自身 (%q)", depID)
			continue
		}
		depIdx, exists := taskIndexByID[depID]
		if !exists {
			addErr(depField, "指向的任务 id %q 不存在", depID)
			continue
		}
		if tasks[depIdx].Schedule.Type == ScheduleTypeManualRecurring {
			addErr(depField, "不能依赖 manual_recurring 类型任务 %q", depID)
		}
	}

	// DFS 三色标记判环（0=未访问，1=访问中，2=已完成）。
	const (
		stateUnvisited = 0
		stateVisiting  = 1
		stateDone      = 2
	)
	visitState := make(map[string]int, len(tasks))
	reportedCycles := make(map[string]struct{})

	for i := range tasks {
		t := &tasks[i]
		if t.ID == "" || t.Schedule.Type != ScheduleTypeAfterTask {
			continue
		}
		if visitState[t.ID] != stateUnvisited {
			continue
		}

		var path []string
		posInPath := make(map[string]int)
		curID := t.ID

		for curID != "" {
			if visitState[curID] == stateDone {
				break
			}
			if idx, inPath := posInPath[curID]; inPath {
				cycle := append(append([]string(nil), path[idx:]...), curID)
				cycleSig := canonicalCycleKey(path[idx:])
				if _, seen := reportedCycles[cycleSig]; !seen {
					reportedCycles[cycleSig] = struct{}{}
					addErr(fmt.Sprintf("tasks[%d].schedule.depends_on", taskIndexByID[curID]),
						"检测到循环依赖: %s", strings.Join(cycle, " -> "))
				}
				break
			}

			visitState[curID] = stateVisiting
			posInPath[curID] = len(path)
			path = append(path, curID)

			curIdx, ok := taskIndexByID[curID]
			if !ok {
				break
			}
			curTask := tasks[curIdx]
			if curTask.Schedule.Type != ScheduleTypeAfterTask {
				break
			}
			nextID := curTask.Schedule.DependsOn
			if nextID == "" || nextID == curID {
				break
			}
			if _, ok := taskIndexByID[nextID]; !ok {
				break
			}
			curID = nextID
		}

		for _, id := range path {
			visitState[id] = stateDone
		}
	}
}

func validateSchedule(prefix string, sc *Schedule, addErr func(field, format string, args ...any)) {
	switch sc.Type {
	case ScheduleTypeFixedDays:
		if len(sc.Days) == 0 {
			addErr(prefix+".days", "不能为空")
		} else {
			seen := make(map[int]int, len(sc.Days))
			for i, d := range sc.Days {
				if d < 1 || d > 31 {
					addErr(fmt.Sprintf("%s.days[%d]", prefix, i), "日号必须在 1~31 之间，当前为 %d", d)
					continue
				}
				if prevIdx, dup := seen[d]; dup {
					addErr(fmt.Sprintf("%s.days[%d]", prefix, i), "日号 %d 与 days[%d] 重复", d, prevIdx)
					continue
				}
				seen[d] = i
			}
		}

		if sc.OverflowStrategy == "" {
			sc.OverflowStrategy = OverflowLastDayOfMonth
		} else if sc.OverflowStrategy != OverflowLastDayOfMonth {
			addErr(prefix+".overflow_strategy", "不支持的溢出策略 %q，仅允许 %q",
				sc.OverflowStrategy, OverflowLastDayOfMonth)
		}

		if sc.HolidayAdjust == "" {
			sc.HolidayAdjust = HolidayAdjustKeep
		} else {
			switch sc.HolidayAdjust {
			case HolidayAdjustKeep, HolidayAdjustNextWorkday, HolidayAdjustPrevWorkday:
			default:
				addErr(prefix+".holiday_adjust", "不支持的节假日调整策略 %q，仅允许 %q|%q|%q",
					sc.HolidayAdjust, HolidayAdjustNextWorkday, HolidayAdjustPrevWorkday, HolidayAdjustKeep)
			}
		}

	case ScheduleTypeNthWorkday:
		if sc.Nth == 0 || sc.Nth < -31 || sc.Nth > 31 {
			addErr(prefix+".nth", "必须为 -31~31 之间的非零整数，当前为 %d", sc.Nth)
		}

	case ScheduleTypeWindow:
		if sc.StartDay < 1 || sc.StartDay > 31 {
			addErr(prefix+".start_day", "必须在 1~31 之间，当前为 %d", sc.StartDay)
		}
		if !sc.EndDay.Set {
			addErr(prefix+".end_day", "必填，需为 1~31 整数或 %q", EndDayMonthEndLiteral)
		} else if !sc.EndDay.MonthEnd {
			if sc.EndDay.Day < 1 || sc.EndDay.Day > 31 {
				addErr(prefix+".end_day", "必须在 1~31 之间，当前为 %d", sc.EndDay.Day)
			} else if sc.StartDay >= 1 && sc.StartDay <= 31 && sc.EndDay.Day < sc.StartDay {
				addErr(prefix+".end_day", "不能早于 start_day (%d)，当前为 %d", sc.StartDay, sc.EndDay.Day)
			}
		}

	case ScheduleTypeAfterTask:
		if strings.TrimSpace(sc.DependsOn) == "" {
			addErr(prefix+".depends_on", "不能为空")
		}
		if sc.OffsetWorkdays < 0 {
			addErr(prefix+".offset_workdays", "不能小于 0，当前为 %d", sc.OffsetWorkdays)
		} else if sc.OffsetWorkdays > 366 {
			addErr(prefix+".offset_workdays", "不能大于 366，当前为 %d", sc.OffsetWorkdays)
		}
		if sc.EndDay.Set && !sc.EndDay.MonthEnd {
			if sc.EndDay.Day < 1 || sc.EndDay.Day > 31 {
				addErr(prefix+".end_day", "必须在 1~31 之间，当前为 %d", sc.EndDay.Day)
			}
		}

	case ScheduleTypeManualRecurring:
		// 合法，无必填附加项。

	default:
		addErr(prefix+".type", "不支持的调度类型 %q", sc.Type)
	}
}

// IsValidHHMM 校验严格 24 小时制 HH:MM（00:00~23:59）。
func IsValidHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	hh, err1 := strconv.Atoi(s[0:2])
	mm, err2 := strconv.Atoi(s[3:5])
	if err1 != nil || err2 != nil {
		return false
	}
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' || s[3] < '0' || s[3] > '9' || s[4] < '0' || s[4] > '9' {
		return false
	}
	return hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59
}

func isFourDigitYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validateHolidayDate(raw, yearKey string) error {
	if len(raw) != 10 {
		return fmt.Errorf("日期 %q 必须为 YYYY-MM-DD 格式", raw)
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil || t.Format("2006-01-02") != raw {
		return fmt.Errorf("日期 %q 不是合法日历日期", raw)
	}
	if raw[:4] != yearKey {
		return fmt.Errorf("日期 %q 不属于年份 %s", raw, yearKey)
	}
	return nil
}

func isValidTaskID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func canonicalCycleKey(nodes []string) string {
	if len(nodes) == 0 {
		return ""
	}
	minIdx := 0
	for i := 1; i < len(nodes); i++ {
		if nodes[i] < nodes[minIdx] {
			minIdx = i
		}
	}
	rotated := make([]string, 0, len(nodes))
	rotated = append(rotated, nodes[minIdx:]...)
	rotated = append(rotated, nodes[:minIdx]...)
	return strings.Join(rotated, "->")
}
