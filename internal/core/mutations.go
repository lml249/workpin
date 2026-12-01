package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"workpin/internal/config"
)

// ToggleStep 勾选或取消指定任务实例的 SOP 子步骤。
// 若任务启用了 auto_complete_on_steps 且至少存在 1 个必选步骤且全部必选步骤已勾选，则自动标记主任务 done。
func ToggleStep(cfg *config.Config, state *State, monthKey, instanceKey, stepID string, now time.Time) (autoCompleted bool, err error) {
	if state == nil {
		return false, fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return false, err
	}

	taskID := extractTaskIDFromInstanceKey(instanceKey)
	task, found := findTaskByID(cfg, taskID)

	var prog *TaskProgress
	if isManualRecurringInstanceKey(instanceKey) {
		var lookupErr error
		prog, lookupErr = lookupManualProgress(state, monthKey, instanceKey)
		if lookupErr != nil {
			return false, lookupErr
		}
	} else {
		monthMap := EnsureMonth(state, monthKey)
		prog = ensureProgress(monthMap, instanceKey)
	}

	// 确定有效步骤列表：manual_recurring 实例（<task_id>@<seq>）永远只使用自身 StepsSnapshot，绝不回退读取实时模板。
	var steps []StepSnapshot
	if isManualRecurringInstanceKey(instanceKey) || (found && task.Schedule.Type == config.ScheduleTypeManualRecurring) || prog.StepsSnapshotted || len(prog.StepsSnapshot) > 0 {
		steps = prog.StepsSnapshot
	} else if found {
		for _, s := range task.Steps {
			steps = append(steps, StepSnapshot{
				ID:       s.ID,
				Text:     s.Text,
				Required: s.IsRequired(),
			})
		}
	}

	// 校验 stepID 是否存在。
	stepExists := false
	for _, s := range steps {
		if s.ID == stepID {
			stepExists = true
			break
		}
	}
	if !stepExists {
		return false, fmt.Errorf("实例 %q 中不存在子步骤 %q", instanceKey, stepID)
	}

	// 切换勾选状态。
	removed := false
	nextDone := make([]string, 0, len(prog.StepsDone)+1)
	for _, id := range prog.StepsDone {
		if id == stepID {
			removed = true
			continue
		}
		nextDone = append(nextDone, id)
	}
	if !removed {
		nextDone = append(nextDone, stepID)
	}
	prog.StepsDone = nextDone

	doneSet := make(map[string]struct{}, len(prog.StepsDone))
	for _, id := range prog.StepsDone {
		doneSet[id] = struct{}{}
	}

	requiredCount := 0
	allRequiredDone := true
	for _, s := range steps {
		if s.Required {
			requiredCount++
			if _, ok := doneSet[s.ID]; !ok {
				allRequiredDone = false
			}
		}
	}

	if prog.Status == StatusDone {
		// 若取消勾选了必选步骤，回退主任务状态。
		if removed && requiredCount > 0 && !allRequiredDone {
			prog.CompletedAt = nil
			if len(prog.StepsDone) > 0 {
				prog.Status = StatusInProgress
			} else {
				prog.Status = StatusPending
			}
		}
	} else {
		if found && task.AutoCompleteOnSteps && requiredCount > 0 && allRequiredDone {
			prog.Status = StatusDone
			prog.Waiting = false
			prog.CompletedAt = stringPtr(now.Format(time.RFC3339))
			prog.SnoozedUntil = nil
			autoCompleted = true
		} else if len(prog.StepsDone) > 0 {
			prog.Status = StatusInProgress
		} else {
			prog.Status = StatusPending
		}
	}

	state.UpdatedAt = now.Format(time.RFC3339)
	syncDependentAfterTaskDueDates(cfg, state, monthKey, now)
	return autoCompleted, nil
}

// ToggleTaskDone 手动完成或撤销完成指定任务实例（撤销时清空 completed_at）。
func ToggleTaskDone(cfg *config.Config, state *State, monthKey, instanceKey string, now time.Time) (done bool, err error) {
	if state == nil {
		return false, fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return false, err
	}

	var prog *TaskProgress
	if isManualRecurringInstanceKey(instanceKey) {
		var lookupErr error
		prog, lookupErr = lookupManualProgress(state, monthKey, instanceKey)
		if lookupErr != nil {
			return false, lookupErr
		}
	} else {
		monthMap := EnsureMonth(state, monthKey)
		prog = ensureProgress(monthMap, instanceKey)
	}

	if prog.Status == StatusDone {
		prog.CompletedAt = nil
		if len(prog.StepsDone) > 0 {
			prog.Status = StatusInProgress
		} else {
			prog.Status = StatusPending
		}
		done = false
	} else {
		prog.Status = StatusDone
		prog.Waiting = false
		prog.CompletedAt = stringPtr(now.Format(time.RFC3339))
		prog.SnoozedUntil = nil
		done = true
	}

	state.UpdatedAt = now.Format(time.RFC3339)
	syncDependentAfterTaskDueDates(cfg, state, monthKey, now)
	return done, nil
}

// SnoozeInstance 为指定任务实例设置推迟提醒截止时刻（now.Add(duration)）。
func SnoozeInstance(state *State, monthKey, instanceKey string, duration time.Duration, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	if duration <= 0 {
		return fmt.Errorf("推迟时长必须大于 0")
	}
	var prog *TaskProgress
	if isManualRecurringInstanceKey(instanceKey) {
		var lookupErr error
		prog, lookupErr = lookupManualProgress(state, monthKey, instanceKey)
		if lookupErr != nil {
			return lookupErr
		}
	} else {
		monthMap := EnsureMonth(state, monthKey)
		prog = ensureProgress(monthMap, instanceKey)
	}
	prog.SnoozedUntil = stringPtr(now.Add(duration).Format(time.RFC3339))
	state.UpdatedAt = now.Format(time.RFC3339)
	return nil
}

// MuteInstanceToday 为指定任务实例设置今日不再提示（写入当日 YYYY-MM-DD，次日自动恢复）。
func MuteInstanceToday(state *State, monthKey, instanceKey string, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	var prog *TaskProgress
	if isManualRecurringInstanceKey(instanceKey) {
		var lookupErr error
		prog, lookupErr = lookupManualProgress(state, monthKey, instanceKey)
		if lookupErr != nil {
			return lookupErr
		}
	} else {
		monthMap := EnsureMonth(state, monthKey)
		prog = ensureProgress(monthMap, instanceKey)
	}
	prog.MutedDate = stringPtr(DateFromTime(now).String())
	state.UpdatedAt = now.Format(time.RFC3339)
	return nil
}

// CreateManualInstance 为 manual_recurring 模板创建新的按序编号执行实例（<task_id>@<N>），
// 并固化当时的标题与 SOP 子步骤快照。
func CreateManualInstance(cfg *config.Config, state *State, monthKey, taskID, note string, now time.Time) (string, error) {
	if state == nil {
		return "", fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return "", err
	}
	task, ok := findTaskByID(cfg, taskID)
	if !ok {
		return "", fmt.Errorf("未找到任务模板 %q", taskID)
	}
	if task.Schedule.Type != config.ScheduleTypeManualRecurring {
		return "", fmt.Errorf("任务 %q 类型为 %q，仅 manual_recurring 支持手动新建实例", taskID, task.Schedule.Type)
	}

	monthMap := EnsureMonth(state, monthKey)
	prefix := taskID + "@"
	maxSeq := 0
	for k := range monthMap {
		if strings.HasPrefix(k, prefix) {
			if seq, err := strconv.Atoi(strings.TrimPrefix(k, prefix)); err == nil && seq > maxSeq {
				maxSeq = seq
			}
		}
	}
	seqKey := monthKey + "|" + taskID
	if state.ManualSeq != nil && state.ManualSeq[seqKey] > maxSeq {
		maxSeq = state.ManualSeq[seqKey]
	}

	nextSeq := maxSeq + 1
	if state.ManualSeq == nil {
		state.ManualSeq = make(map[string]int)
	}
	state.ManualSeq[seqKey] = nextSeq

	nextKey := ManualInstanceKey(taskID, nextSeq)
	snap := make([]StepSnapshot, 0, len(task.Steps))
	for _, s := range task.Steps {
		snap = append(snap, StepSnapshot{
			ID:       s.ID,
			Text:     s.Text,
			Required: s.IsRequired(),
		})
	}

	monthMap[nextKey] = &TaskProgress{
		Status:           StatusInProgress,
		Note:             strings.TrimSpace(note),
		TitleSnapshot:    task.Title,
		StepsSnapshotted: true,
		StepsSnapshot:    snap,
		StepsDone:        make([]string, 0),
	}
	state.UpdatedAt = now.Format(time.RFC3339)
	return nextKey, nil
}

// SetManualInstanceDueDate 为指定 manual_recurring 实例设置或清空预约提醒日（YYYY-MM-DD）。
// 设置或清空时均重置旧的推迟、今日静默与提醒去重字段，确保改期后能按新日期正常提醒。
func SetManualInstanceDueDate(state *State, monthKey, instanceKey, dueDate string, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return err
	}
	if !isManualRecurringInstanceKey(instanceKey) {
		return fmt.Errorf("实例 %q 不是 manual_recurring 实例，不支持设置预约提醒日", instanceKey)
	}
	if state.Months == nil || state.Months[monthKey] == nil || state.Months[monthKey][instanceKey] == nil {
		return fmt.Errorf("月份 %s 中未找到实例 %q", monthKey, instanceKey)
	}

	prog := state.Months[monthKey][instanceKey]
	trimmed := strings.TrimSpace(dueDate)
	if trimmed == "" {
		prog.DueDate = ""
	} else {
		d, err := ParseDate(trimmed)
		if err != nil {
			return err
		}
		prog.DueDate = d.String()
		prog.Waiting = false
	}

	prog.SnoozedUntil = nil
	prog.MutedDate = nil
	prog.LastRemindedDate = ""
	prog.LastRemindedBatch = ""
	state.UpdatedAt = now.Format(time.RFC3339)
	return nil
}

// ToggleManualInstanceWaiting 切换指定 manual_recurring 实例的「等待中」状态。
// 已完成实例或缺失实例均返回明确错误，绝不补建缺失实例。
func ToggleManualInstanceWaiting(state *State, monthKey, instanceKey string, now time.Time) (bool, error) {
	if state == nil {
		return false, fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return false, err
	}
	if !isManualRecurringInstanceKey(instanceKey) {
		return false, fmt.Errorf("实例 %q 不是 manual_recurring 实例，不支持切换等待状态", instanceKey)
	}
	prog, err := lookupManualProgress(state, monthKey, instanceKey)
	if err != nil {
		return false, err
	}
	if prog.Status == StatusDone {
		return false, fmt.Errorf("已完成实例不支持切换等待状态")
	}
	prog.Waiting = !prog.Waiting
	state.UpdatedAt = now.Format(time.RFC3339)
	return prog.Waiting, nil
}

// DeleteManualInstance 删除指定月份中的 manual_recurring 实例。
func DeleteManualInstance(state *State, monthKey, instanceKey string, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(monthKey); err != nil {
		return err
	}
	if !isManualRecurringInstanceKey(instanceKey) {
		return fmt.Errorf("实例 %q 不是 manual_recurring 实例，不支持删除", instanceKey)
	}
	if state.Months == nil || state.Months[monthKey] == nil || state.Months[monthKey][instanceKey] == nil {
		return fmt.Errorf("月份 %s 中未找到实例 %q", monthKey, instanceKey)
	}

	// 删除前将当前序号写入高水位表，兼容存量旧版 data.json（ManualSeq 为空）删除后不复用旧 key。
	if idxAt := strings.IndexByte(instanceKey, '@'); idxAt > 0 {
		taskID := instanceKey[:idxAt]
		if seq, err := strconv.Atoi(instanceKey[idxAt+1:]); err == nil && seq > 0 {
			if state.ManualSeq == nil {
				state.ManualSeq = make(map[string]int)
			}
			seqKey := monthKey + "|" + taskID
			if state.ManualSeq[seqKey] < seq {
				state.ManualSeq[seqKey] = seq
			}
		}
	}

	delete(state.Months[monthKey], instanceKey)
	state.UpdatedAt = now.Format(time.RFC3339)
	return nil
}

// ManualFollowUpDates 计算随来随办快捷预约的候选提醒日（如本月 20 日与次月 20 日）。
// 仅当今天严格早于本月目标日时返回 thisMonth，避免当日或已过目标日误点立刻逾期；nextMonth 始终返回次月夹取日。
func ManualFollowUpDates(today Date, anchorDay int) (thisMonth *Date, nextMonth Date) {
	if anchorDay < 1 {
		anchorDay = 20
	}
	nextY, nextM := NextMonth(today.Year, today.Month)
	nextMonth = ClampDay(nextY, nextM, anchorDay)

	curTarget := ClampDay(today.Year, today.Month, anchorDay)
	if today.Before(curTarget) {
		t := curTarget
		thisMonth = &t
	}
	return thisMonth, nextMonth
}

// AddManualTodo 新增一条手动临时待办。
func AddManualTodo(state *State, title string, dueDate *string, now time.Time) (*ManualTodo, error) {
	if state == nil {
		return nil, fmt.Errorf("运行态 state 不能为空")
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return nil, fmt.Errorf("临时待办标题不能为空")
	}

	var duePtr *string
	if dueDate != nil && strings.TrimSpace(*dueDate) != "" {
		d, err := ParseDate(strings.TrimSpace(*dueDate))
		if err != nil {
			return nil, err
		}
		duePtr = stringPtr(d.String())
	}

	maxOrder := 0
	for _, td := range state.ManualTodos {
		if td.Order > maxOrder {
			maxOrder = td.Order
		}
	}

	todo := &ManualTodo{
		ID:        generateTodoID(state, now),
		Title:     trimmed,
		DueDate:   duePtr,
		Done:      false,
		Order:     maxOrder + 1,
		CreatedAt: now.Format(time.RFC3339),
	}
	state.ManualTodos = append(state.ManualTodos, todo)
	state.UpdatedAt = now.Format(time.RFC3339)
	return todo, nil
}

// ToggleManualTodo 切换手动临时待办的完成状态。
func ToggleManualTodo(state *State, todoID string, now time.Time) (bool, error) {
	if state == nil {
		return false, fmt.Errorf("运行态 state 不能为空")
	}
	for _, td := range state.ManualTodos {
		if td.ID == todoID {
			td.Done = !td.Done
			if td.Done {
				td.Waiting = false
				td.CompletedAt = stringPtr(now.Format(time.RFC3339))
			} else {
				td.CompletedAt = nil
			}
			state.UpdatedAt = now.Format(time.RFC3339)
			return td.Done, nil
		}
	}
	return false, fmt.Errorf("未找到临时待办 %q", todoID)
}

// ToggleManualTodoWaiting 切换手动临时待办的「等待中」状态。
func ToggleManualTodoWaiting(state *State, todoID string, now time.Time) (bool, error) {
	if state == nil {
		return false, fmt.Errorf("运行态 state 不能为空")
	}
	for _, td := range state.ManualTodos {
		if td.ID == todoID {
			if td.Done {
				return false, fmt.Errorf("已完成待办不支持切换等待状态")
			}
			td.Waiting = !td.Waiting
			state.UpdatedAt = now.Format(time.RFC3339)
			return td.Waiting, nil
		}
	}
	return false, fmt.Errorf("未找到临时待办 %q", todoID)
}

// PinManualTodo 将指定临时待办置顶并重排稳定 Order。
func PinManualTodo(state *State, todoID string, now time.Time) error {
	return MoveManualTodo(state, todoID, 0, now)
}

// MoveManualTodo 将指定临时待办移动到目标下标并重排全部待办的连续稳定 Order（1..N）。
func MoveManualTodo(state *State, todoID string, targetIndex int, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	ordered := sortedManualTodos(state.ManualTodos)
	curIdx := -1
	for i, td := range ordered {
		if td.ID == todoID {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		return fmt.Errorf("未找到临时待办 %q", todoID)
	}

	if targetIndex < 0 {
		targetIndex = 0
	}
	if targetIndex >= len(ordered) {
		targetIndex = len(ordered) - 1
	}

	item := ordered[curIdx]
	ordered = append(ordered[:curIdx], ordered[curIdx+1:]...)
	reordered := make([]*ManualTodo, 0, len(ordered)+1)
	reordered = append(reordered, ordered[:targetIndex]...)
	reordered = append(reordered, item)
	reordered = append(reordered, ordered[targetIndex:]...)

	for i, td := range reordered {
		td.Order = i + 1
	}
	state.ManualTodos = reordered
	state.UpdatedAt = now.Format(time.RFC3339)
	return nil
}

// DeleteManualTodo 删除指定 ID 的临时待办。
func DeleteManualTodo(state *State, todoID string, now time.Time) error {
	if state == nil {
		return fmt.Errorf("运行态 state 不能为空")
	}
	for i, td := range state.ManualTodos {
		if td.ID == todoID {
			state.ManualTodos = append(state.ManualTodos[:i], state.ManualTodos[i+1:]...)
			state.UpdatedAt = now.Format(time.RFC3339)
			return nil
		}
	}
	return fmt.Errorf("未找到临时待办 %q", todoID)
}

// TransferUnfinishedToTodo 将上月未清零周期实例一键转为本月临时待办。
// 按 from_month + from_key 防重：若已存在则直接返回已有待办且 alreadyExists=true；
// 首次转入时同时在源月份 TaskProgress.TransferredToTodoID 写入目标 ID，停止源实例后续提醒。
func TransferUnfinishedToTodo(state *State, fromMonth, fromKey, title string, now time.Time) (todo *ManualTodo, alreadyExists bool, err error) {
	if state == nil {
		return nil, false, fmt.Errorf("运行态 state 不能为空")
	}
	if _, _, err := ParseMonthKey(fromMonth); err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(fromKey) == "" {
		return nil, false, fmt.Errorf("from_key 不能为空")
	}

	srcMonthMap := EnsureMonth(state, fromMonth)
	srcProg := ensureProgress(srcMonthMap, fromKey)

	// 1. 按 from_month + from_key 查重。
	for _, existing := range state.ManualTodos {
		if derefString(existing.FromMonth) == fromMonth && derefString(existing.FromKey) == fromKey {
			srcProg.TransferredToTodoID = existing.ID
			return existing, true, nil
		}
	}

	// 2. 若源记录已标记转入且对应待办仍在列表，同样防重。
	if srcProg.TransferredToTodoID != "" {
		for _, existing := range state.ManualTodos {
			if existing.ID == srcProg.TransferredToTodoID {
				return existing, true, nil
			}
		}
	}

	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return nil, false, fmt.Errorf("转入待办标题不能为空")
	}

	maxOrder := 0
	for _, td := range state.ManualTodos {
		if td.Order > maxOrder {
			maxOrder = td.Order
		}
	}

	newTodo := &ManualTodo{
		ID:        generateTodoID(state, now),
		Title:     trimmed,
		Done:      false,
		Order:     maxOrder + 1,
		CreatedAt: now.Format(time.RFC3339),
		FromMonth: stringPtr(fromMonth),
		FromKey:   stringPtr(fromKey),
	}
	state.ManualTodos = append(state.ManualTodos, newTodo)
	srcProg.TransferredToTodoID = newTodo.ID
	state.UpdatedAt = now.Format(time.RFC3339)
	return newTodo, false, nil
}

// syncDependentAfterTaskDueDates 在前置任务状态变更后，为同月未完成的 after_task 后继同步固化或清理 DueDate。
func syncDependentAfterTaskDueDates(cfg *config.Config, state *State, monthKey string, now time.Time) {
	if cfg == nil || state == nil {
		return
	}
	year, month, err := ParseMonthKey(monthKey)
	if err != nil {
		return
	}
	eval := NewRuleEvaluator(cfg)
	res := eval.evaluateMonth(year, month, now, state)
	monthMap := EnsureMonth(state, monthKey)

	for _, ev := range res.instances {
		if ev.item.ScheduleType != config.ScheduleTypeAfterTask {
			continue
		}
		if ev.item.Status == StatusDone {
			continue
		}
		if ev.depActivated && ev.item.ScheduledDate != nil {
			prog := ensureProgress(monthMap, ev.item.InstanceKey)
			if ev.item.WindowEnd != nil {
				prog.DueDate = ev.item.WindowEnd.String()
			} else {
				prog.DueDate = ev.item.ScheduledDate.String()
			}
		} else if prog, ok := monthMap[ev.item.InstanceKey]; ok && prog != nil {
			prog.DueDate = ""
		}
	}
}

func lookupManualProgress(state *State, monthKey, instanceKey string) (*TaskProgress, error) {
	if state == nil || state.Months == nil || state.Months[monthKey] == nil || state.Months[monthKey][instanceKey] == nil {
		return nil, fmt.Errorf("月份 %s 中未找到随来随办实例 %q", monthKey, instanceKey)
	}
	prog := state.Months[monthKey][instanceKey]
	if prog.StepsDone == nil {
		prog.StepsDone = make([]string, 0)
	}
	return prog, nil
}

func ensureProgress(monthMap map[string]*TaskProgress, instanceKey string) *TaskProgress {
	prog, ok := monthMap[instanceKey]
	if !ok || prog == nil {
		prog = &TaskProgress{
			Status:    StatusPending,
			StepsDone: make([]string, 0),
		}
		monthMap[instanceKey] = prog
	}
	if prog.StepsDone == nil {
		prog.StepsDone = make([]string, 0)
	}
	return prog
}

func extractTaskIDFromInstanceKey(instanceKey string) string {
	if idx := strings.IndexAny(instanceKey, "#@"); idx >= 0 {
		return instanceKey[:idx]
	}
	return instanceKey
}

func isManualRecurringInstanceKey(instanceKey string) bool {
	idx := strings.IndexByte(instanceKey, '@')
	if idx <= 0 || idx == len(instanceKey)-1 {
		return false
	}
	seq, err := strconv.Atoi(instanceKey[idx+1:])
	return err == nil && seq > 0
}

func findTaskByID(cfg *config.Config, taskID string) (config.Task, bool) {
	if cfg == nil {
		return config.Task{}, false
	}
	for _, t := range cfg.Tasks {
		if t.ID == taskID {
			return t, true
		}
	}
	return config.Task{}, false
}

func generateTodoID(state *State, now time.Time) string {
	datePart := DateFromTime(now).Format("20060102")
	prefix := "todo_" + datePart + "_"
	existing := make(map[string]struct{}, len(state.ManualTodos))
	for _, td := range state.ManualTodos {
		existing[td.ID] = struct{}{}
	}
	for seq := 1; ; seq++ {
		cand := fmt.Sprintf("%s%02d", prefix, seq)
		if _, dup := existing[cand]; !dup {
			return cand
		}
	}
}
