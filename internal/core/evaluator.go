package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"workpin/internal/config"
)

const (
	ItemKindTask = "task"
	ItemKindTodo = "todo"
)

// MonthView 是 RuleEvaluator 针对指定时刻 now 输出的确定性渲染快照。
type MonthView struct {
	MonthKey            string               `json:"month_key"`
	Today               Date                 `json:"today"`
	TodayWorkdayIndex   int                  `json:"today_workday_index"`
	IsTodayWorkday      bool                 `json:"is_today_workday"`
	MissingHolidayYears []int                `json:"missing_holiday_years,omitempty"`
	Warnings            []string             `json:"warnings,omitempty"`
	TodayFocus          []TaskItemView       `json:"today_focus"`
	InProgress          []TaskItemView       `json:"in_progress"`
	ManualTodos         []ManualTodoView     `json:"manual_todos"`
	WaitingDeps         []TaskItemView       `json:"waiting_deps"`
	Upcoming            []TaskItemView       `json:"upcoming"`
	Completed           []TaskItemView       `json:"completed"`
	Templates           []TemplateView       `json:"templates"`
	PrevMonthUnfinished []PrevUnfinishedItem `json:"prev_month_unfinished"`
}

// TaskItemView 表示视图中的单条周期任务实例（或纳入 TodayFocus 的到期临时待办）。
type TaskItemView struct {
	Kind                string     `json:"kind"`
	MonthKey            string     `json:"month_key"`
	SourceMonth         string     `json:"source_month,omitempty"`
	IsCrossMonth        bool       `json:"is_cross_month,omitempty"`
	InstanceKey         string     `json:"instance_key"`
	TaskID              string     `json:"task_id,omitempty"`
	TodoID              string     `json:"todo_id,omitempty"`
	Title               string     `json:"title"`
	Category            string     `json:"category,omitempty"`
	Priority            string     `json:"priority,omitempty"`
	ScheduleType        string     `json:"schedule_type,omitempty"`
	Status              string     `json:"status"`
	Waiting             bool       `json:"waiting,omitempty"`
	Note                string     `json:"note,omitempty"`
	Hint                string     `json:"hint,omitempty"`
	RemindTime          string     `json:"remind_time,omitempty"`
	StrongRemind        bool       `json:"strong_remind,omitempty"`
	AutoCompleteOnSteps bool       `json:"auto_complete_on_steps,omitempty"`
	DailyRemind         bool       `json:"daily_remind,omitempty"`
	ScheduledDate       *Date      `json:"scheduled_date,omitempty"`
	WindowStart         *Date      `json:"window_start,omitempty"`
	WindowEnd           *Date      `json:"window_end,omitempty"`
	RemindAt            *time.Time `json:"remind_at,omitempty"`
	IsDueToday          bool       `json:"is_due_today,omitempty"`
	IsOverdue           bool       `json:"is_overdue,omitempty"`
	IsInWindow          bool       `json:"is_in_window,omitempty"`
	CanPreComplete      bool       `json:"can_pre_complete,omitempty"`
	NoTriggerThisMonth  bool       `json:"no_trigger_this_month,omitempty"`
	NoTriggerReason     string     `json:"no_trigger_reason,omitempty"`
	WaitingReason       string     `json:"waiting_reason,omitempty"`
	CompletedAt         *string    `json:"completed_at,omitempty"`
	SnoozedUntil        *string    `json:"snoozed_until,omitempty"`
	MutedDate           *string    `json:"muted_date,omitempty"`
	TransferredToTodoID string     `json:"transferred_to_todo_id,omitempty"`
	Steps               []StepView `json:"steps,omitempty"`
	Paths               []PathView `json:"paths,omitempty"`
}

// StepView 表示展开后的 SOP 子步骤渲染态。
type StepView struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
	Done     bool   `json:"done"`
}

// PathView 表示已按实例年月展开的快捷路径项。
type PathView struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// TemplateView 表示已启用的 manual_recurring 模板入口。
type TemplateView struct {
	TaskID              string     `json:"task_id"`
	Title               string     `json:"title"`
	Category            string     `json:"category,omitempty"`
	Priority            string     `json:"priority,omitempty"`
	Hint                string     `json:"hint,omitempty"`
	AutoCompleteOnSteps bool       `json:"auto_complete_on_steps,omitempty"`
	Steps               []StepView `json:"steps,omitempty"`
	Paths               []PathView `json:"paths,omitempty"`
}

// ManualTodoView 表示排序后的手动临时待办视图项。
type ManualTodoView struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	DueDate     *string `json:"due_date,omitempty"`
	Done        bool    `json:"done"`
	Waiting     bool    `json:"waiting,omitempty"`
	Order       int     `json:"order"`
	CreatedAt   string  `json:"created_at"`
	CompletedAt *string `json:"completed_at,omitempty"`
	FromMonth   *string `json:"from_month,omitempty"`
	FromKey     *string `json:"from_key,omitempty"`
	IsDueToday  bool    `json:"is_due_today,omitempty"`
	IsOverdue   bool    `json:"is_overdue,omitempty"`
}

// PrevUnfinishedItem 表示上月未清零且尚未转入本月待办的周期实例。
type PrevUnfinishedItem struct {
	FromMonth     string `json:"from_month"`
	FromKey       string `json:"from_key"`
	TaskID        string `json:"task_id"`
	Title         string `json:"title"`
	Note          string `json:"note,omitempty"`
	ScheduledDate *Date  `json:"scheduled_date,omitempty"`
	DueDate       *Date  `json:"due_date,omitempty"`
	IsOverdue     bool   `json:"is_overdue,omitempty"`
	OverdueReason string `json:"overdue_reason,omitempty"`
	ScheduleType  string `json:"schedule_type"`
}

// RuleEvaluator 负责 5 类周期规则的确定性求值与视图分组。
type RuleEvaluator struct {
	cfg *config.Config
	cal *HolidayCalendar
}

// NewRuleEvaluator 根据配置构造规则求值器。
func NewRuleEvaluator(cfg *config.Config) *RuleEvaluator {
	var holidays map[string]config.YearHolidays
	if cfg != nil {
		holidays = cfg.Holidays
	}
	return &RuleEvaluator{
		cfg: cfg,
		cal: NewHolidayCalendar(holidays),
	}
}

// Calendar 返回内部使用的 HolidayCalendar。
func (e *RuleEvaluator) Calendar() *HolidayCalendar {
	return e.cal
}

type evaluatedInstance struct {
	item           TaskItemView
	depActivated   bool
	depWaiting     bool
	depCompletedAt time.Time
	taskIndex      int
}

type monthEvalResult struct {
	monthKey  string
	year      int
	month     time.Month
	instances []evaluatedInstance
	warnings  []string
}

// Evaluate 对指定时刻 now 与运行态 state 执行确定性求值，输出完整 MonthView。
func (e *RuleEvaluator) Evaluate(now time.Time, state *State) *MonthView {
	today := DateFromTime(now)
	curMonthKey := today.MonthKey()

	view := &MonthView{
		MonthKey:            curMonthKey,
		Today:               today,
		TodayWorkdayIndex:   e.cal.WorkdayIndex(today),
		IsTodayWorkday:      e.cal.IsWorkday(today),
		TodayFocus:          make([]TaskItemView, 0),
		InProgress:          make([]TaskItemView, 0),
		ManualTodos:         make([]ManualTodoView, 0),
		WaitingDeps:         make([]TaskItemView, 0),
		Upcoming:            make([]TaskItemView, 0),
		Completed:           make([]TaskItemView, 0),
		Templates:           make([]TemplateView, 0),
		PrevMonthUnfinished: make([]PrevUnfinishedItem, 0),
	}

	if e.cfg == nil {
		return view
	}

	// 检查缺失年份节假日表告警。
	missing := e.cal.MissingYears(today.Year)
	if len(missing) > 0 {
		view.MissingHolidayYears = missing
		for _, y := range missing {
			view.Warnings = append(view.Warnings, fmt.Sprintf("未配置 %d 年节假日表，当前按周一至周五为工作日兜底", y))
		}
	}

	// 1. 求值当前月份全部周期任务实例。
	curRes := e.evaluateMonth(today.Year, today.Month, now, state)
	view.Warnings = appendUniqueStrings(view.Warnings, curRes.warnings...)

	for _, ev := range curRes.instances {
		classifyInstanceIntoView(view, ev, today)
	}

	// 2. 构建 manual_recurring 启用模板列表。
	for _, task := range e.cfg.Tasks {
		if task.Schedule.Type == config.ScheduleTypeManualRecurring && task.IsEnabled() {
			view.Templates = append(view.Templates, TemplateView{
				TaskID:              task.ID,
				Title:               task.Title,
				Category:            task.Category,
				Priority:            task.EffectivePriority(),
				Hint:                task.Hint,
				AutoCompleteOnSteps: task.AutoCompleteOnSteps,
				Steps:               buildStepViews(task.Steps, nil, nil),
				Paths:               expandPaths(task.Paths, today.Year, today.Month),
			})
		}
	}

	// 3. 处理历史归档月份数据：
	//    (a) 按月份升序扫描所有早于当前月的历史月份，将跨月/跨多月且触发日落入当前月或已逾期的 after_task 投影到当前视图；
	//    (b) 收集上月（prevMonth）未清零且未转入的周期任务项，并为已过截止日/窗口结束日的项打上逾期标记。
	prevY, prevM := PrevMonth(today.Year, today.Month)
	prevMonthKey := FormatMonthKey(prevY, prevM)
	if state != nil && state.Months != nil {
		histMonths := make([]string, 0, len(state.Months))
		for mk := range state.Months {
			if mk < curMonthKey {
				if _, _, err := ParseMonthKey(mk); err == nil {
					histMonths = append(histMonths, mk)
				}
			}
		}
		sort.Strings(histMonths)

		for _, histMonthKey := range histMonths {
			histY, histM, err := ParseMonthKey(histMonthKey)
			if err != nil {
				continue
			}
			histRes := e.evaluateMonth(histY, histM, now, state)
			for _, ev := range histRes.instances {
				it := ev.item
				if it.ScheduleType == config.ScheduleTypeManualRecurring {
					if it.TransferredToTodoID != "" {
						continue
					}
					if it.Status == StatusDone {
						if completedInMonth(it.CompletedAt, curMonthKey) {
							crossItem := it
							crossItem.SourceMonth = histMonthKey
							crossItem.IsCrossMonth = true
							view.Completed = append(view.Completed, crossItem)
						}
						continue
					}
					// 未完成的 manual_recurring 实例跨月自动延续，保留完整步骤快照与原月份键，不再落入 PrevMonthUnfinished。
					crossItem := it
					crossItem.SourceMonth = histMonthKey
					crossItem.IsCrossMonth = true
					classifyInstanceIntoView(view, evaluatedInstance{
						item:      crossItem,
						taskIndex: ev.taskIndex,
					}, today)
					continue
				}
				if it.Status == StatusDone || it.TransferredToTodoID != "" {
					continue
				}

				// 仅当 dueMonth > sourceMonth（真正因 offset_workdays > 0 跨出原月）才属于跨月延迟后继；
				// 原月到期的 after_task（dueMonth == sourceMonth）按普通历史实例处理。
				if it.ScheduleType == config.ScheduleTypeAfterTask && ev.depActivated && it.ScheduledDate != nil {
					dueDate := it.ScheduledDate
					if it.WindowEnd != nil {
						dueDate = it.WindowEnd
					}
					dueMonth := dueDate.MonthKey()
					if dueMonth > histMonthKey {
						if dueMonth > curMonthKey {
							// 尚未到期：当前月静默，既不投影进当前视图，也不误入 PrevMonthUnfinished。
							continue
						}
						if dueMonth == curMonthKey {
							crossItem := it
							crossItem.SourceMonth = histMonthKey
							crossItem.IsCrossMonth = true
							if crossItem.WindowStart != nil && crossItem.WindowEnd != nil {
								if today.Before(*crossItem.WindowStart) {
									crossItem.IsInWindow = false
									crossItem.IsOverdue = false
									crossItem.IsDueToday = false
									view.InProgress = append(view.InProgress, crossItem)
								} else if !today.After(*crossItem.WindowEnd) {
									crossItem.IsInWindow = true
									crossItem.IsOverdue = false
									crossItem.IsDueToday = crossItem.DailyRemind
									view.InProgress = append(view.InProgress, crossItem)
								} else {
									crossItem.IsInWindow = false
									crossItem.IsOverdue = true
									crossItem.IsDueToday = false
									view.TodayFocus = append(view.TodayFocus, crossItem)
								}
							} else if crossItem.ScheduledDate.Before(today) {
								crossItem.IsOverdue = true
								crossItem.IsDueToday = false
								view.TodayFocus = append(view.TodayFocus, crossItem)
							} else if crossItem.ScheduledDate.Equal(today) {
								crossItem.IsDueToday = true
								crossItem.IsOverdue = false
								view.TodayFocus = append(view.TodayFocus, crossItem)
							} else {
								crossItem.IsDueToday = false
								crossItem.IsOverdue = false
								view.InProgress = append(view.InProgress, crossItem)
							}
							continue
						}
						if dueMonth == prevMonthKey {
							view.PrevMonthUnfinished = append(view.PrevMonthUnfinished, PrevUnfinishedItem{
								FromMonth:     histMonthKey,
								FromKey:       it.InstanceKey,
								TaskID:        it.TaskID,
								Title:         it.Title,
								Note:          it.Note,
								ScheduledDate: it.ScheduledDate,
								DueDate:       dueDate,
								IsOverdue:     true,
								OverdueReason: fmt.Sprintf("已过截止日 %s", dueDate.String()),
								ScheduleType:  it.ScheduleType,
							})
							continue
						}
						// dueMonth < prevMonthKey：更早历史归档，不再投影也不再反复补提醒。
						continue
					}
				}

				// 仅收集上月（prevMonthKey）应已触发但未闭环的项进入 PrevMonthUnfinished。
				if histMonthKey != prevMonthKey {
					continue
				}
				if it.NoTriggerThisMonth || ev.depWaiting {
					continue
				}
				if it.ScheduleType == config.ScheduleTypeAfterTask && it.ScheduledDate != nil && it.ScheduledDate.After(today) {
					continue
				}

				dueDate := it.ScheduledDate
				if it.WindowEnd != nil {
					dueDate = it.WindowEnd
				}
				isOverdue := false
				overdueReason := ""
				if dueDate != nil && dueDate.Before(today) {
					isOverdue = true
					overdueReason = fmt.Sprintf("已过截止日 %s", dueDate.String())
				}

				view.PrevMonthUnfinished = append(view.PrevMonthUnfinished, PrevUnfinishedItem{
					FromMonth:     prevMonthKey,
					FromKey:       it.InstanceKey,
					TaskID:        it.TaskID,
					Title:         it.Title,
					Note:          it.Note,
					ScheduledDate: it.ScheduledDate,
					DueDate:       dueDate,
					IsOverdue:     isOverdue,
					OverdueReason: overdueReason,
					ScheduleType:  it.ScheduleType,
				})
			}
		}
	}

	// 4. 排序手动临时待办，并将未完成且今日到期/逾期的临时待办同步纳入 TodayFocus。
	if state != nil && len(state.ManualTodos) > 0 {
		todos := sortedManualTodos(state.ManualTodos)
		for _, td := range todos {
			mv := ManualTodoView{
				ID:          td.ID,
				Title:       td.Title,
				DueDate:     td.DueDate,
				Done:        td.Done,
				Waiting:     td.Waiting,
				Order:       td.Order,
				CreatedAt:   td.CreatedAt,
				CompletedAt: td.CompletedAt,
				FromMonth:   td.FromMonth,
				FromKey:     td.FromKey,
			}

			var dueDatePtr *Date
			if td.DueDate != nil && *td.DueDate != "" {
				if d, err := ParseDate(*td.DueDate); err == nil {
					dueDatePtr = &d
					if !td.Done {
						if d.Before(today) {
							mv.IsOverdue = true
						} else if d.Equal(today) {
							mv.IsDueToday = true
						}
					}
				}
			}

			view.ManualTodos = append(view.ManualTodos, mv)

			if !td.Done && !td.Waiting && (mv.IsOverdue || mv.IsDueToday) {
				var remindAtPtr *time.Time
				if dueDatePtr != nil {
					if rt, err := today.AtTime(e.cfg.Settings.DefaultRemindTime, now.Location()); err == nil {
						remindAtPtr = &rt
					}
				}
				view.TodayFocus = append(view.TodayFocus, TaskItemView{
					Kind:          ItemKindTodo,
					MonthKey:      curMonthKey,
					InstanceKey:   td.ID,
					TodoID:        td.ID,
					Title:         td.Title,
					Priority:      config.PriorityNormal,
					Status:        StatusPending,
					RemindTime:    e.cfg.Settings.DefaultRemindTime,
					ScheduledDate: dueDatePtr,
					RemindAt:      remindAtPtr,
					IsDueToday:    mv.IsDueToday,
					IsOverdue:     mv.IsOverdue,
				})
			}
		}
	}

	return view
}

func classifyInstanceIntoView(view *MonthView, ev evaluatedInstance, today Date) {
	it := ev.item
	if it.Status == StatusDone {
		view.Completed = append(view.Completed, it)
		return
	}

	if ev.depWaiting {
		view.WaitingDeps = append(view.WaitingDeps, it)
		return
	}

	if it.NoTriggerThisMonth {
		view.Upcoming = append(view.Upcoming, it)
		return
	}

	switch it.ScheduleType {
	case config.ScheduleTypeFixedDays, config.ScheduleTypeNthWorkday:
		if it.ScheduledDate == nil {
			view.Upcoming = append(view.Upcoming, it)
			return
		}
		if it.ScheduledDate.Before(today) {
			it.IsOverdue = true
			view.TodayFocus = append(view.TodayFocus, it)
		} else if it.ScheduledDate.Equal(today) {
			it.IsDueToday = true
			view.TodayFocus = append(view.TodayFocus, it)
		} else {
			it.CanPreComplete = true
			view.Upcoming = append(view.Upcoming, it)
		}

	case config.ScheduleTypeWindow:
		if it.WindowStart == nil || it.WindowEnd == nil {
			view.InProgress = append(view.InProgress, it)
			return
		}
		if today.Before(*it.WindowStart) {
			it.CanPreComplete = true
			view.Upcoming = append(view.Upcoming, it)
		} else if !today.After(*it.WindowEnd) {
			// 窗口期内（包含结束日全天），不标逾期。
			it.IsInWindow = true
			it.IsOverdue = false
			it.IsDueToday = it.DailyRemind
			view.InProgress = append(view.InProgress, it)
		} else {
			// 结束日次日零点起标逾期，进入 TodayFocus。
			it.IsOverdue = true
			view.TodayFocus = append(view.TodayFocus, it)
		}

	case config.ScheduleTypeAfterTask:
		if it.WindowStart != nil && it.WindowEnd != nil {
			if today.Before(*it.WindowStart) {
				// 已激活但偏移起始日未到：放入 InProgress。
				view.InProgress = append(view.InProgress, it)
			} else if !today.After(*it.WindowEnd) {
				// 窗口闭区间内（含结束日全天），不标逾期。
				it.IsInWindow = true
				it.IsOverdue = false
				it.IsDueToday = it.DailyRemind
				view.InProgress = append(view.InProgress, it)
			} else {
				// 结束日次日零点起标逾期，进入 TodayFocus。
				it.IsOverdue = true
				view.TodayFocus = append(view.TodayFocus, it)
			}
			return
		}
		if it.ScheduledDate == nil {
			view.InProgress = append(view.InProgress, it)
			return
		}
		if it.ScheduledDate.Before(today) {
			it.IsOverdue = true
			view.TodayFocus = append(view.TodayFocus, it)
		} else if it.ScheduledDate.Equal(today) {
			it.IsDueToday = true
			view.TodayFocus = append(view.TodayFocus, it)
		} else {
			// 已激活但偏移日未到：放入 InProgress。
			view.InProgress = append(view.InProgress, it)
		}

	case config.ScheduleTypeManualRecurring:
		if it.Waiting {
			it.IsDueToday = false
			it.IsOverdue = false
			view.InProgress = append(view.InProgress, it)
			return
		}
		if it.ScheduledDate == nil {
			view.InProgress = append(view.InProgress, it)
			return
		}
		if it.ScheduledDate.Before(today) {
			it.IsOverdue = true
			it.IsDueToday = false
			view.TodayFocus = append(view.TodayFocus, it)
		} else if it.ScheduledDate.Equal(today) {
			it.IsDueToday = true
			it.IsOverdue = false
			view.TodayFocus = append(view.TodayFocus, it)
		} else {
			it.IsDueToday = false
			it.IsOverdue = false
			view.InProgress = append(view.InProgress, it)
		}
	}
}

func (e *RuleEvaluator) evaluateMonth(year int, month time.Month, now time.Time, state *State) monthEvalResult {
	monthKey := FormatMonthKey(year, month)
	res := monthEvalResult{
		monthKey: monthKey,
		year:     year,
		month:    month,
	}

	var monthProg map[string]*TaskProgress
	if state != nil && state.Months != nil {
		monthProg = state.Months[monthKey]
	}

	taskByID := make(map[string]config.Task, len(e.cfg.Tasks))
	taskIdxByID := make(map[string]int, len(e.cfg.Tasks))
	for i, t := range e.cfg.Tasks {
		taskByID[t.ID] = t
		taskIdxByID[t.ID] = i
	}

	// 记录每个非 manual_recurring 任务在本月的有效实例求值结果，供 after_task 依赖判定使用。
	taskInstances := make(map[string][]evaluatedInstance, len(e.cfg.Tasks))
	seenManualKeys := make(map[string]struct{})
	taskOrder := topologicalTaskOrder(e.cfg.Tasks)
	workdays := e.cal.MonthWorkdays(year, month)

	for _, idx := range taskOrder {
		task := e.cfg.Tasks[idx]
		if !task.IsEnabled() {
			continue
		}

		remindTime := task.EffectiveRemindTime(e.cfg.Settings.DefaultRemindTime)

		switch task.Schedule.Type {
		case config.ScheduleTypeFixedDays:
			var list []evaluatedInstance
			for _, cfgDay := range task.Schedule.Days {
				instKey := FixedDayInstanceKey(task.ID, cfgDay)
				prog := monthProg[instKey]

				clamped := ClampDay(year, month, cfgDay)
				actual, ok := e.cal.ShiftToWorkday(clamped, task.Schedule.EffectiveHolidayAdjust())
				if !ok {
					res.warnings = appendUniqueStrings(res.warnings,
						fmt.Sprintf("%s 整月无工作日，任务「%s」保留夹取日 %s", monthKey, task.Title, actual.String()))
				}

				schedCopy := actual
				var remindAtPtr *time.Time
				if rt, err := actual.AtTime(remindTime, now.Location()); err == nil {
					remindAtPtr = &rt
				}

				item := buildBaseTaskItem(monthKey, year, month, instKey, task, prog, remindTime)
				item.ScheduledDate = &schedCopy
				item.RemindAt = remindAtPtr

				ev := evaluatedInstance{
					item:      item,
					taskIndex: idx,
				}
				list = append(list, ev)
				res.instances = append(res.instances, ev)
			}
			taskInstances[task.ID] = list

		case config.ScheduleTypeNthWorkday:
			instKey := task.ID
			prog := monthProg[instKey]
			item := buildBaseTaskItem(monthKey, year, month, instKey, task, prog, remindTime)

			nth := task.Schedule.Nth
			if nth > 0 {
				if nth <= len(workdays) {
					d := workdays[nth-1]
					item.ScheduledDate = &d
					if rt, err := d.AtTime(remindTime, now.Location()); err == nil {
						item.RemindAt = &rt
					}
				} else {
					item.NoTriggerThisMonth = true
					item.NoTriggerReason = fmt.Sprintf("本月仅 %d 个工作日，第 %d 个工作日无触发日", len(workdays), nth)
				}
			} else if nth < 0 {
				pos := len(workdays) + nth
				if pos >= 0 && pos < len(workdays) {
					d := workdays[pos]
					item.ScheduledDate = &d
					if rt, err := d.AtTime(remindTime, now.Location()); err == nil {
						item.RemindAt = &rt
					}
				} else {
					item.NoTriggerThisMonth = true
					item.NoTriggerReason = fmt.Sprintf("本月仅 %d 个工作日，倒数第 %d 个工作日无触发日", len(workdays), -nth)
				}
			}

			ev := evaluatedInstance{item: item, taskIndex: idx}
			taskInstances[task.ID] = []evaluatedInstance{ev}
			res.instances = append(res.instances, ev)

		case config.ScheduleTypeWindow:
			instKey := task.ID
			prog := monthProg[instKey]
			item := buildBaseTaskItem(monthKey, year, month, instKey, task, prog, remindTime)
			item.DailyRemind = task.Schedule.IsDailyRemind()

			startDate := ClampDay(year, month, task.Schedule.StartDay)
			var endDate Date
			if task.Schedule.EndDay.MonthEnd {
				endDate = LastDayOfMonth(year, month)
			} else {
				endDate = ClampDay(year, month, task.Schedule.EndDay.Day)
			}
			if endDate.Before(startDate) {
				endDate = startDate
			}
			item.WindowStart = &startDate
			item.WindowEnd = &endDate
			item.ScheduledDate = &startDate

			today := DateFromTime(now)
			if !today.Before(startDate) {
				if rt, err := today.AtTime(remindTime, now.Location()); err == nil {
					item.RemindAt = &rt
				}
			}

			ev := evaluatedInstance{item: item, taskIndex: idx}
			taskInstances[task.ID] = []evaluatedInstance{ev}
			res.instances = append(res.instances, ev)

		case config.ScheduleTypeAfterTask:
			instKey := task.ID
			prog := monthProg[instKey]
			item := buildBaseTaskItem(monthKey, year, month, instKey, task, prog, remindTime)

			depTask, exists := taskByID[task.Schedule.DependsOn]
			ev := evaluatedInstance{item: item, taskIndex: idx}

			if !exists {
				ev.depWaiting = true
				ev.item.WaitingReason = fmt.Sprintf("前置任务 %q 不存在", task.Schedule.DependsOn)
			} else if !depTask.IsEnabled() {
				ev.depWaiting = true
				ev.item.WaitingReason = fmt.Sprintf("前置任务「%s」已停用", depTask.Title)
			} else {
				depList := taskInstances[depTask.ID]
				// 检查前置任务是否有有效触发实例。
				validCount := 0
				allDone := true
				var latestCompleted time.Time
				hasCompletedTime := false

				for _, depEv := range depList {
					if depEv.item.NoTriggerThisMonth {
						continue
					}
					validCount++
					if depEv.item.Status != StatusDone {
						allDone = false
						continue
					}
					if depEv.item.CompletedAt != nil && *depEv.item.CompletedAt != "" {
						if ct, err := time.Parse(time.RFC3339, *depEv.item.CompletedAt); err == nil {
							if !hasCompletedTime || ct.After(latestCompleted) {
								latestCompleted = ct
								hasCompletedTime = true
							}
						}
					}
				}

				if validCount == 0 {
					ev.depWaiting = true
					ev.item.WaitingReason = fmt.Sprintf("前置任务「%s」本月无触发日", depTask.Title)
				} else if !allDone {
					ev.depWaiting = true
					ev.item.WaitingReason = fmt.Sprintf("等待前置任务「%s」完成", depTask.Title)
				} else {
					// 前置任务全部完成，激活后继！
					ev.depActivated = true
					if !hasCompletedTime {
						latestCompleted = NewDate(year, month, 1).LocalMidnight(now.Location())
					}
					ev.depCompletedAt = latestCompleted
					depDate := DateFromTime(latestCompleted)

					var targetDate Date
					var remindAt time.Time
					if task.Schedule.OffsetWorkdays == 0 {
						targetDate = depDate
						dayRemind, err := targetDate.AtTime(remindTime, now.Location())
						if err != nil || latestCompleted.After(dayRemind) {
							remindAt = latestCompleted
						} else {
							remindAt = dayRemind
						}
					} else {
						targetDate = e.cal.AddWorkdays(depDate, task.Schedule.OffsetWorkdays)
						if rt, err := targetDate.AtTime(remindTime, now.Location()); err == nil {
							remindAt = rt
						} else {
							remindAt = targetDate.LocalMidnight(now.Location())
						}
					}

					if task.Schedule.EndDay.Set {
						startDate := targetDate
						var endDate Date
						if task.Schedule.EndDay.MonthEnd {
							endDate = LastDayOfMonth(year, month)
						} else {
							endDate = ClampDay(year, month, task.Schedule.EndDay.Day)
						}
						if endDate.Before(startDate) {
							endDate = startDate
						}
						ev.item.DailyRemind = task.Schedule.IsDailyRemind()
						ev.item.WindowStart = &startDate
						ev.item.WindowEnd = &endDate
						ev.item.ScheduledDate = &startDate

						today := DateFromTime(now)
						if today.Equal(startDate) && task.Schedule.OffsetWorkdays == 0 {
							ev.item.RemindAt = &remindAt
						} else if today.After(startDate) {
							if rt, err := today.AtTime(remindTime, now.Location()); err == nil {
								ev.item.RemindAt = &rt
							} else {
								ev.item.RemindAt = &remindAt
							}
						} else {
							ev.item.RemindAt = &remindAt
						}
					} else {
						ev.item.ScheduledDate = &targetDate
						ev.item.RemindAt = &remindAt
					}
				}
			}

			taskInstances[task.ID] = []evaluatedInstance{ev}
			res.instances = append(res.instances, ev)

		case config.ScheduleTypeManualRecurring:
			prefix := task.ID + "@"
			type seqKey struct {
				seq int
				key string
			}
			var keys []seqKey
			for k := range monthProg {
				if strings.HasPrefix(k, prefix) {
					seqStr := strings.TrimPrefix(k, prefix)
					if seq, err := strconv.Atoi(seqStr); err == nil {
						keys = append(keys, seqKey{seq: seq, key: k})
					}
				}
			}
			sort.Slice(keys, func(i, j int) bool {
				return keys[i].seq < keys[j].seq
			})

			for _, sk := range keys {
				seenManualKeys[sk.key] = struct{}{}
				prog := monthProg[sk.key]
				item := buildBaseTaskItem(monthKey, year, month, sk.key, task, prog, remindTime)
				if prog != nil && prog.TitleSnapshot != "" {
					item.Title = prog.TitleSnapshot
				}
				// manual_recurring 实例永远只使用自身固化的 StepsSnapshot（nil/空即 0 步骤），绝不回退读取实时模板。
				var snapSteps []StepSnapshot
				var doneIDs []string
				if prog != nil {
					snapSteps = prog.StepsSnapshot
					doneIDs = prog.StepsDone
				}
				item.Steps = buildStepViews(nil, snapSteps, doneIDs)
				applyManualInstanceDueDate(&item, prog, remindTime, now.Location())
				res.instances = append(res.instances, evaluatedInstance{
					item:      item,
					taskIndex: idx,
				})
			}
		}
	}

	// 兼容已从配置中移除或已停用模板的孤儿 manual_recurring 实例（只要有快照即保留展示与操作，不默默丢失）。
	if len(monthProg) > 0 {
		type orphanKey struct {
			taskID string
			seq    int
			key    string
		}
		var orphans []orphanKey
		for k, prog := range monthProg {
			if _, handled := seenManualKeys[k]; handled {
				continue
			}
			if prog == nil || !isManualRecurringInstanceKey(k) {
				continue
			}
			if prog.TransferredToTodoID != "" {
				continue
			}
			if prog.TitleSnapshot == "" && !prog.StepsSnapshotted && len(prog.StepsSnapshot) == 0 {
				continue
			}
			idxAt := strings.IndexByte(k, '@')
			seq, _ := strconv.Atoi(k[idxAt+1:])
			orphans = append(orphans, orphanKey{
				taskID: k[:idxAt],
				seq:    seq,
				key:    k,
			})
		}
		sort.Slice(orphans, func(i, j int) bool {
			if orphans[i].taskID != orphans[j].taskID {
				return orphans[i].taskID < orphans[j].taskID
			}
			return orphans[i].seq < orphans[j].seq
		})

		defaultRemind := e.cfg.Settings.DefaultRemindTime
		for _, okItem := range orphans {
			prog := monthProg[okItem.key]
			status := prog.Status
			if status == "" {
				status = StatusInProgress
			}
			title := prog.TitleSnapshot
			remindTime := defaultRemind
			category := ""
			priority := config.PriorityNormal
			hint := ""
			strongRemind := false
			autoComplete := false
			var paths []PathView
			if tpl, exists := taskByID[okItem.taskID]; exists {
				if title == "" {
					title = tpl.Title
				}
				remindTime = tpl.EffectiveRemindTime(defaultRemind)
				category = tpl.Category
				priority = tpl.EffectivePriority()
				hint = tpl.Hint
				strongRemind = tpl.StrongRemind
				autoComplete = tpl.AutoCompleteOnSteps
				paths = expandPaths(tpl.Paths, year, month)
			}
			if title == "" {
				title = okItem.taskID
			}

			item := TaskItemView{
				Kind:                ItemKindTask,
				MonthKey:            monthKey,
				InstanceKey:         okItem.key,
				TaskID:              okItem.taskID,
				Title:               title,
				Category:            category,
				Priority:            priority,
				ScheduleType:        config.ScheduleTypeManualRecurring,
				Status:              status,
				Waiting:             prog.Waiting,
				Note:                prog.Note,
				Hint:                hint,
				RemindTime:          remindTime,
				StrongRemind:        strongRemind,
				AutoCompleteOnSteps: autoComplete,
				CompletedAt:         prog.CompletedAt,
				SnoozedUntil:        prog.SnoozedUntil,
				MutedDate:           prog.MutedDate,
				TransferredToTodoID: prog.TransferredToTodoID,
				Steps:               buildStepViews(nil, prog.StepsSnapshot, prog.StepsDone),
				Paths:               paths,
			}
			applyManualInstanceDueDate(&item, prog, remindTime, now.Location())
			res.instances = append(res.instances, evaluatedInstance{
				item:      item,
				taskIndex: len(e.cfg.Tasks),
			})
		}
	}

	return res
}

func buildBaseTaskItem(monthKey string, year int, month time.Month, instanceKey string, task config.Task, prog *TaskProgress, remindTime string) TaskItemView {
	status := StatusPending
	var waiting bool
	var note string
	var completedAt, snoozedUntil, mutedDate *string
	var stepsDone []string
	var transferredID string

	if prog != nil {
		if prog.Status != "" {
			status = prog.Status
		}
		waiting = prog.Waiting
		note = prog.Note
		completedAt = prog.CompletedAt
		snoozedUntil = prog.SnoozedUntil
		mutedDate = prog.MutedDate
		stepsDone = prog.StepsDone
		transferredID = prog.TransferredToTodoID
	}

	return TaskItemView{
		Kind:                ItemKindTask,
		MonthKey:            monthKey,
		InstanceKey:         instanceKey,
		TaskID:              task.ID,
		Title:               task.Title,
		Category:            task.Category,
		Priority:            task.EffectivePriority(),
		ScheduleType:        task.Schedule.Type,
		Status:              status,
		Waiting:             waiting,
		Note:                note,
		Hint:                task.Hint,
		RemindTime:          remindTime,
		StrongRemind:        task.StrongRemind,
		AutoCompleteOnSteps: task.AutoCompleteOnSteps,
		CompletedAt:         completedAt,
		SnoozedUntil:        snoozedUntil,
		MutedDate:           mutedDate,
		TransferredToTodoID: transferredID,
		Steps:               buildStepViews(task.Steps, nil, stepsDone),
		Paths:               expandPaths(task.Paths, year, month),
	}
}

func buildStepViews(cfgSteps []config.Step, snapSteps []StepSnapshot, doneIDs []string) []StepView {
	doneSet := make(map[string]struct{}, len(doneIDs))
	for _, id := range doneIDs {
		doneSet[id] = struct{}{}
	}

	if len(snapSteps) > 0 {
		out := make([]StepView, 0, len(snapSteps))
		for _, s := range snapSteps {
			_, done := doneSet[s.ID]
			out = append(out, StepView{
				ID:       s.ID,
				Text:     s.Text,
				Required: s.Required,
				Done:     done,
			})
		}
		return out
	}

	if len(cfgSteps) == 0 {
		return nil
	}
	out := make([]StepView, 0, len(cfgSteps))
	for _, s := range cfgSteps {
		_, done := doneSet[s.ID]
		out = append(out, StepView{
			ID:       s.ID,
			Text:     s.Text,
			Required: s.IsRequired(),
			Done:     done,
		})
	}
	return out
}

func expandPaths(paths []config.PathItem, year int, month time.Month) []PathView {
	if len(paths) == 0 {
		return nil
	}
	out := make([]PathView, 0, len(paths))
	for _, p := range paths {
		out = append(out, PathView{
			Label: p.Label,
			Path:  ExpandPath(p.Path, year, month),
		})
	}
	return out
}

// topologicalTaskOrder 返回任务下标的拓扑顺序，保证 after_task 排在依赖前置之后；同层保留配置原始顺序。
func topologicalTaskOrder(tasks []config.Task) []int {
	idxByID := make(map[string]int, len(tasks))
	for i, t := range tasks {
		idxByID[t.ID] = i
	}

	visited := make([]int, len(tasks)) // 0=未访问, 1=访问中, 2=已完成
	order := make([]int, 0, len(tasks))

	var dfs func(i int)
	dfs = func(i int) {
		if visited[i] != 0 {
			return
		}
		visited[i] = 1
		if tasks[i].Schedule.Type == config.ScheduleTypeAfterTask {
			if depIdx, ok := idxByID[tasks[i].Schedule.DependsOn]; ok {
				dfs(depIdx)
			}
		}
		visited[i] = 2
		order = append(order, i)
	}

	for i := range tasks {
		dfs(i)
	}
	return order
}

func sortedManualTodos(todos []*ManualTodo) []*ManualTodo {
	cp := make([]*ManualTodo, len(todos))
	copy(cp, todos)
	sort.SliceStable(cp, func(i, j int) bool {
		a, b := cp[i], cp[j]
		if a.Done != b.Done {
			return !a.Done
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	})
	return cp
}

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]struct{}, len(dst))
	for _, s := range dst {
		seen[s] = struct{}{}
	}
	for _, it := range items {
		if _, ok := seen[it]; !ok {
			seen[it] = struct{}{}
			dst = append(dst, it)
		}
	}
	return dst
}

func applyManualInstanceDueDate(item *TaskItemView, prog *TaskProgress, remindTime string, loc *time.Location) {
	if item == nil || prog == nil {
		return
	}
	rawDue := strings.TrimSpace(prog.DueDate)
	if rawDue == "" {
		return
	}
	dueDate, err := ParseDate(rawDue)
	if err != nil {
		return
	}
	dueCopy := dueDate
	item.ScheduledDate = &dueCopy
	if rt, err := dueCopy.AtTime(remindTime, loc); err == nil {
		item.RemindAt = &rt
	}
}

func completedInMonth(completedAt *string, monthKey string) bool {
	if completedAt == nil || strings.TrimSpace(*completedAt) == "" {
		return false
	}
	raw := strings.TrimSpace(*completedAt)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return DateFromTime(t).MonthKey() == monthKey
	}
	if len(raw) >= 7 {
		return raw[:7] == monthKey
	}
	return false
}
