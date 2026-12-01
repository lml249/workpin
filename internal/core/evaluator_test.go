package core

import (
	"strings"
	"testing"
	"time"

	"workpin/internal/config"
)

func testLoc() *time.Location {
	return time.FixedZone("CST", 8*3600)
}

func TestEvaluatorFixedDaysCollisionAndAllOffWarning(t *testing.T) {
	// 2026-01-01 与 2026-01-02 均放假，顺延至 2026-01-04 撞同一天，但状态键独立跟踪。
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:    "notice",
				Title: "双日通知",
				Schedule: config.Schedule{
					Type:          config.ScheduleTypeFixedDays,
					Days:          []int{1, 2},
					HolidayAdjust: config.HolidayAdjustNextWorkday,
				},
				Paths: []config.PathItem{
					{Label: "归档", Path: `D:\Archive\{YYYY}\{MM}\{YYYYMM}`},
				},
			},
		},
	}

	state := NewEmptyState()
	now := time.Date(2026, 1, 4, 10, 0, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-01", "notice#d01", now); err != nil {
		t.Fatalf("ToggleTaskDone failed: %v", err)
	}

	eval := NewRuleEvaluator(cfg)
	view := eval.Evaluate(now, state)

	if len(view.Completed) != 1 || view.Completed[0].InstanceKey != "notice#d01" {
		t.Fatalf("Completed = %+v, want [notice#d01]", view.Completed)
	}
	if len(view.TodayFocus) != 1 || view.TodayFocus[0].InstanceKey != "notice#d02" {
		t.Fatalf("TodayFocus = %+v, want [notice#d02]", view.TodayFocus)
	}
	if view.TodayFocus[0].ScheduledDate == nil || !view.TodayFocus[0].ScheduledDate.Equal(NewDate(2026, 1, 4)) {
		t.Fatalf("notice#d02 scheduled = %v, want 2026-01-04", view.TodayFocus[0].ScheduledDate)
	}
	if len(view.TodayFocus[0].Paths) != 1 || view.TodayFocus[0].Paths[0].Path != `D:\Archive\2026\01\202601` {
		t.Fatalf("expanded path = %+v", view.TodayFocus[0].Paths)
	}

	// 整月无工作日告警。
	allOff := make([]string, 0, 28)
	for d := 1; d <= 28; d++ {
		allOff = append(allOff, NewDate(2026, time.February, d).String())
	}
	cfgAllOff := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      map[string]config.YearHolidays{"2026": {Off: allOff}},
		Tasks: []config.Task{
			{
				ID:    "feb_task",
				Title: "全休月任务",
				Schedule: config.Schedule{
					Type:          config.ScheduleTypeFixedDays,
					Days:          []int{30},
					HolidayAdjust: config.HolidayAdjustNextWorkday,
				},
			},
		},
	}
	viewOff := NewRuleEvaluator(cfgAllOff).Evaluate(time.Date(2026, 2, 28, 10, 0, 0, 0, testLoc()), NewEmptyState())
	foundWarn := false
	for _, w := range viewOff.Warnings {
		if strings.Contains(w, "整月无工作日") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected all-off month warning, got %v", viewOff.Warnings)
	}
}

func TestEvaluatorNthWorkdayPositiveNegativeAndOverflow(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{ID: "first_wd", Title: "第1工作日", Schedule: config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: 1}},
			{ID: "last_wd", Title: "倒数第1工作日", Schedule: config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: -1}},
			{ID: "overflow_wd", Title: "第30工作日", Schedule: config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: 30}},
		},
	}

	now := time.Date(2026, 1, 4, 10, 0, 0, 0, testLoc())
	view := NewRuleEvaluator(cfg).Evaluate(now, NewEmptyState())

	if len(view.TodayFocus) != 1 || view.TodayFocus[0].TaskID != "first_wd" {
		t.Fatalf("TodayFocus = %+v, want [first_wd]", view.TodayFocus)
	}
	if len(view.Upcoming) != 2 {
		t.Fatalf("Upcoming count = %d, want 2", len(view.Upcoming))
	}
	var overflowItem *TaskItemView
	for i := range view.Upcoming {
		if view.Upcoming[i].TaskID == "overflow_wd" {
			overflowItem = &view.Upcoming[i]
		}
	}
	if overflowItem == nil || !overflowItem.NoTriggerThisMonth || overflowItem.NoTriggerReason == "" {
		t.Fatalf("overflow_wd should be marked NoTriggerThisMonth with reason, got %+v", overflowItem)
	}
}

func TestEvaluatorWindowBoundariesPreCompleteAndOverdue(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:    "win_feb",
				Title: "二月收口窗口",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    25,
					EndDay:      config.EndDayNumber(30), // 2026-02 夹取至 2026-02-28
					DailyRemind: config.BoolPtr(true),
				},
				Steps: []config.Step{{ID: "s1", Text: "核对"}},
			},
			{
				ID:    "win_mid",
				Title: "中旬窗口",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    10,
					EndDay:      config.EndDayNumber(15),
					DailyRemind: config.BoolPtr(false),
				},
			},
		},
	}

	state := NewEmptyState()
	eval := NewRuleEvaluator(cfg)

	// 1. 窗口开始前（2026-02-20）在 Upcoming，允许提前勾子步骤。
	beforeNow := time.Date(2026, 2, 20, 10, 0, 0, 0, testLoc())
	if _, err := ToggleStep(cfg, state, "2026-02", "win_feb", "s1", beforeNow); err != nil {
		t.Fatalf("pre-complete step failed: %v", err)
	}
	vBefore := eval.Evaluate(beforeNow, state)
	var febItem *TaskItemView
	for i := range vBefore.Upcoming {
		if vBefore.Upcoming[i].TaskID == "win_feb" {
			febItem = &vBefore.Upcoming[i]
		}
	}
	if febItem == nil || !febItem.CanPreComplete || !febItem.Steps[0].Done {
		t.Fatalf("win_feb before window = %+v", febItem)
	}
	if !febItem.WindowEnd.Equal(NewDate(2026, 2, 28)) {
		t.Fatalf("win_feb end clamped = %v, want 2026-02-28", febItem.WindowEnd)
	}

	// 2. 结束日全天（2026-02-15 23:59）仍在 InProgress，不逾期。
	endDayNight := time.Date(2026, 2, 15, 23, 59, 0, 0, testLoc())
	vEnd := eval.Evaluate(endDayNight, state)
	var midInProg *TaskItemView
	for i := range vEnd.InProgress {
		if vEnd.InProgress[i].TaskID == "win_mid" {
			midInProg = &vEnd.InProgress[i]
		}
	}
	if midInProg == nil || midInProg.IsOverdue || !midInProg.IsInWindow {
		t.Fatalf("win_mid on end day 23:59 should be in progress not overdue, got %+v", midInProg)
	}

	// 3. 次日零点（2026-02-16 00:00）标逾期进入 TodayFocus。
	nextMidnight := time.Date(2026, 2, 16, 0, 0, 0, 0, testLoc())
	vOver := eval.Evaluate(nextMidnight, state)
	var midOver *TaskItemView
	for i := range vOver.TodayFocus {
		if vOver.TodayFocus[i].TaskID == "win_mid" {
			midOver = &vOver.TodayFocus[i]
		}
	}
	if midOver == nil || !midOver.IsOverdue {
		t.Fatalf("win_mid at next day 00:00 should be overdue in TodayFocus, got %+v", vOver.TodayFocus)
	}
}

func TestEvaluatorAfterTaskMultiDayCrossMonthUndoAndDisabled(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:    "multi_pre",
				Title: "多日前置",
				Schedule: config.Schedule{
					Type: config.ScheduleTypeFixedDays,
					Days: []int{10, 20},
				},
			},
			{
				ID:         "after_zero",
				Title:      "即时后继",
				RemindTime: "15:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "multi_pre",
					OffsetWorkdays: 0,
				},
			},
			{
				ID:         "after_cross",
				Title:      "跨月后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "multi_pre",
					OffsetWorkdays: 2,
				},
				Paths: []config.PathItem{
					{Label: "原月目录", Path: `D:\Data\{YYYYMM}`},
				},
			},
			{
				ID:       "disabled_pre",
				Title:    "已停用前置",
				Enabled:  config.BoolPtr(false),
				Schedule: config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: 1},
			},
			{
				ID:    "after_disabled",
				Title: "依赖停用前置",
				Schedule: config.Schedule{
					Type:      config.ScheduleTypeAfterTask,
					DependsOn: "disabled_pre",
				},
			},
		},
	}

	state := NewEmptyState()
	eval := NewRuleEvaluator(cfg)

	// 仅完成 multi_pre#d10，后继仍须在 WaitingDeps。
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, testLoc())
	_, _ = ToggleTaskDone(cfg, state, "2026-09", "multi_pre#d10", t1)
	v1 := eval.Evaluate(t1, state)
	if len(v1.WaitingDeps) != 3 {
		t.Fatalf("expected 3 waiting deps (after_zero, after_cross, after_disabled), got %d", len(v1.WaitingDeps))
	}

	// 验证停用前置有明确原因。
	for _, w := range v1.WaitingDeps {
		if w.TaskID == "after_disabled" && !strings.Contains(w.WaitingReason, "已停用") {
			t.Fatalf("after_disabled waiting reason = %q", w.WaitingReason)
		}
	}

	// 在 2026-09-30 16:20 完成最后一个前置实例 multi_pre#d20。
	t2 := time.Date(2026, 9, 30, 16, 20, 0, 0, testLoc())
	_, _ = ToggleTaskDone(cfg, state, "2026-09", "multi_pre#d20", t2)
	v2 := eval.Evaluate(t2, state)

	// after_zero 立即激活，提醒时刻应取 max(16:20, 15:00) = 16:20。
	var az *TaskItemView
	for i := range v2.TodayFocus {
		if v2.TodayFocus[i].TaskID == "after_zero" {
			az = &v2.TodayFocus[i]
		}
	}
	if az == nil || az.RemindAt == nil || !az.RemindAt.Equal(t2) {
		t.Fatalf("after_zero should activate with RemindAt=%v, got %+v", t2, az)
	}

	// 跨月进入 2026-10-09（2026-09-30 后第 2 个工作日）：after_cross 应从 2026-09 投影到 2026-10 TodayFocus。
	octNow := time.Date(2026, 10, 9, 10, 30, 0, 0, testLoc())
	vOct := eval.Evaluate(octNow, state)
	var cross *TaskItemView
	for i := range vOct.TodayFocus {
		if vOct.TodayFocus[i].TaskID == "after_cross" {
			cross = &vOct.TodayFocus[i]
		}
	}
	if cross == nil || !cross.IsCrossMonth || cross.SourceMonth != "2026-09" {
		t.Fatalf("expected cross-month after_cross from 2026-09, got %+v", vOct.TodayFocus)
	}
	if len(cross.Paths) != 1 || cross.Paths[0].Path != `D:\Data\202609` {
		t.Fatalf("cross-month instance path should expand by source month 202609, got %+v", cross.Paths)
	}

	// 完成 after_zero，然后撤销前置 multi_pre#d20：
	// - 已完成的 after_zero 应保留在 Completed；
	// - 未完成的 after_cross 应回到 WaitingDeps。
	_, _ = ToggleTaskDone(cfg, state, "2026-09", "after_zero", t2.Add(5*time.Minute))
	_, _ = ToggleTaskDone(cfg, state, "2026-09", "multi_pre#d20", t2.Add(10*time.Minute))

	vUndo := eval.Evaluate(t2.Add(15*time.Minute), state)
	foundCompletedAZ := false
	for _, c := range vUndo.Completed {
		if c.TaskID == "after_zero" {
			foundCompletedAZ = true
		}
	}
	if !foundCompletedAZ {
		t.Fatalf("completed after_zero should stay in Completed after undoing predecessor")
	}

	foundWaitingCross := false
	for _, w := range vUndo.WaitingDeps {
		if w.TaskID == "after_cross" {
			foundWaitingCross = true
		}
	}
	if !foundWaitingCross {
		t.Fatalf("unfinished after_cross should return to WaitingDeps after undoing predecessor")
	}
}

func TestEvaluatorMissingHolidayYearWarning(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks:         nil,
	}
	now2028 := time.Date(2028, 3, 1, 9, 0, 0, 0, testLoc())
	view := NewRuleEvaluator(cfg).Evaluate(now2028, NewEmptyState())
	if len(view.MissingHolidayYears) != 1 || view.MissingHolidayYears[0] != 2028 {
		t.Fatalf("MissingHolidayYears = %v, want [2028]", view.MissingHolidayYears)
	}
	if len(view.Warnings) == 0 || !strings.Contains(view.Warnings[0], "2028") {
		t.Fatalf("expected 2028 warning, got %v", view.Warnings)
	}
}

func TestEvaluatorAfterTaskCrossMultiMonthOffset(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "sep_pre",
				Title:      "九月底前置",
				RemindTime: "10:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{30}},
			},
			{
				ID:         "nov_after",
				Title:      "跨多月后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "sep_pre",
					OffsetWorkdays: 19, // 2026-09-30 + 19 个工作日 = 2026-11-02（跳过 2026-10 全部 18 个工作日）
				},
			},
		},
	}

	state := NewEmptyState()
	sep30 := time.Date(2026, 9, 30, 15, 0, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-09", "sep_pre#d30", sep30); err != nil {
		t.Fatalf("ToggleTaskDone sep_pre#d30 failed: %v", err)
	}

	eval := NewRuleEvaluator(cfg)
	planner := NewReminderPlanner()

	// 1. 2026-10 月中与月末均不得提前触发视图或提醒。
	for _, octDate := range []time.Time{
		time.Date(2026, 10, 15, 11, 0, 0, 0, testLoc()),
		time.Date(2026, 10, 31, 18, 0, 0, 0, testLoc()),
	} {
		vOct := eval.Evaluate(octDate, state)
		for _, it := range append(append([]TaskItemView{}, vOct.TodayFocus...), vOct.InProgress...) {
			if it.TaskID == "nov_after" && it.SourceMonth == "2026-09" {
				t.Fatalf("2026-10 (%v) 不应提前投影 9 月跨多月后继: %+v", octDate, it)
			}
		}
		for _, prev := range vOct.PrevMonthUnfinished {
			if prev.TaskID == "nov_after" {
				t.Fatalf("2026-10 (%v) 不应将未来触发的 nov_after 收入 PrevMonthUnfinished: %+v", octDate, prev)
			}
		}
		for _, rem := range planner.EvaluateTick(cfg, state, octDate) {
			if rem.TaskID == "nov_after" && rem.SourceMonth == "2026-09" {
				t.Fatalf("2026-10 (%v) EvaluateTick 不应提前提醒 nov_after: %+v", octDate, rem)
			}
		}
		for _, rem := range planner.EvaluateMissed(cfg, state, octDate, "oct-wake") {
			if rem.TaskID == "nov_after" && rem.SourceMonth == "2026-09" {
				t.Fatalf("2026-10 (%v) EvaluateMissed 不应提前补提醒 nov_after: %+v", octDate, rem)
			}
		}
	}

	// 2. 2026-11-02 准确进入视图、定时提醒与唤醒补提醒。
	nov02 := time.Date(2026, 11, 2, 10, 0, 0, 0, testLoc())
	vNov := eval.Evaluate(nov02, state)
	var cross *TaskItemView
	for i := range vNov.TodayFocus {
		if vNov.TodayFocus[i].TaskID == "nov_after" && vNov.TodayFocus[i].SourceMonth == "2026-09" {
			cross = &vNov.TodayFocus[i]
			break
		}
	}
	if cross == nil || !cross.IsCrossMonth || !cross.IsDueToday || cross.ScheduledDate == nil || !cross.ScheduledDate.Equal(NewDate(2026, 11, 2)) {
		t.Fatalf("2026-11-02 期望从 2026-09 投影 nov_after 到 TodayFocus，实际 %+v", vNov.TodayFocus)
	}

	tickItems := planner.EvaluateTick(cfg, state, nov02)
	foundTick := false
	for _, it := range tickItems {
		if it.TaskID == "nov_after" && it.SourceMonth == "2026-09" {
			foundTick = true
		}
	}
	if !foundTick {
		t.Fatalf("2026-11-02 10:00 EvaluateTick 应命中跨多月 nov_after，实际 %+v", tickItems)
	}

	missedItems := planner.EvaluateMissed(cfg, state, nov02.Add(30*time.Minute), "nov-wake")
	foundMissed := false
	for _, it := range missedItems {
		if it.TaskID == "nov_after" && it.SourceMonth == "2026-09" {
			foundMissed = true
		}
	}
	if !foundMissed {
		t.Fatalf("2026-11-02 10:30 EvaluateMissed 应命中跨多月 nov_after，实际 %+v", missedItems)
	}
}

func TestEvaluatorPrevMonthWindowOverdueNextMonthFirstDay(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:    "win_feb",
				Title: "二月底收口窗口",
				Schedule: config.Schedule{
					Type:     config.ScheduleTypeWindow,
					StartDay: 20,
					EndDay:   config.EndDayMonthEnd(), // 2026-02-28
				},
			},
		},
	}

	state := NewEmptyState()
	EnsureMonth(state, "2026-02")

	mar01 := time.Date(2026, 3, 1, 9, 0, 0, 0, testLoc())
	view := NewRuleEvaluator(cfg).Evaluate(mar01, state)
	if len(view.PrevMonthUnfinished) != 1 {
		t.Fatalf("expected 1 PrevMonthUnfinished, got %+v", view.PrevMonthUnfinished)
	}
	item := view.PrevMonthUnfinished[0]
	if item.TaskID != "win_feb" || !item.IsOverdue {
		t.Fatalf("win_feb on Mar 1 should be marked IsOverdue=true, got %+v", item)
	}
	if item.DueDate == nil || !item.DueDate.Equal(NewDate(2026, 2, 28)) {
		t.Fatalf("win_feb DueDate = %v, want 2026-02-28", item.DueDate)
	}
}

func TestEvaluatorSameMonthVsCrossMonthAfterTaskLifecycle(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "sep_pre",
				Title:      "九月前置",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{30}},
			},
			{
				ID:         "after_zero",
				Title:      "原月当天到期后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "sep_pre",
					OffsetWorkdays: 0, // 2026-09-30 当天到期（原月到期）
				},
			},
			{
				ID:         "after_cross",
				Title:      "跨多月十一月到期后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "sep_pre",
					OffsetWorkdays: 19, // 2026-09-30 + 19 工作日 = 2026-11-02
				},
			},
		},
	}

	state := NewEmptyState()
	sep30 := time.Date(2026, 9, 30, 14, 0, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-09", "sep_pre#d30", sep30); err != nil {
		t.Fatalf("ToggleTaskDone failed: %v", err)
	}

	eval := NewRuleEvaluator(cfg)
	planner := NewReminderPlanner()

	// 1. 进入 2026-10：
	//    - after_zero（原月到期）应进入 PrevMonthUnfinished（IsOverdue: true），不进入 TodayFocus/InProgress，也不被 10 月提醒误报；
	//    - after_cross（2026-11-02 到期）在 10 月静默，既不投影进当前视图，也不误入 PrevMonthUnfinished，也不触发提醒。
	oct15 := time.Date(2026, 10, 15, 11, 0, 0, 0, testLoc())
	vOct := eval.Evaluate(oct15, state)

	foundZeroInPrev := false
	for _, p := range vOct.PrevMonthUnfinished {
		if p.TaskID == "after_zero" && p.FromMonth == "2026-09" {
			foundZeroInPrev = true
			if !p.IsOverdue || p.DueDate == nil || !p.DueDate.Equal(NewDate(2026, 9, 30)) {
				t.Fatalf("10月 PrevMonthUnfinished 中 after_zero 逾期信息异常: %+v", p)
			}
		}
		if p.TaskID == "after_cross" {
			t.Fatalf("10月 PrevMonthUnfinished 不应包含尚未到期的 after_cross: %+v", p)
		}
	}
	if !foundZeroInPrev {
		t.Fatalf("10月 PrevMonthUnfinished 应包含原月到期的 after_zero，实际 %+v", vOct.PrevMonthUnfinished)
	}
	for _, it := range append(append([]TaskItemView{}, vOct.TodayFocus...), vOct.InProgress...) {
		if it.SourceMonth == "2026-09" && (it.TaskID == "after_zero" || it.TaskID == "after_cross") {
			t.Fatalf("10月视图不应投影 2026-09 的 %s: %+v", it.TaskID, it)
		}
	}
	for _, rem := range planner.EvaluateTick(cfg, state, oct15) {
		if rem.SourceMonth == "2026-09" {
			t.Fatalf("10月 EvaluateTick 不应误报 2026-09 后继: %+v", rem)
		}
	}
	for _, rem := range planner.EvaluateMissed(cfg, state, oct15, "oct-wake") {
		if rem.SourceMonth == "2026-09" {
			t.Fatalf("10月 EvaluateMissed 不应误报 2026-09 后继: %+v", rem)
		}
	}

	// 2. 进入 2026-11-02：
	//    - after_zero（9 月原月到期）不再投影，不再进入 11 月 PrevMonthUnfinished，也不被 11 月提醒误报；
	//    - after_cross 正常投影到 11 月 TodayFocus（IsCrossMonth: true, SourceMonth: "2026-09"），并命中 EvaluateTick 与 EvaluateMissed。
	nov02 := time.Date(2026, 11, 2, 10, 0, 0, 0, testLoc())
	vNov := eval.Evaluate(nov02, state)
	foundCrossInNov := false
	for _, it := range vNov.TodayFocus {
		if it.TaskID == "after_zero" && it.SourceMonth == "2026-09" {
			t.Fatalf("11月 TodayFocus 不应出现 9 月原月到期的 after_zero: %+v", it)
		}
		if it.TaskID == "after_cross" && it.SourceMonth == "2026-09" {
			foundCrossInNov = true
			if !it.IsCrossMonth || !it.IsDueToday {
				t.Fatalf("11月2日 after_cross 状态异常: %+v", it)
			}
		}
	}
	if !foundCrossInNov {
		t.Fatalf("11月2日 TodayFocus 应包含跨月投影 after_cross，实际 %+v", vNov.TodayFocus)
	}
	for _, rem := range planner.EvaluateTick(cfg, state, nov02) {
		if rem.TaskID == "after_zero" && rem.SourceMonth == "2026-09" {
			t.Fatalf("11月 EvaluateTick 不应反复提醒 9 月原月到期的 after_zero: %+v", rem)
		}
	}
	novTick := planner.EvaluateTick(cfg, state, nov02)
	novMissed := planner.EvaluateMissed(cfg, state, nov02.Add(15*time.Minute), "nov-wake")
	hasCrossTick, hasCrossMissed := false, false
	for _, rem := range novTick {
		if rem.TaskID == "after_cross" && rem.SourceMonth == "2026-09" {
			hasCrossTick = true
		}
	}
	for _, rem := range novMissed {
		if rem.TaskID == "after_zero" && rem.SourceMonth == "2026-09" {
			t.Fatalf("11月 EvaluateMissed 不应反复补报 after_zero: %+v", rem)
		}
		if rem.TaskID == "after_cross" && rem.SourceMonth == "2026-09" {
			hasCrossMissed = true
		}
	}
	if !hasCrossTick || !hasCrossMissed {
		t.Fatalf("11月2日 after_cross 应命中 Tick(%v) 与 Missed(%v)", hasCrossTick, hasCrossMissed)
	}

	// 3. 进入 2026-12（after_cross 仍未完成）：
	//    - after_cross 的 dueMonth=="2026-11" == prevMonth，进入 12 月 PrevMonthUnfinished（IsOverdue: true），
	//      不再作为 12 月正常提醒反复补报。
	dec05 := time.Date(2026, 12, 5, 11, 0, 0, 0, testLoc())
	vDec := eval.Evaluate(dec05, state)
	foundCrossInDecPrev := false
	for _, p := range vDec.PrevMonthUnfinished {
		if p.TaskID == "after_cross" && p.FromMonth == "2026-09" {
			foundCrossInDecPrev = true
			if !p.IsOverdue || p.DueDate == nil || !p.DueDate.Equal(NewDate(2026, 11, 2)) {
				t.Fatalf("12月 PrevMonthUnfinished 中 after_cross 逾期信息异常: %+v", p)
			}
		}
	}
	if !foundCrossInDecPrev {
		t.Fatalf("12月 PrevMonthUnfinished 应包含 11 月到期的 after_cross，实际 %+v", vDec.PrevMonthUnfinished)
	}
	for _, rem := range planner.EvaluateTick(cfg, state, dec05) {
		if rem.SourceMonth == "2026-09" {
			t.Fatalf("12月 EvaluateTick 不应反复补报 2026-09 后继: %+v", rem)
		}
	}
	for _, rem := range planner.EvaluateMissed(cfg, state, dec05, "dec-wake") {
		if rem.SourceMonth == "2026-09" {
			t.Fatalf("12月 EvaluateMissed 不应反复补报 2026-09 后继: %+v", rem)
		}
	}
}

func TestEvaluatorAfterTaskWindowLifecycleAndClamping(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "pre_report",
				Title:      "前置报表汇总",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{10}},
			},
			{
				ID:         "after_month_end",
				Title:      "月底窗口归档",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeAfterTask,
					DependsOn:   "pre_report",
					EndDay:      config.EndDayMonthEnd(),
					DailyRemind: config.BoolPtr(true),
				},
			},
			{
				ID:         "after_day20_quiet",
				Title:      "中旬窗口核对",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeAfterTask,
					DependsOn:   "pre_report",
					EndDay:      config.EndDayNumber(20),
					DailyRemind: config.BoolPtr(false),
				},
			},
			{
				ID:         "after_clamp_same_month",
				Title:      "夹取单日窗口",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "pre_report",
					OffsetWorkdays: 2, // 11-10 + 2 工作日 = 11-12 > end_day(10) -> 夹取为 [11-12, 11-12]
					EndDay:         config.EndDayNumber(10),
				},
			},
			{
				ID:         "after_legacy",
				Title:      "传统单日后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:      config.ScheduleTypeAfterTask,
					DependsOn: "pre_report",
				},
			},
		},
	}

	state := NewEmptyState()
	eval := NewRuleEvaluator(cfg)

	// 1. 前置未完成 -> 四个后继均在 WaitingDeps。
	tPre := time.Date(2026, 11, 10, 9, 30, 0, 0, testLoc())
	vWait := eval.Evaluate(tPre, state)
	if len(vWait.WaitingDeps) != 4 {
		t.Fatalf("expected 4 waiting deps before predecessor done, got %d", len(vWait.WaitingDeps))
	}

	// 2. 前置在 2026-11-10 15:20 完成。
	tDone := time.Date(2026, 11, 10, 15, 20, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-11", "pre_report#d10", tDone); err != nil {
		t.Fatalf("ToggleTaskDone failed: %v", err)
	}

	findItem := func(list []TaskItemView, taskID string) *TaskItemView {
		for i := range list {
			if list[i].TaskID == taskID {
				return &list[i]
			}
		}
		return nil
	}

	vDay0 := eval.Evaluate(tDone, state)
	// after_month_end: 进入 InProgress, IsInWindow=true, IsOverdue=false, IsDueToday=true, [11-10, 11-30], RemindAt=15:20
	me0 := findItem(vDay0.InProgress, "after_month_end")
	if me0 == nil || !me0.IsInWindow || me0.IsOverdue || !me0.IsDueToday {
		t.Fatalf("after_month_end on activation day = %+v", me0)
	}
	if me0.WindowStart == nil || !me0.WindowStart.Equal(NewDate(2026, 11, 10)) ||
		me0.WindowEnd == nil || !me0.WindowEnd.Equal(NewDate(2026, 11, 30)) {
		t.Fatalf("after_month_end window = [%v, %v], want [2026-11-10, 2026-11-30]", me0.WindowStart, me0.WindowEnd)
	}
	if me0.RemindAt == nil || !me0.RemindAt.Equal(tDone) {
		t.Fatalf("after_month_end RemindAt = %v, want %v", me0.RemindAt, tDone)
	}

	// after_day20_quiet: daily_remind=false -> IsInWindow=true, IsDueToday=false
	q0 := findItem(vDay0.InProgress, "after_day20_quiet")
	if q0 == nil || !q0.IsInWindow || q0.IsOverdue || q0.IsDueToday {
		t.Fatalf("after_day20_quiet on activation day = %+v", q0)
	}

	// after_clamp_same_month: 起始日 11-12 未到 -> InProgress, IsInWindow=false, WindowStart==WindowEnd==11-12
	c0 := findItem(vDay0.InProgress, "after_clamp_same_month")
	if c0 == nil || c0.IsInWindow || c0.IsOverdue ||
		c0.WindowStart == nil || !c0.WindowStart.Equal(NewDate(2026, 11, 12)) ||
		c0.WindowEnd == nil || !c0.WindowEnd.Equal(NewDate(2026, 11, 12)) {
		t.Fatalf("after_clamp_same_month on day0 = %+v", c0)
	}

	// after_legacy: 保持原行为，进入 TodayFocus 且 IsDueToday=true
	leg0 := findItem(vDay0.TodayFocus, "after_legacy")
	if leg0 == nil || !leg0.IsDueToday || leg0.IsOverdue || leg0.WindowEnd != nil {
		t.Fatalf("after_legacy on activation day = %+v", leg0)
	}

	// 3. 激活次日（2026-11-11）与结束日当天（2026-11-20 23:59）：
	//    - after_month_end 仍在 InProgress 不标逾期，RemindAt 为当日 10:00；
	//    - after_legacy 次日标 IsOverdue=true 进入 TodayFocus。
	tNext := time.Date(2026, 11, 11, 10, 0, 0, 0, testLoc())
	vNext := eval.Evaluate(tNext, state)
	meNext := findItem(vNext.InProgress, "after_month_end")
	if meNext == nil || !meNext.IsInWindow || meNext.IsOverdue {
		t.Fatalf("after_month_end next day = %+v", meNext)
	}
	wantNextRemind := time.Date(2026, 11, 11, 10, 0, 0, 0, testLoc())
	if meNext.RemindAt == nil || !meNext.RemindAt.Equal(wantNextRemind) {
		t.Fatalf("after_month_end next day RemindAt = %v, want %v", meNext.RemindAt, wantNextRemind)
	}
	legNext := findItem(vNext.TodayFocus, "after_legacy")
	if legNext == nil || !legNext.IsOverdue {
		t.Fatalf("after_legacy next day should be overdue in TodayFocus, got %+v", legNext)
	}

	// 结束日 2026-11-20 23:59：after_day20_quiet 仍在 InProgress 不标逾期。
	tEnd20 := time.Date(2026, 11, 20, 23, 59, 0, 0, testLoc())
	vEnd20 := eval.Evaluate(tEnd20, state)
	qEnd := findItem(vEnd20.InProgress, "after_day20_quiet")
	if qEnd == nil || !qEnd.IsInWindow || qEnd.IsOverdue {
		t.Fatalf("after_day20_quiet on end day 23:59 should be in window not overdue, got %+v", qEnd)
	}

	// 结束日次日 2026-11-21 00:00：after_day20_quiet 标 IsOverdue=true 进入 TodayFocus。
	tOver21 := time.Date(2026, 11, 21, 0, 0, 0, 0, testLoc())
	vOver21 := eval.Evaluate(tOver21, state)
	qOver := findItem(vOver21.TodayFocus, "after_day20_quiet")
	if qOver == nil || !qOver.IsOverdue || qOver.IsInWindow {
		t.Fatalf("after_day20_quiet on next day 00:00 should be overdue in TodayFocus, got %+v", qOver)
	}

	// 4. 跨月进入 2026-12-01：after_month_end 进入 PrevMonthUnfinished，IsOverdue=true 且 DueDate=2026-11-30。
	tDec01 := time.Date(2026, 12, 1, 9, 0, 0, 0, testLoc())
	vDec := eval.Evaluate(tDec01, state)
	var foundPrev *PrevUnfinishedItem
	for i := range vDec.PrevMonthUnfinished {
		if vDec.PrevMonthUnfinished[i].TaskID == "after_month_end" {
			foundPrev = &vDec.PrevMonthUnfinished[i]
			break
		}
	}
	if foundPrev == nil || !foundPrev.IsOverdue || foundPrev.DueDate == nil || !foundPrev.DueDate.Equal(NewDate(2026, 11, 30)) {
		t.Fatalf("after_month_end in PrevMonthUnfinished = %+v, want IsOverdue=true DueDate=2026-11-30", foundPrev)
	}
}

func TestEvaluatorAfterTaskWindowCrossMonthClampingProjection(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "sep_pre",
				Title:      "九月底前置",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{30}},
			},
			{
				ID:         "after_cross_win",
				Title:      "跨月窗口后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "sep_pre",
					OffsetWorkdays: 2, // 2026-09-30 + 2 工作日 = 2026-10-09，原月 end_day=month_end(09-30) < 10-09，夹取为单日窗口 [10-09, 10-09]
					EndDay:         config.EndDayMonthEnd(),
					DailyRemind:    config.BoolPtr(true),
				},
			},
		},
	}

	state := NewEmptyState()
	sep30 := time.Date(2026, 9, 30, 15, 0, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-09", "sep_pre#d30", sep30); err != nil {
		t.Fatalf("ToggleTaskDone failed: %v", err)
	}
	eval := NewRuleEvaluator(cfg)

	// 1. 2026-10-08（起始日前）：跨月投影进 InProgress，IsInWindow=false, IsOverdue=false
	vOct08 := eval.Evaluate(time.Date(2026, 10, 8, 10, 0, 0, 0, testLoc()), state)
	var item08 *TaskItemView
	for i := range vOct08.InProgress {
		if vOct08.InProgress[i].TaskID == "after_cross_win" && vOct08.InProgress[i].SourceMonth == "2026-09" {
			item08 = &vOct08.InProgress[i]
		}
	}
	if item08 == nil || !item08.IsCrossMonth || item08.IsInWindow || item08.IsOverdue || item08.IsDueToday {
		t.Fatalf("2026-10-08 cross window item = %+v", item08)
	}

	// 2. 2026-10-09（单日窗口当天）：进 InProgress，IsInWindow=true, IsOverdue=false, IsDueToday=true
	vOct09 := eval.Evaluate(time.Date(2026, 10, 9, 10, 0, 0, 0, testLoc()), state)
	var item09 *TaskItemView
	for i := range vOct09.InProgress {
		if vOct09.InProgress[i].TaskID == "after_cross_win" && vOct09.InProgress[i].SourceMonth == "2026-09" {
			item09 = &vOct09.InProgress[i]
		}
	}
	if item09 == nil || !item09.IsCrossMonth || !item09.IsInWindow || item09.IsOverdue || !item09.IsDueToday {
		t.Fatalf("2026-10-09 cross window item = %+v", item09)
	}

	// 3. 2026-10-10（次日）：标 IsOverdue=true 进入 TodayFocus
	vOct10 := eval.Evaluate(time.Date(2026, 10, 10, 10, 0, 0, 0, testLoc()), state)
	var item10 *TaskItemView
	for i := range vOct10.TodayFocus {
		if vOct10.TodayFocus[i].TaskID == "after_cross_win" && vOct10.TodayFocus[i].SourceMonth == "2026-09" {
			item10 = &vOct10.TodayFocus[i]
		}
	}
	if item10 == nil || !item10.IsCrossMonth || !item10.IsOverdue || item10.IsInWindow {
		t.Fatalf("2026-10-10 cross window item = %+v", item10)
	}

	// 4. 2026-11-01：进入 PrevMonthUnfinished，DueDate=2026-10-09
	vNov01 := eval.Evaluate(time.Date(2026, 11, 1, 9, 0, 0, 0, testLoc()), state)
	var prevItem *PrevUnfinishedItem
	for i := range vNov01.PrevMonthUnfinished {
		if vNov01.PrevMonthUnfinished[i].TaskID == "after_cross_win" {
			prevItem = &vNov01.PrevMonthUnfinished[i]
		}
	}
	if prevItem == nil || !prevItem.IsOverdue || prevItem.DueDate == nil || !prevItem.DueDate.Equal(NewDate(2026, 10, 9)) {
		t.Fatalf("2026-11-01 PrevMonthUnfinished = %+v, want DueDate=2026-10-09", prevItem)
	}
}

func TestManualRecurringCrossMonthAndOrphan(t *testing.T) {
	req := true
	disabled := false
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:                  "adhoc_archive",
				Title:               "常规专项建档",
				AutoCompleteOnSteps: true,
				Schedule:            config.Schedule{Type: config.ScheduleTypeManualRecurring},
				Steps: []config.Step{
					{ID: "s1", Text: "阶段一", Required: &req},
					{ID: "s2", Text: "阶段二", Required: &req},
				},
			},
			{
				ID:       "disabled_adhoc_tpl",
				Title:    "停用常规模板",
				Enabled:  &disabled,
				Schedule: config.Schedule{Type: config.ScheduleTypeManualRecurring},
			},
		},
	}

	st := NewEmptyState()
	novTime := time.Date(2026, 11, 25, 10, 0, 0, 0, testLoc())
	decTime := time.Date(2026, 12, 18, 10, 0, 0, 0, testLoc())

	kNov, err := CreateManualInstance(cfg, st, "2026-11", "adhoc_archive", "批次A", novTime)
	if err != nil {
		t.Fatalf("CreateManualInstance nov failed: %v", err)
	}
	if _, err := ToggleStep(cfg, st, "2026-11", kNov, "s1", novTime); err != nil {
		t.Fatalf("ToggleStep nov s1 failed: %v", err)
	}
	// 12月实例预约 2027-01-20 提醒。
	kDec, err := CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次B", decTime)
	if err != nil {
		t.Fatalf("CreateManualInstance dec failed: %v", err)
	}
	if err := SetManualInstanceDueDate(st, "2026-12", kDec, "2027-01-20", decTime); err != nil {
		t.Fatalf("SetManualInstanceDueDate dec failed: %v", err)
	}

	// 12月已完成的旧实例（不应投影进 2027-01 Completed）。
	kDecDone, err := CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次Z", decTime)
	if err != nil {
		t.Fatalf("CreateManualInstance decDone failed: %v", err)
	}
	if _, err := ToggleTaskDone(cfg, st, "2026-12", kDecDone, decTime); err != nil {
		t.Fatalf("ToggleTaskDone decDone failed: %v", err)
	}

	// 已从配置移除模板的孤儿历史未完成实例。
	st.Months["2026-12"]["legacy_adhoc_tpl@1"] = &TaskProgress{
		Status:           StatusInProgress,
		Note:             "批次C",
		TitleSnapshot:    "历史归档模板",
		StepsSnapshotted: true,
		StepsSnapshot: []StepSnapshot{
			{ID: "p1", Text: "核对归档资料", Required: true},
		},
		StepsDone: make([]string, 0),
	}

	// 已停用模板（enabled: false）的历史孤儿实例：有 steps_snapshot 但省略 title_snapshot，应回退模板标题而非 taskID。
	st.Months["2026-12"]["disabled_adhoc_tpl@1"] = &TaskProgress{
		Status:           StatusInProgress,
		Note:             "批次D",
		StepsSnapshotted: true,
		StepsSnapshot: []StepSnapshot{
			{ID: "d1", Text: "确认复核项", Required: true},
		},
		StepsDone: make([]string, 0),
	}

	eval := NewRuleEvaluator(cfg)

	// 1. 2027-01-10：11月、12月未完成实例与孤儿实例均应投影至 InProgress，且不进 PrevMonthUnfinished。
	jan10 := time.Date(2027, 1, 10, 9, 0, 0, 0, testLoc())
	v10 := eval.Evaluate(jan10, st)
	if len(v10.PrevMonthUnfinished) != 0 {
		t.Fatalf("manual_recurring should not enter PrevMonthUnfinished, got %+v", v10.PrevMonthUnfinished)
	}
	if len(v10.Completed) != 0 {
		t.Fatalf("dec completed item should not appear in 2027-01 Completed, got %+v", v10.Completed)
	}

	findIn := func(list []TaskItemView, mk, key string) *TaskItemView {
		for i := range list {
			if list[i].MonthKey == mk && list[i].InstanceKey == key {
				return &list[i]
			}
		}
		return nil
	}

	itNov := findIn(v10.InProgress, "2026-11", kNov)
	if itNov == nil || !itNov.IsCrossMonth || itNov.SourceMonth != "2026-11" || itNov.Note != "批次A" || len(itNov.Steps) != 2 || !itNov.Steps[0].Done {
		t.Fatalf("2026-11 manual instance not projected intact: %+v", itNov)
	}
	itDec := findIn(v10.InProgress, "2026-12", kDec)
	if itDec == nil || !itDec.IsCrossMonth || itDec.ScheduledDate == nil || !itDec.ScheduledDate.Equal(NewDate(2027, 1, 20)) {
		t.Fatalf("2026-12 manual instance with future due date should be in InProgress: %+v", itDec)
	}
	itOrphan := findIn(v10.InProgress, "2026-12", "legacy_adhoc_tpl@1")
	if itOrphan == nil || !itOrphan.IsCrossMonth || itOrphan.Title != "历史归档模板" || itOrphan.Note != "批次C" || len(itOrphan.Steps) != 1 {
		t.Fatalf("orphan historical manual instance not projected: %+v", itOrphan)
	}
	itDisabledOrphan := findIn(v10.InProgress, "2026-12", "disabled_adhoc_tpl@1")
	if itDisabledOrphan == nil || itDisabledOrphan.Title != "停用常规模板" || itDisabledOrphan.Note != "批次D" {
		t.Fatalf("disabled template orphan should fallback to template Title, got %+v", itDisabledOrphan)
	}

	// 2. 2027-01-20：预约日当天，kDec 应升入 TodayFocus 且 IsDueToday=true。
	jan20 := time.Date(2027, 1, 20, 9, 0, 0, 0, testLoc())
	v20 := eval.Evaluate(jan20, st)
	itDec20 := findIn(v20.TodayFocus, "2026-12", kDec)
	if itDec20 == nil || !itDec20.IsDueToday || itDec20.IsOverdue {
		t.Fatalf("2027-01-20 expected kDec in TodayFocus with IsDueToday=true, got %+v", itDec20)
	}

	// 3. 在 2027-01-20 勾选 kNov 的最后一步 s2（自动完成）并手动完成孤儿实例 -> 写回原月并在 2027-01 Completed 可回看。
	autoDone, err := ToggleStep(cfg, st, "2026-11", kNov, "s2", jan20)
	if err != nil || !autoDone {
		t.Fatalf("ToggleStep kNov s2 = (%v, %v), want (true, nil)", autoDone, err)
	}
	if _, err := ToggleTaskDone(cfg, st, "2026-12", "legacy_adhoc_tpl@1", jan20); err != nil {
		t.Fatalf("ToggleTaskDone orphan failed: %v", err)
	}

	v20After := eval.Evaluate(jan20, st)
	if cNov := findIn(v20After.Completed, "2026-11", kNov); cNov == nil || !cNov.IsCrossMonth || cNov.SourceMonth != "2026-11" {
		t.Fatalf("expected kNov completed in 2027-01 to appear in Completed, got %+v", v20After.Completed)
	}
	if cOrphan := findIn(v20After.Completed, "2026-12", "legacy_adhoc_tpl@1"); cOrphan == nil || !cOrphan.IsCrossMonth {
		t.Fatalf("expected orphan completed in 2027-01 to appear in Completed, got %+v", v20After.Completed)
	}
}
