package core

import (
	"testing"
	"time"

	"workpin/internal/config"
)

func TestReminderTickSnoozeMuteAndNextDayRecovery(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:           "t_strong",
				Title:        "强提醒任务",
				RemindTime:   "10:00",
				StrongRemind: true,
				Schedule:     config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{10}},
			},
			{
				ID:           "t_win_daily",
				Title:        "每日窗口提醒",
				RemindTime:   "10:00",
				StrongRemind: false,
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    9,
					EndDay:      config.EndDayNumber(12),
					DailyRemind: config.BoolPtr(true),
				},
			},
			{
				ID:         "t_win_quiet",
				Title:      "不每日提醒窗口",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    9,
					EndDay:      config.EndDayNumber(12),
					DailyRemind: config.BoolPtr(false),
				},
			},
		},
	}

	state := NewEmptyState()
	planner := NewReminderPlanner()

	// 1. 09:59 尚未到点，不触发。
	tBefore := time.Date(2026, 11, 10, 9, 59, 0, 0, testLoc())
	if items := planner.EvaluateTick(cfg, state, tBefore); len(items) != 0 {
		t.Fatalf("expected 0 reminders before 10:00, got %+v", items)
	}

	// 2. 10:00 到点：触发 t_strong#d10（强提醒）与 t_win_daily（静音），不触发 t_win_quiet。
	tDue := time.Date(2026, 11, 10, 10, 0, 0, 0, testLoc())
	items := planner.EvaluateTick(cfg, state, tDue)
	if len(items) != 2 {
		t.Fatalf("expected 2 reminders at 10:00, got %+v", items)
	}
	if !items[0].StrongRemind || items[1].StrongRemind {
		t.Fatalf("StrongRemind flags mismatch: %+v", items)
	}

	// 标记已提醒后，同日 10:05 不重复触发。
	planner.MarkReminded(state, items, tDue, "")
	if again := planner.EvaluateTick(cfg, state, tDue.Add(5*time.Minute)); len(again) != 0 {
		t.Fatalf("expected 0 reminders after MarkReminded, got %+v", again)
	}

	// 3. 对 t_strong#d10 推迟 1 小时：10:59 不触发，11:00 再次触发，MarkReminded 后 11:05 不再触发。
	if err := SnoozeInstance(state, "2026-11", "t_strong#d10", time.Hour, tDue); err != nil {
		t.Fatalf("SnoozeInstance failed: %v", err)
	}
	if items := planner.EvaluateTick(cfg, state, tDue.Add(59*time.Minute)); len(items) != 0 {
		t.Fatalf("should not remind during snooze, got %+v", items)
	}
	snoozeDue := planner.EvaluateTick(cfg, state, tDue.Add(time.Hour))
	if len(snoozeDue) != 1 || snoozeDue[0].InstanceKey != "t_strong#d10" || !snoozeDue[0].IsSnoozeDue {
		t.Fatalf("expected snooze-due reminder for t_strong#d10, got %+v", snoozeDue)
	}
	planner.MarkReminded(state, snoozeDue, tDue.Add(time.Hour), "")
	if afterSnooze := planner.EvaluateTick(cfg, state, tDue.Add(65*time.Minute)); len(afterSnooze) != 0 {
		t.Fatalf("should clear snooze after MarkReminded, got %+v", afterSnooze)
	}

	// 4. 对 t_strong#d10 设置今日静默，即使次日前再推迟测试或补提醒也不弹，次日自动恢复。
	if err := MuteInstanceToday(state, "2026-11", "t_strong#d10", tDue); err != nil {
		t.Fatalf("MuteInstanceToday failed: %v", err)
	}
	if err := SnoozeInstance(state, "2026-11", "t_strong#d10", time.Minute, tDue); err != nil {
		t.Fatalf("SnoozeInstance failed: %v", err)
	}
	if muted := planner.EvaluateTick(cfg, state, tDue.Add(2*time.Minute)); len(muted) != 0 {
		t.Fatalf("muted instance should not remind today, got %+v", muted)
	}

	// 次日（2026-11-11 10:00）静默自动失效，t_strong#d10 已逾期恢复提醒。
	nextDay := time.Date(2026, 11, 11, 10, 0, 0, 0, testLoc())
	recovered := planner.EvaluateTick(cfg, state, nextDay)
	foundStrong := false
	for _, it := range recovered {
		if it.InstanceKey == "t_strong#d10" {
			foundStrong = true
		}
	}
	if !foundStrong {
		t.Fatalf("expected t_strong#d10 to recover on next day, got %+v", recovered)
	}
}

func TestReminderMissedDedupCrossMonthAndTransferredStop(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "pre_oct",
				Title:      "十月前置",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{30}},
			},
			{
				ID:         "cross_nov",
				Title:      "跨月十一月提醒",
				RemindTime: "09:30",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "pre_oct",
					OffsetWorkdays: 1, // 2026-10-30（周五）+ 1 工作日 = 2026-11-02（周一）
				},
			},
			{
				ID:         "nov_fixed",
				Title:      "十一月任务",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{2}},
			},
		},
	}

	state := NewEmptyState()
	// 2026-10-30 完成前置任务，激活跨月后继（落到 2026-11-02）。
	oct30 := time.Date(2026, 10, 30, 14, 0, 0, 0, testLoc())
	_, _ = ToggleTaskDone(cfg, state, "2026-10", "pre_oct#d30", oct30)

	// 2026-11-03 08:30 开机唤醒：cross_nov（2026-11-02）与 nov_fixed#d02（2026-11-02）均应被补提醒汇总。
	wakeNow := time.Date(2026, 11, 3, 8, 30, 0, 0, testLoc())
	planner := NewReminderPlanner()
	missed := planner.EvaluateMissed(cfg, state, wakeNow, "wake-001")
	if len(missed) != 2 {
		t.Fatalf("expected 2 missed reminders (cross_nov + nov_fixed#d02), got %+v", missed)
	}

	// 记录回执后：
	// (a) 再次调用 EvaluateMissed（相同或不同 batchID）不重复弹出；
	// (b) 09:00 定时检查 EvaluateTick 也不重复弹出。
	planner.MarkReminded(state, missed, wakeNow, "wake-001")
	if dup1 := planner.EvaluateMissed(cfg, state, wakeNow.Add(time.Minute), "wake-001"); len(dup1) != 0 {
		t.Fatalf("same batch missed should be deduped, got %+v", dup1)
	}
	if dup2 := planner.EvaluateTick(cfg, state, time.Date(2026, 11, 3, 9, 5, 0, 0, testLoc())); len(dup2) != 0 {
		t.Fatalf("tick after missed on same day should be deduped, got %+v", dup2)
	}

	// 将跨月源实例转入临时待办后，次日也不再对源实例发起提醒。
	_, _, err := TransferUnfinishedToTodo(state, "2026-10", "cross_nov", "跨月十一月提醒", wakeNow)
	if err != nil {
		t.Fatalf("TransferUnfinishedToTodo failed: %v", err)
	}
	nextDay := time.Date(2026, 11, 4, 10, 0, 0, 0, testLoc())
	nextItems := planner.EvaluateTick(cfg, state, nextDay)
	for _, it := range nextItems {
		if it.InstanceKey == "cross_nov" {
			t.Fatalf("transferred source instance should stop reminding, got %+v", it)
		}
	}
}

func TestReminderWindowMissedNextMorningAndDailyQuiet(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "win_daily",
				Title:      "每日窗口提醒",
				RemindTime: "14:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    21,
					EndDay:      config.EndDayNumber(26),
					DailyRemind: config.BoolPtr(true),
				},
			},
			{
				ID:         "win_once",
				Title:      "仅首日窗口提醒",
				RemindTime: "14:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    21,
					EndDay:      config.EndDayNumber(26),
					DailyRemind: config.BoolPtr(false),
				},
			},
		},
	}

	planner := NewReminderPlanner()
	wake22 := time.Date(2026, 11, 22, 8, 0, 0, 0, testLoc())

	// 场景 1：21 日 14:00 错过未提醒，22 日 08:00 唤醒 -> win_daily 与 win_once 均应命中补提醒。
	stateMissed := NewEmptyState()
	missed := planner.EvaluateMissed(cfg, stateMissed, wake22, "wake-22-a")
	if len(missed) != 2 {
		t.Fatalf("21日未提醒且22日08:00唤醒应命中2条补提醒，实际 %+v", missed)
	}

	// 场景 2：21 日已提醒过（LastRemindedDate == 2026-11-21），22 日 08:00 未到 14:00 唤醒 -> 均不误报。
	stateReminded := NewEmptyState()
	day21Remind := time.Date(2026, 11, 21, 14, 0, 0, 0, testLoc())
	m := EnsureMonth(stateReminded, "2026-11")
	m["win_daily"] = &TaskProgress{Status: StatusPending, LastRemindedDate: "2026-11-21", StepsDone: []string{}}
	m["win_once"] = &TaskProgress{Status: StatusPending, LastRemindedDate: "2026-11-21", StepsDone: []string{}}
	_ = day21Remind

	if noFalse := planner.EvaluateMissed(cfg, stateReminded, wake22, "wake-22-b"); len(noFalse) != 0 {
		t.Fatalf("21日已提醒后22日08:00唤醒不应误报，实际 %+v", noFalse)
	}
}

func TestReminderWindowOnceFirstDayAndSnoozeDue(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:           "win_once",
				Title:        "仅首日提醒强提醒窗口",
				RemindTime:   "14:00",
				StrongRemind: true,
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeWindow,
					StartDay:    21,
					EndDay:      config.EndDayNumber(26),
					DailyRemind: config.BoolPtr(false),
				},
			},
		},
	}

	planner := NewReminderPlanner()

	// 1. 首日 21 日 13:59 不触发 -> 21 日 14:00 EvaluateTick 与 EvaluateMissed 均触发。
	stateFirstDay := NewEmptyState()
	d21Before := time.Date(2026, 11, 21, 13, 59, 0, 0, testLoc())
	if items := planner.EvaluateTick(cfg, stateFirstDay, d21Before); len(items) != 0 {
		t.Fatalf("21日 13:59 EvaluateTick 不应触发，实际 %+v", items)
	}
	if items := planner.EvaluateMissed(cfg, stateFirstDay, d21Before, "wake-21-before"); len(items) != 0 {
		t.Fatalf("21日 13:59 EvaluateMissed 不应触发，实际 %+v", items)
	}

	d21Due := time.Date(2026, 11, 21, 14, 0, 0, 0, testLoc())
	tick21 := planner.EvaluateTick(cfg, stateFirstDay, d21Due)
	if len(tick21) != 1 || tick21[0].InstanceKey != "win_once" || !tick21[0].StrongRemind {
		t.Fatalf("21日 14:00 EvaluateTick 应触发 win_once，实际 %+v", tick21)
	}
	missed21 := planner.EvaluateMissed(cfg, stateFirstDay, d21Due, "wake-21-due")
	if len(missed21) != 1 || missed21[0].InstanceKey != "win_once" || !missed21[0].StrongRemind {
		t.Fatalf("21日 14:00 EvaluateMissed 应触发 win_once，实际 %+v", missed21)
	}

	// 2. 首日错过后，22 日 08:00 EvaluateMissed 补发并 MarkReminded -> 再次 EvaluateMissed 不重复。
	stateMissed := NewEmptyState()
	d22Morning := time.Date(2026, 11, 22, 8, 0, 0, 0, testLoc())
	missed22 := planner.EvaluateMissed(cfg, stateMissed, d22Morning, "wake-22-0800")
	if len(missed22) != 1 || missed22[0].InstanceKey != "win_once" {
		t.Fatalf("22日 08:00 EvaluateMissed 应补发 win_once，实际 %+v", missed22)
	}
	planner.MarkReminded(stateMissed, missed22, d22Morning, "wake-22-0800")
	if dup := planner.EvaluateMissed(cfg, stateMissed, d22Morning, "wake-22-0800-b"); len(dup) != 0 {
		t.Fatalf("MarkReminded 后 22日 08:00 再次 EvaluateMissed 不应重复，实际 %+v", dup)
	}

	// 3. 用户推迟 1 小时至 22 日 09:00：
	//    22 日 08:59 不触发 -> 22 日 09:00 EvaluateTick 与 EvaluateMissed 均触发 -> MarkReminded 后 22 日 09:01 不重复触发。
	if err := SnoozeInstance(stateMissed, "2026-11", "win_once", time.Hour, d22Morning); err != nil {
		t.Fatalf("SnoozeInstance failed: %v", err)
	}
	d22BeforeSnooze := time.Date(2026, 11, 22, 8, 59, 0, 0, testLoc())
	if items := planner.EvaluateTick(cfg, stateMissed, d22BeforeSnooze); len(items) != 0 {
		t.Fatalf("22日 08:59 推迟期内 EvaluateTick 不应触发，实际 %+v", items)
	}
	if items := planner.EvaluateMissed(cfg, stateMissed, d22BeforeSnooze, "wake-22-0859"); len(items) != 0 {
		t.Fatalf("22日 08:59 推迟期内 EvaluateMissed 不应触发，实际 %+v", items)
	}

	d22SnoozeDue := time.Date(2026, 11, 22, 9, 0, 0, 0, testLoc())
	snoozeTick := planner.EvaluateTick(cfg, stateMissed, d22SnoozeDue)
	if len(snoozeTick) != 1 || snoozeTick[0].InstanceKey != "win_once" || !snoozeTick[0].IsSnoozeDue || !snoozeTick[0].RemindAt.Equal(d22SnoozeDue) {
		t.Fatalf("22日 09:00 EvaluateTick 应触发推迟到期的 win_once，实际 %+v", snoozeTick)
	}
	snoozeMissed := planner.EvaluateMissed(cfg, stateMissed, d22SnoozeDue, "wake-22-0900")
	if len(snoozeMissed) != 1 || snoozeMissed[0].InstanceKey != "win_once" || !snoozeMissed[0].IsSnoozeDue || !snoozeMissed[0].RemindAt.Equal(d22SnoozeDue) {
		t.Fatalf("22日 09:00 EvaluateMissed 应触发推迟到期的 win_once，实际 %+v", snoozeMissed)
	}

	planner.MarkReminded(stateMissed, snoozeTick, d22SnoozeDue, "")
	d22AfterSnooze := time.Date(2026, 11, 22, 9, 1, 0, 0, testLoc())
	if afterTick := planner.EvaluateTick(cfg, stateMissed, d22AfterSnooze); len(afterTick) != 0 {
		t.Fatalf("MarkReminded 后 22日 09:01 EvaluateTick 不应重复触发，实际 %+v", afterTick)
	}
	if afterMissed := planner.EvaluateMissed(cfg, stateMissed, d22AfterSnooze, "wake-22-0901"); len(afterMissed) != 0 {
		t.Fatalf("MarkReminded 后 22日 09:01 EvaluateMissed 不应重复触发，实际 %+v", afterMissed)
	}
}

func TestReminderAfterTaskWindowDailyOnceMissedAndOverdue(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:         "pre_task",
				Title:      "前置准备",
				RemindTime: "09:00",
				Schedule:   config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{10}},
			},
			{
				ID:         "after_daily",
				Title:      "每日窗口后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeAfterTask,
					DependsOn:   "pre_task",
					EndDay:      config.EndDayNumber(12),
					DailyRemind: config.BoolPtr(true),
				},
			},
			{
				ID:         "after_once",
				Title:      "仅首日窗口后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:        config.ScheduleTypeAfterTask,
					DependsOn:   "pre_task",
					EndDay:      config.EndDayNumber(12),
					DailyRemind: config.BoolPtr(false),
				},
			},
			{
				ID:         "after_delayed",
				Title:      "延迟起始窗口后继",
				RemindTime: "10:00",
				Schedule: config.Schedule{
					Type:           config.ScheduleTypeAfterTask,
					DependsOn:      "pre_task",
					OffsetWorkdays: 2, // 11-10 + 2 工作日 = 11-12
					EndDay:         config.EndDayNumber(15),
					DailyRemind:    config.BoolPtr(true),
				},
			},
		},
	}

	planner := NewReminderPlanner()
	hasTask := func(items []ReminderItem, id string) (ReminderItem, bool) {
		for _, it := range items {
			if it.TaskID == id {
				return it, true
			}
		}
		return ReminderItem{}, false
	}

	// 1. 激活当日：前置晚于 remind_time（14:30 > 10:00）完成 -> after_daily 与 after_once 立即触发，after_delayed 尚未到起始日不触发。
	state := NewEmptyState()
	tDone := time.Date(2026, 11, 10, 14, 30, 0, 0, testLoc())
	if _, err := ToggleTaskDone(cfg, state, "2026-11", "pre_task#d10", tDone); err != nil {
		t.Fatalf("ToggleTaskDone failed: %v", err)
	}

	tickDay0 := planner.EvaluateTick(cfg, state, tDone)
	if r, ok := hasTask(tickDay0, "after_daily"); !ok || !r.RemindAt.Equal(tDone) || r.IsOverdue {
		t.Fatalf("activation day after_daily tick = (%+v, %v), want RemindAt=%v", r, ok, tDone)
	}
	if r, ok := hasTask(tickDay0, "after_once"); !ok || !r.RemindAt.Equal(tDone) || r.IsOverdue {
		t.Fatalf("activation day after_once tick = (%+v, %v), want RemindAt=%v", r, ok, tDone)
	}
	if _, ok := hasTask(tickDay0, "after_delayed"); ok {
		t.Fatalf("after_delayed should not remind before WindowStart")
	}

	// 2. 场景 A：首日已提醒后，次日（11-11）：
	//    - 09:59 均不触发；
	//    - 10:00 仅 after_daily 触发，after_once 不触发。
	planner.MarkReminded(state, tickDay0, tDone, "")
	if items := planner.EvaluateTick(cfg, state, time.Date(2026, 11, 11, 9, 59, 0, 0, testLoc())); len(items) != 0 {
		t.Fatalf("11-11 09:59 should not trigger, got %+v", items)
	}
	tickDay1 := planner.EvaluateTick(cfg, state, time.Date(2026, 11, 11, 10, 0, 0, 0, testLoc()))
	if _, ok := hasTask(tickDay1, "after_daily"); !ok {
		t.Fatalf("11-11 10:00 should trigger after_daily, got %+v", tickDay1)
	}
	if _, ok := hasTask(tickDay1, "after_once"); ok {
		t.Fatalf("11-11 10:00 should not trigger after_once, got %+v", tickDay1)
	}

	// 3. 场景 B：首日错过未提醒，次日（11-11）08:00 唤醒补提醒 -> after_daily（昨日漏提醒）与 after_once（首次补提醒）均应命中。
	stateMissed := NewEmptyState()
	_, _ = ToggleTaskDone(cfg, stateMissed, "2026-11", "pre_task#d10", tDone)
	wake11 := time.Date(2026, 11, 11, 8, 0, 0, 0, testLoc())
	missed11 := planner.EvaluateMissed(cfg, stateMissed, wake11, "wake-11")
	if _, ok := hasTask(missed11, "after_daily"); !ok {
		t.Fatalf("11-11 08:00 EvaluateMissed should catch missed after_daily, got %+v", missed11)
	}
	if _, ok := hasTask(missed11, "after_once"); !ok {
		t.Fatalf("11-11 08:00 EvaluateMissed should catch first missed after_once, got %+v", missed11)
	}
	if _, ok := hasTask(missed11, "after_delayed"); ok {
		t.Fatalf("11-11 08:00 EvaluateMissed should not trigger after_delayed before WindowStart")
	}

	// 4. 逾期日（结束日 11-12 的次日 11-13）：
	//    - 08:00 EvaluateMissed 命中 after_daily 与 after_once（均标 IsOverdue=true）；
	//    - 10:00 EvaluateTick 命中 after_daily 与 after_once（逾期后无论 daily_remind 均提醒）。
	wake13 := time.Date(2026, 11, 13, 8, 0, 0, 0, testLoc())
	missed13 := planner.EvaluateMissed(cfg, state, wake13, "wake-13")
	if r, ok := hasTask(missed13, "after_daily"); !ok || !r.IsOverdue {
		t.Fatalf("11-13 08:00 EvaluateMissed after_daily = (%+v, %v), want overdue", r, ok)
	}
	if r, ok := hasTask(missed13, "after_once"); !ok || !r.IsOverdue {
		t.Fatalf("11-13 08:00 EvaluateMissed after_once = (%+v, %v), want overdue", r, ok)
	}

	tick13 := planner.EvaluateTick(cfg, state, time.Date(2026, 11, 13, 10, 0, 0, 0, testLoc()))
	if r, ok := hasTask(tick13, "after_daily"); !ok || !r.IsOverdue {
		t.Fatalf("11-13 10:00 EvaluateTick after_daily = (%+v, %v), want overdue", r, ok)
	}
	if r, ok := hasTask(tick13, "after_once"); !ok || !r.IsOverdue {
		t.Fatalf("11-13 10:00 EvaluateTick after_once = (%+v, %v), want overdue", r, ok)
	}
}

func TestManualRecurringDueDateReminders(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:           "adhoc_archive",
				Title:        "常规专项建档",
				RemindTime:   "09:30",
				StrongRemind: true,
				Schedule:     config.Schedule{Type: config.ScheduleTypeManualRecurring},
			},
		},
	}

	st := NewEmptyState()
	dec10 := time.Date(2026, 12, 10, 10, 0, 0, 0, testLoc())
	kNoDue, err := CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次A", dec10)
	if err != nil {
		t.Fatalf("CreateManualInstance kNoDue failed: %v", err)
	}
	kDue, err := CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次B", dec10)
	if err != nil {
		t.Fatalf("CreateManualInstance kDue failed: %v", err)
	}
	if err := SetManualInstanceDueDate(st, "2026-12", kDue, "2027-01-20", dec10); err != nil {
		t.Fatalf("SetManualInstanceDueDate failed: %v", err)
	}

	planner := NewReminderPlanner()

	// 1. 未到日（2027-01-19 10:00）：无 DueDate 与未来 DueDate 均不提醒。
	t19 := time.Date(2027, 1, 19, 10, 0, 0, 0, testLoc())
	if due := planner.EvaluateTick(cfg, st, t19); len(due) != 0 {
		t.Fatalf("2027-01-19 expected 0 reminders, got %+v", due)
	}

	// 1.5 未来预约日（2027-01-20 > 2027-01-19）即使存在已到期的 SnoozedUntil，也不得提前触发 Tick 或 Missed。
	st.Months["2026-12"][kDue].SnoozedUntil = stringPtr(t19.Add(-10 * time.Minute).Format(time.RFC3339))
	if due := planner.EvaluateTick(cfg, st, t19); len(due) != 0 {
		t.Fatalf("future due_date manual instance must not trigger EvaluateTick via SnoozedUntil, got %+v", due)
	}
	if missed := planner.EvaluateMissed(cfg, st, t19, "wake-19"); len(missed) != 0 {
		t.Fatalf("future due_date manual instance must not trigger EvaluateMissed via SnoozedUntil, got %+v", missed)
	}
	st.Months["2026-12"][kDue].SnoozedUntil = nil

	// 2. 当日未到 remind_time（2027-01-20 09:00）：不提醒。
	if due := planner.EvaluateTick(cfg, st, time.Date(2027, 1, 20, 9, 0, 0, 0, testLoc())); len(due) != 0 {
		t.Fatalf("2027-01-20 09:00 expected 0 reminders, got %+v", due)
	}

	// 3. 当日到 remind_time（2027-01-20 09:30）：命中 kDue，Title 包含批次备注，不命中 kNoDue。
	t20 := time.Date(2027, 1, 20, 9, 30, 0, 0, testLoc())
	due20 := planner.EvaluateTick(cfg, st, t20)
	if len(due20) != 1 || due20[0].InstanceKey != kDue || due20[0].Title != "常规专项建档 · 批次B" || due20[0].SourceMonth != "2026-12" {
		t.Fatalf("2027-01-20 09:30 EvaluateTick = %+v, want single %s with title '常规专项建档 · 批次B'", due20, kDue)
	}
	if due20[0].InstanceKey == kNoDue {
		t.Fatalf("kNoDue should never remind")
	}

	// MarkReminded 应写回原月 2026-12，同日再次 Tick 防重不再弹出。
	planner.MarkReminded(st, due20, t20, "")
	if st.Months["2026-12"][kDue].LastRemindedDate != "2027-01-20" {
		t.Fatalf("expected LastRemindedDate written to source month 2026-12, got %q", st.Months["2026-12"][kDue].LastRemindedDate)
	}
	if again := planner.EvaluateTick(cfg, st, t20.Add(5*time.Minute)); len(again) != 0 {
		t.Fatalf("same-day second tick should be deduped, got %+v", again)
	}

	// 4. Snooze 1h 后到期再次提醒。
	if err := SnoozeInstance(st, "2026-12", kDue, time.Hour, t20); err != nil {
		t.Fatalf("SnoozeInstance failed: %v", err)
	}
	if snoozeEarly := planner.EvaluateTick(cfg, st, t20.Add(30*time.Minute)); len(snoozeEarly) != 0 {
		t.Fatalf("before snooze expiry expected 0 reminders, got %+v", snoozeEarly)
	}
	snoozeDue := planner.EvaluateTick(cfg, st, t20.Add(time.Hour))
	if len(snoozeDue) != 1 || !snoozeDue[0].IsSnoozeDue || snoozeDue[0].Title != "常规专项建档 · 批次B" {
		t.Fatalf("after snooze expiry got %+v", snoozeDue)
	}

	// 5. 今日静默生效。
	if err := MuteInstanceToday(st, "2026-12", kDue, t20); err != nil {
		t.Fatalf("MuteInstanceToday failed: %v", err)
	}
	if muted := planner.EvaluateTick(cfg, st, t20.Add(time.Hour)); len(muted) != 0 {
		t.Fatalf("muted today expected 0 reminders, got %+v", muted)
	}

	// 6. 次日逾期（2027-01-21 08:00）：EvaluateMissed 命中且 IsOverdue=true。
	st.Months["2026-12"][kDue].SnoozedUntil = nil
	missed21 := planner.EvaluateMissed(cfg, st, time.Date(2027, 1, 21, 8, 0, 0, 0, testLoc()), "wake-21")
	if len(missed21) != 1 || !missed21[0].IsOverdue || missed21[0].InstanceKey != kDue {
		t.Fatalf("2027-01-21 08:00 EvaluateMissed = %+v, want overdue %s", missed21, kDue)
	}
}
