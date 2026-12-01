package core

import (
	"time"

	"workpin/internal/config"
)

// ReminderItem 表示一条应当触发提醒的条目（周期任务或到期临时待办）。
type ReminderItem struct {
	Kind          string
	MonthKey      string
	SourceMonth   string
	InstanceKey   string
	TaskID        string
	TodoID        string
	Title         string
	StrongRemind  bool
	IsOverdue     bool
	IsSnoozeDue   bool
	ScheduledDate *Date
	RemindAt      time.Time
}

// ReminderPlanner 负责定时提醒与开机/休眠唤醒补提醒的纯函数规划。
type ReminderPlanner struct{}

// NewReminderPlanner 构造提醒规划器。
func NewReminderPlanner() *ReminderPlanner {
	return &ReminderPlanner{}
}

// EvaluateTick 计算当前时刻 now 新到点（或推迟到期）且未完成、未转入、未静默、今日尚未提醒过的条目。
func (p *ReminderPlanner) EvaluateTick(cfg *config.Config, state *State, now time.Time) []ReminderItem {
	if cfg == nil {
		return nil
	}
	return p.collectDueReminders(cfg, state, now, "", false)
}

// EvaluateMissed 在启动或休眠唤醒时汇总本月（含跨月落入当前月的 after_task）所有应已触发但未闭环的条目。
// 通过 LastRemindedDate 与 LastRemindedBatch 去重，避免连续唤醒与定时检查重复弹窗。
func (p *ReminderPlanner) EvaluateMissed(cfg *config.Config, state *State, now time.Time, batchID string) []ReminderItem {
	if cfg == nil || !cfg.Settings.StartupMissedReminder {
		return nil
	}
	return p.collectDueReminders(cfg, state, now, batchID, true)
}

// MarkReminded 将已提醒条目的回执写入 state，防止同日或同批次重复触发，并清理已到期的推迟状态。
func (p *ReminderPlanner) MarkReminded(state *State, items []ReminderItem, now time.Time, batchID string) {
	if state == nil || len(items) == 0 {
		return
	}
	todayStr := DateFromTime(now).String()

	for _, it := range items {
		if it.Kind == ItemKindTodo {
			for _, td := range state.ManualTodos {
				if td.ID == it.TodoID {
					td.LastRemindedDate = todayStr
					if batchID != "" {
						td.LastRemindedBatch = batchID
					}
					break
				}
			}
			continue
		}
		if it.Kind != ItemKindTask {
			continue
		}
		targetMonth := it.MonthKey
		if it.SourceMonth != "" {
			targetMonth = it.SourceMonth
		}
		monthMap := EnsureMonth(state, targetMonth)
		prog := ensureProgress(monthMap, it.InstanceKey)
		prog.LastRemindedDate = todayStr
		if batchID != "" {
			prog.LastRemindedBatch = batchID
		}
		if prog.SnoozedUntil != nil {
			if su, err := time.Parse(time.RFC3339, *prog.SnoozedUntil); err == nil && !now.Before(su) {
				prog.SnoozedUntil = nil
			}
		}
	}
	state.UpdatedAt = now.Format(time.RFC3339)
}

func (p *ReminderPlanner) collectDueReminders(cfg *config.Config, state *State, now time.Time, batchID string, isMissed bool) []ReminderItem {
	eval := NewRuleEvaluator(cfg)
	view := eval.Evaluate(now, state)
	today := DateFromTime(now)
	todayStr := today.String()

	// 收集所有可能需要提醒的周期任务候选（TodayFocus 与 InProgress 中的窗口/已激活项）。
	candidates := make([]TaskItemView, 0, len(view.TodayFocus)+len(view.InProgress))
	candidates = append(candidates, view.TodayFocus...)
	candidates = append(candidates, view.InProgress...)

	var result []ReminderItem
	for _, item := range candidates {
		if item.Kind == ItemKindTodo {
			// 查找对应 ManualTodo 检查同日/同批防重。
			var td *ManualTodo
			if state != nil {
				for _, cand := range state.ManualTodos {
					if cand.ID == item.TodoID {
						td = cand
						break
					}
				}
			}
			if td != nil {
				if batchID != "" && td.LastRemindedBatch == batchID {
					continue
				}
				if td.LastRemindedDate == todayStr {
					continue
				}
			}

			// 临时待办在到点（默认提醒时刻）后或已逾期（补提醒）提示。
			remindAt, err := today.AtTime(cfg.Settings.DefaultRemindTime, now.Location())
			if err != nil {
				continue
			}
			if (isMissed && item.IsOverdue) || !now.Before(remindAt) {
				result = append(result, ReminderItem{
					Kind:          ItemKindTodo,
					MonthKey:      item.MonthKey,
					InstanceKey:   item.InstanceKey,
					TodoID:        item.TodoID,
					Title:         item.Title,
					StrongRemind:  false,
					IsOverdue:     item.IsOverdue,
					ScheduledDate: item.ScheduledDate,
					RemindAt:      remindAt,
				})
			}
			continue
		}

		// 周期任务实例：忽略已完成、已转入、无触发日，以及未设预约提醒日的 manual_recurring 实例。
		if item.Status == StatusDone || item.TransferredToTodoID != "" || item.NoTriggerThisMonth {
			continue
		}
		if item.ScheduleType == config.ScheduleTypeManualRecurring && item.Waiting {
			continue
		}
		if item.ScheduleType == config.ScheduleTypeManualRecurring && item.ScheduledDate == nil {
			continue
		}
		if item.ScheduleType == config.ScheduleTypeManualRecurring && item.ScheduledDate != nil && item.ScheduledDate.After(today) {
			continue
		}

		progMonth := item.MonthKey
		if item.SourceMonth != "" {
			progMonth = item.SourceMonth
		}
		var prog *TaskProgress
		if state != nil && state.Months != nil && state.Months[progMonth] != nil {
			prog = state.Months[progMonth][item.InstanceKey]
		}

		// 今日静默检查。
		if prog != nil && prog.MutedDate != nil && *prog.MutedDate == todayStr {
			continue
		}

		// 推迟状态优先检查：未完成、未转入、未今日静默且存在有效 SnoozedUntil 时，
		// 未到期直接跳过；已到期直接以 snoozeAt 放行，不受 daily_remind: false 或早先 LastRemindedDate 阻挡。
		if prog != nil && prog.SnoozedUntil != nil && *prog.SnoozedUntil != "" {
			if su, err := time.Parse(time.RFC3339, *prog.SnoozedUntil); err == nil {
				if now.Before(su) {
					continue
				}
				result = append(result, ReminderItem{
					Kind:          ItemKindTask,
					MonthKey:      item.MonthKey,
					SourceMonth:   item.SourceMonth,
					InstanceKey:   item.InstanceKey,
					TaskID:        item.TaskID,
					Title:         FormatTaskDisplayTitle(item.Title, item.Note),
					StrongRemind:  item.StrongRemind,
					IsOverdue:     item.IsOverdue,
					IsSnoozeDue:   true,
					ScheduledDate: item.ScheduledDate,
					RemindAt:      su,
				})
				continue
			}
		}

		// 同批次防重。
		if batchID != "" && prog != nil && prog.LastRemindedBatch == batchID {
			continue
		}

		// 同日去重。
		if prog != nil && prog.LastRemindedDate == todayStr {
			continue
		}

		// 计算该任务实例本次应触发的提醒时刻。
		remindAt, shouldCheck := resolveInstanceRemindAt(item, prog, today, now.Location(), isMissed)
		if !shouldCheck {
			continue
		}

		if !now.Before(remindAt) {
			result = append(result, ReminderItem{
				Kind:          ItemKindTask,
				MonthKey:      item.MonthKey,
				SourceMonth:   item.SourceMonth,
				InstanceKey:   item.InstanceKey,
				TaskID:        item.TaskID,
				Title:         FormatTaskDisplayTitle(item.Title, item.Note),
				StrongRemind:  item.StrongRemind,
				IsOverdue:     item.IsOverdue,
				IsSnoozeDue:   false,
				ScheduledDate: item.ScheduledDate,
				RemindAt:      remindAt,
			})
		}
	}

	return result
}

func resolveInstanceRemindAt(item TaskItemView, prog *TaskProgress, today Date, loc *time.Location, isMissed bool) (time.Time, bool) {
	lastRemindedDate := ""
	if prog != nil {
		lastRemindedDate = prog.LastRemindedDate
	}

	switch item.ScheduleType {
	case config.ScheduleTypeWindow:
		if item.IsOverdue {
			if isMissed {
				// 逾期任务在补提醒中始终属于应已触发。
				return today.LocalMidnight(loc), true
			}
			rt, err := today.AtTime(item.RemindTime, loc)
			return rt, err == nil
		}
		if item.IsInWindow {
			if item.DailyRemind {
				if isMissed && item.WindowStart != nil && today.After(*item.WindowStart) {
					yesterday := today.AddDays(-1)
					if !yesterday.Before(*item.WindowStart) && lastRemindedDate < yesterday.String() {
						rt, err := yesterday.AtTime(item.RemindTime, loc)
						return rt, err == nil
					}
				}
				rt, err := today.AtTime(item.RemindTime, loc)
				return rt, err == nil
			}
			if item.WindowStart != nil && lastRemindedDate == "" {
				if today.Equal(*item.WindowStart) {
					rt, err := item.WindowStart.AtTime(item.RemindTime, loc)
					return rt, err == nil
				}
				if isMissed && today.After(*item.WindowStart) {
					rt, err := item.WindowStart.AtTime(item.RemindTime, loc)
					return rt, err == nil
				}
			}
			return time.Time{}, false
		}
		return time.Time{}, false

	case config.ScheduleTypeFixedDays, config.ScheduleTypeNthWorkday, config.ScheduleTypeAfterTask, config.ScheduleTypeManualRecurring:
		if item.ScheduleType == config.ScheduleTypeAfterTask && item.WindowStart != nil && item.WindowEnd != nil {
			if today.Before(*item.WindowStart) {
				return time.Time{}, false
			}
			if item.IsOverdue {
				if isMissed {
					return today.LocalMidnight(loc), true
				}
				rt, err := today.AtTime(item.RemindTime, loc)
				return rt, err == nil
			}
			if item.IsInWindow {
				if today.Equal(*item.WindowStart) {
					if item.DailyRemind || lastRemindedDate == "" {
						if item.RemindAt != nil {
							return *item.RemindAt, true
						}
						rt, err := today.AtTime(item.RemindTime, loc)
						return rt, err == nil
					}
					return time.Time{}, false
				}
				if today.After(*item.WindowStart) {
					if item.DailyRemind {
						if isMissed {
							yesterday := today.AddDays(-1)
							if !yesterday.Before(*item.WindowStart) && lastRemindedDate < yesterday.String() {
								rt, err := yesterday.AtTime(item.RemindTime, loc)
								return rt, err == nil
							}
						}
						rt, err := today.AtTime(item.RemindTime, loc)
						return rt, err == nil
					}
					if lastRemindedDate == "" && isMissed {
						rt, err := item.WindowStart.AtTime(item.RemindTime, loc)
						return rt, err == nil
					}
				}
			}
			return time.Time{}, false
		}
		if item.ScheduledDate == nil {
			return time.Time{}, false
		}
		if item.ScheduledDate.After(today) {
			return time.Time{}, false
		}
		if item.ScheduledDate.Before(today) {
			// 已逾期。
			if isMissed {
				// 补提醒场景下，过去日期已触发。
				if item.RemindAt != nil {
					return *item.RemindAt, true
				}
				return item.ScheduledDate.LocalMidnight(loc), true
			}
			// 常规按日检查：在今日 remind_time 再次提示一次。
			rt, err := today.AtTime(item.RemindTime, loc)
			return rt, err == nil
		}
		// ScheduledDate == today：使用求值得到的精确 RemindAt（已包含 after_task offset=0 取 max 逻辑）。
		if item.RemindAt != nil {
			return *item.RemindAt, true
		}
		rt, err := today.AtTime(item.RemindTime, loc)
		return rt, err == nil

	default:
		return time.Time{}, false
	}
}
