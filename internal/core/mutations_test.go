package core

import (
	"encoding/json"
	"testing"
	"time"

	"workpin/internal/config"
)

func TestToggleStepAutoCompleteAndNoRequiredGuard(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:                  "auto_task",
				Title:               "自动完成任务",
				Schedule:            config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: 1},
				AutoCompleteOnSteps: true,
				Steps: []config.Step{
					{ID: "r1", Text: "必选1", Required: config.BoolPtr(true)},
					{ID: "r2", Text: "必选2", Required: config.BoolPtr(true)},
					{ID: "opt", Text: "可选", Required: config.BoolPtr(false)},
				},
			},
			{
				ID:                  "optional_only",
				Title:               "全可选步骤任务",
				Schedule:            config.Schedule{Type: config.ScheduleTypeNthWorkday, Nth: 1},
				AutoCompleteOnSteps: true,
				Steps: []config.Step{
					{ID: "opt1", Text: "仅可选", Required: config.BoolPtr(false)},
				},
			},
		},
	}

	state := NewEmptyState()
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, testLoc())

	// 勾第 1 个必选步骤 -> in_progress，不自动完成。
	auto, err := ToggleStep(cfg, state, "2026-11", "auto_task", "r1", now)
	if err != nil || auto {
		t.Fatalf("ToggleStep(r1) = (%v, %v), want (false, nil)", auto, err)
	}
	if got := state.Months["2026-11"]["auto_task"].Status; got != StatusInProgress {
		t.Fatalf("status = %q, want %q", got, StatusInProgress)
	}

	// 勾第 2 个必选步骤 -> 所有必选完成，自动 done。
	auto, err = ToggleStep(cfg, state, "2026-11", "auto_task", "r2", now.Add(time.Minute))
	if err != nil || !auto {
		t.Fatalf("ToggleStep(r2) = (%v, %v), want (true, nil)", auto, err)
	}
	prog := state.Months["2026-11"]["auto_task"]
	if prog.Status != StatusDone || prog.CompletedAt == nil {
		t.Fatalf("expected auto completed, got %+v", prog)
	}

	// 取消一个必选步骤 -> 回退 in_progress 并清空 completed_at。
	_, err = ToggleStep(cfg, state, "2026-11", "auto_task", "r1", now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("uncheck r1 failed: %v", err)
	}
	if prog.Status != StatusInProgress || prog.CompletedAt != nil {
		t.Fatalf("expected reverted to in_progress, got %+v", prog)
	}

	// 无必选步骤任务即使开启 auto_complete_on_steps 也不误触发自动完成。
	auto, err = ToggleStep(cfg, state, "2026-11", "optional_only", "opt1", now)
	if err != nil || auto {
		t.Fatalf("optional_only should not auto-complete, got (%v, %v)", auto, err)
	}
	if state.Months["2026-11"]["optional_only"].Status != StatusInProgress {
		t.Fatalf("optional_only status = %q, want in_progress", state.Months["2026-11"]["optional_only"].Status)
	}
}

func TestManualRecurringInstanceSnapshotAndOrder(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:       "adhoc",
				Title:    "专项建档V1",
				Schedule: config.Schedule{Type: config.ScheduleTypeManualRecurring},
				Steps: []config.Step{
					{ID: "s1", Text: "原始步骤1"},
				},
			},
		},
	}

	state := NewEmptyState()
	now := time.Date(2026, 11, 5, 9, 0, 0, 0, testLoc())

	k1, err := CreateManualInstance(cfg, state, "2026-11", "adhoc", "批次A", now)
	if err != nil || k1 != "adhoc@1" {
		t.Fatalf("CreateManualInstance 1 = (%q, %v), want (adhoc@1, nil)", k1, err)
	}
	k2, err := CreateManualInstance(cfg, state, "2026-11", "adhoc", "批次B", now.Add(time.Minute))
	if err != nil || k2 != "adhoc@2" {
		t.Fatalf("CreateManualInstance 2 = (%q, %v), want (adhoc@2, nil)", k2, err)
	}

	// 修改配置中模板标题与步骤，验证已固化快照不受影响。
	cfg.Tasks[0].Title = "专项建档V2"
	cfg.Tasks[0].Steps = []config.Step{{ID: "s9", Text: "新步骤"}}

	view := NewRuleEvaluator(cfg).Evaluate(now, state)
	if len(view.InProgress) != 2 {
		t.Fatalf("expected 2 manual instances in progress, got %d", len(view.InProgress))
	}
	if view.InProgress[0].Title != "专项建档V1" || len(view.InProgress[0].Steps) != 1 || view.InProgress[0].Steps[0].ID != "s1" {
		t.Fatalf("snapshot not preserved: %+v", view.InProgress[0])
	}
}

func TestManualTodoSortPinMoveDeleteAndTransferDedup(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:       "oct_task",
				Title:    "十月归档",
				Schedule: config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{10}},
			},
		},
	}

	state := NewEmptyState()
	EnsureMonth(state, "2026-10") // 模拟 2026-10 存在运行记录但 oct_task#d10 未完成。

	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, testLoc())
	td1, err := AddManualTodo(state, "待办1", nil, t0)
	if err != nil {
		t.Fatalf("AddManualTodo 1: %v", err)
	}
	td2, err := AddManualTodo(state, "待办2", nil, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("AddManualTodo 2: %v", err)
	}
	td3, err := AddManualTodo(state, "待办3", nil, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("AddManualTodo 3: %v", err)
	}

	// 置顶 td3。
	if err := PinManualTodo(state, td3.ID, t0.Add(3*time.Minute)); err != nil {
		t.Fatalf("PinManualTodo: %v", err)
	}
	if state.ManualTodos[0].ID != td3.ID || state.ManualTodos[0].Order != 1 {
		t.Fatalf("expected td3 pinned at 0, got %+v", state.ManualTodos[0])
	}

	// 将 td1 移至第 1 位（0-based index 1）。
	if err := MoveManualTodo(state, td1.ID, 1, t0.Add(4*time.Minute)); err != nil {
		t.Fatalf("MoveManualTodo: %v", err)
	}
	if state.ManualTodos[1].ID != td1.ID {
		t.Fatalf("expected td1 at index 1, got %s", state.ManualTodos[1].ID)
	}

	// 完成 td3 后，在视图排序中未完成项（td1, td2）排在已完成项（td3）之前。
	if _, err := ToggleManualTodo(state, td3.ID, t0.Add(5*time.Minute)); err != nil {
		t.Fatalf("ToggleManualTodo: %v", err)
	}
	v1 := NewRuleEvaluator(cfg).Evaluate(t0.Add(6*time.Minute), state)
	if len(v1.ManualTodos) != 3 || v1.ManualTodos[0].ID != td1.ID || v1.ManualTodos[2].ID != td3.ID {
		t.Fatalf("ManualTodos sort mismatch: %+v", v1.ManualTodos)
	}

	// 删除 td2。
	if err := DeleteManualTodo(state, td2.ID, t0.Add(7*time.Minute)); err != nil {
		t.Fatalf("DeleteManualTodo: %v", err)
	}
	if len(state.ManualTodos) != 2 {
		t.Fatalf("expected 2 todos after delete, got %d", len(state.ManualTodos))
	}

	// 上月未清零项应包含 oct_task#d10。
	if len(v1.PrevMonthUnfinished) != 1 || v1.PrevMonthUnfinished[0].FromKey != "oct_task#d10" {
		t.Fatalf("PrevMonthUnfinished = %+v", v1.PrevMonthUnfinished)
	}

	// 首次转入。
	transferred, already, err := TransferUnfinishedToTodo(state, "2026-10", "oct_task#d10", "十月归档", t0.Add(8*time.Minute))
	if err != nil || already || transferred == nil {
		t.Fatalf("TransferUnfinishedToTodo 1 = (%+v, %v, %v)", transferred, already, err)
	}
	if state.Months["2026-10"]["oct_task#d10"].TransferredToTodoID != transferred.ID {
		t.Fatalf("source TransferredToTodoID not set")
	}

	// 重复转入必须防重。
	transferred2, already2, err := TransferUnfinishedToTodo(state, "2026-10", "oct_task#d10", "十月归档", t0.Add(9*time.Minute))
	if err != nil || !already2 || transferred2.ID != transferred.ID {
		t.Fatalf("TransferUnfinishedToTodo dedup failed: (%+v, %v, %v)", transferred2, already2, err)
	}

	// 转入后不再出现在 PrevMonthUnfinished 中。
	v2 := NewRuleEvaluator(cfg).Evaluate(t0.Add(10*time.Minute), state)
	if len(v2.PrevMonthUnfinished) != 0 {
		t.Fatalf("expected empty PrevMonthUnfinished after transfer, got %+v", v2.PrevMonthUnfinished)
	}
}

func TestEnsureMonthPreservesHistory(t *testing.T) {
	state := NewEmptyState()
	m1 := EnsureMonth(state, "2026-10")
	m1["t1"] = &TaskProgress{Status: StatusDone}

	m2 := EnsureMonth(state, "2026-11")
	if len(m2) != 0 {
		t.Fatalf("new month should be empty")
	}
	if state.Months["2026-10"]["t1"].Status != StatusDone {
		t.Fatalf("historical month data should be preserved")
	}
}

func TestManualRecurringEmptyStepsSnapshotImmuneToTemplateHotReload(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:       "adhoc_empty",
				Title:    "无步骤模板",
				Schedule: config.Schedule{Type: config.ScheduleTypeManualRecurring},
				Steps:    nil,
			},
		},
	}

	state := NewEmptyState()
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, testLoc())

	k1, err := CreateManualInstance(cfg, state, "2026-11", "adhoc_empty", "旧实例", now)
	if err != nil || k1 != "adhoc_empty@1" {
		t.Fatalf("CreateManualInstance @1 = (%q, %v)", k1, err)
	}
	if !state.Months["2026-11"][k1].StepsSnapshotted {
		t.Fatalf("@1 should have StepsSnapshotted=true")
	}

	// 模板热更新新增必选步骤 s1。
	cfg.Tasks[0].Steps = []config.Step{
		{ID: "s1", Text: "新增必选步骤", Required: config.BoolPtr(true)},
	}

	// @1 视图步骤必须仍为空，且 ToggleStep("s1") 必须报错拒绝。
	view := NewRuleEvaluator(cfg).Evaluate(now.Add(time.Minute), state)
	if len(view.InProgress) != 1 || view.InProgress[0].InstanceKey != "adhoc_empty@1" {
		t.Fatalf("unexpected InProgress: %+v", view.InProgress)
	}
	if len(view.InProgress[0].Steps) != 0 {
		t.Fatalf("@1 should keep empty steps after template hot reload, got %+v", view.InProgress[0].Steps)
	}
	if _, err := ToggleStep(cfg, state, "2026-11", "adhoc_empty@1", "s1", now.Add(2*time.Minute)); err == nil {
		t.Fatalf("ToggleStep on @1 for newly added template step s1 must fail")
	}

	// 新建 @2 应正常包含 s1 且允许勾选。
	k2, err := CreateManualInstance(cfg, state, "2026-11", "adhoc_empty", "新实例", now.Add(3*time.Minute))
	if err != nil || k2 != "adhoc_empty@2" {
		t.Fatalf("CreateManualInstance @2 = (%q, %v)", k2, err)
	}
	view2 := NewRuleEvaluator(cfg).Evaluate(now.Add(4*time.Minute), state)
	if len(view2.InProgress) != 2 || len(view2.InProgress[1].Steps) != 1 || view2.InProgress[1].Steps[0].ID != "s1" {
		t.Fatalf("@2 should contain new template step s1, got %+v", view2.InProgress)
	}
	if _, err := ToggleStep(cfg, state, "2026-11", "adhoc_empty@2", "s1", now.Add(5*time.Minute)); err != nil {
		t.Fatalf("ToggleStep on @2 for s1 should succeed, got %v", err)
	}
}

func TestManualRecurringLegacyEmptySnapshotImmuneToTemplateReload(t *testing.T) {
	// 构造不含 steps_snapshotted 和 steps_snapshot 的旧版 schema_version: 1 JSON。
	legacyJSON := []byte(`{
		"schema_version": 1,
		"updated_at": "2026-11-10T09:00:00+08:00",
		"ui_state": {},
		"months": {
			"2026-11": {
				"adhoc@1": {
					"status": "in_progress",
					"note": "旧档空步骤实例",
					"title_snapshot": "临时排查",
					"completed_at": null,
					"steps_done": [],
					"snoozed_until": null,
					"muted_date": null
				}
			}
		},
		"manual_todos": []
	}`)

	var state State
	if err := json.Unmarshal(legacyJSON, &state); err != nil {
		t.Fatalf("Unmarshal legacy state failed: %v", err)
	}

	// 模板热更新新增必选步骤 s1。
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Tasks: []config.Task{
			{
				ID:                  "adhoc",
				Title:               "临时排查",
				AutoCompleteOnSteps: true,
				Schedule:            config.Schedule{Type: config.ScheduleTypeManualRecurring},
				Steps: []config.Step{
					{ID: "s1", Text: "新增必选步骤", Required: config.BoolPtr(true)},
				},
			},
		},
	}

	now := time.Date(2026, 11, 10, 10, 0, 0, 0, testLoc())

	// @1 步骤必须仍为空，且 ToggleStep("s1") 返回错误拒绝。
	view := NewRuleEvaluator(cfg).Evaluate(now, &state)
	if len(view.InProgress) != 1 || view.InProgress[0].InstanceKey != "adhoc@1" {
		t.Fatalf("unexpected InProgress: %+v", view.InProgress)
	}
	if len(view.InProgress[0].Steps) != 0 {
		t.Fatalf("legacy adhoc@1 should keep 0 steps after template reload, got %+v", view.InProgress[0].Steps)
	}
	if _, err := ToggleStep(cfg, &state, "2026-11", "adhoc@1", "s1", now.Add(time.Minute)); err == nil {
		t.Fatalf("ToggleStep on legacy adhoc@1 for newly added step s1 must fail")
	}

	// 新建 @2 正常包含 s1 且可勾选。
	k2, err := CreateManualInstance(cfg, &state, "2026-11", "adhoc", "新实例", now.Add(2*time.Minute))
	if err != nil || k2 != "adhoc@2" {
		t.Fatalf("CreateManualInstance @2 = (%q, %v)", k2, err)
	}
	view2 := NewRuleEvaluator(cfg).Evaluate(now.Add(3*time.Minute), &state)
	if len(view2.InProgress) != 2 || len(view2.InProgress[1].Steps) != 1 || view2.InProgress[1].Steps[0].ID != "s1" {
		t.Fatalf("new adhoc@2 should contain step s1, got %+v", view2.InProgress)
	}
	if _, err := ToggleStep(cfg, &state, "2026-11", "adhoc@2", "s1", now.Add(4*time.Minute)); err != nil {
		t.Fatalf("ToggleStep on adhoc@2 for s1 should succeed, got %v", err)
	}
}

func TestSyncDependentAfterTaskDueDateWindowAndLegacy(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays:      officialHolidays2026And2027(),
		Tasks: []config.Task{
			{
				ID:       "pre",
				Title:    "前置汇总",
				Schedule: config.Schedule{Type: config.ScheduleTypeFixedDays, Days: []int{10}},
			},
			{
				ID:    "after_win_end",
				Title: "月底窗口后继",
				Schedule: config.Schedule{
					Type:      config.ScheduleTypeAfterTask,
					DependsOn: "pre",
					EndDay:    config.EndDayMonthEnd(),
				},
			},
			{
				ID:    "after_win_day25",
				Title: "25日窗口后继",
				Schedule: config.Schedule{
					Type:      config.ScheduleTypeAfterTask,
					DependsOn: "pre",
					EndDay:    config.EndDayNumber(25),
				},
			},
			{
				ID:    "after_legacy",
				Title: "传统单日后继",
				Schedule: config.Schedule{
					Type:      config.ScheduleTypeAfterTask,
					DependsOn: "pre",
				},
			},
		},
	}

	state := NewEmptyState()
	now := time.Date(2026, 11, 10, 14, 0, 0, 0, testLoc())

	if _, err := ToggleTaskDone(cfg, state, "2026-11", "pre#d10", now); err != nil {
		t.Fatalf("ToggleTaskDone pre#d10 failed: %v", err)
	}

	m := state.Months["2026-11"]
	if got := m["after_win_end"].DueDate; got != "2026-11-30" {
		t.Fatalf("after_win_end DueDate = %q, want 2026-11-30", got)
	}
	if got := m["after_win_day25"].DueDate; got != "2026-11-25" {
		t.Fatalf("after_win_day25 DueDate = %q, want 2026-11-25", got)
	}
	if got := m["after_legacy"].DueDate; got != "2026-11-10" {
		t.Fatalf("after_legacy DueDate = %q, want 2026-11-10", got)
	}

	// 撤销前置完成 -> 未完成后继 DueDate 清空。
	if _, err := ToggleTaskDone(cfg, state, "2026-11", "pre#d10", now.Add(time.Minute)); err != nil {
		t.Fatalf("undo pre#d10 failed: %v", err)
	}
	if m["after_win_end"].DueDate != "" || m["after_win_day25"].DueDate != "" || m["after_legacy"].DueDate != "" {
		t.Fatalf("expected DueDate cleared after undoing predecessor, got %+v %+v %+v",
			m["after_win_end"].DueDate, m["after_win_day25"].DueDate, m["after_legacy"].DueDate)
	}
}
