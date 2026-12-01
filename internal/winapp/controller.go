package winapp

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"workpin/internal/config"
	"workpin/internal/core"
	"workpin/internal/store"
)

// ViewSnapshot 表示供 UI 层只读渲染的完整应用状态快照。
type ViewSnapshot struct {
	Now            time.Time
	MonthKey       string
	WorkdayIndex   int
	IsTodayWorkday bool
	MonthView      *core.MonthView
	Settings       config.Settings
	UIState        core.UIState
	ConfigError    string
	RecoveryNotice string
	ReadOnlyRepair bool
	HasConfig      bool
	LastReminders  []core.ReminderItem
}

// Controller 是跨平台的线程安全应用控制器，负责串联 StateStore、ConfigWatcher 与 Core 引擎。
type Controller struct {
	mu             sync.Mutex
	dataDir        string
	store          *store.StateStore
	watcher        *store.ConfigWatcher
	planner        *core.ReminderPlanner
	nowFn          func() time.Time
	snapshot       ViewSnapshot
	configErr      string
	recoveryNotice string
	readOnlyRepair bool
	lastMonthKey   string
	lastReminders  []core.ReminderItem
}

// OpenController 初始化配置监听与状态存储，并返回首次求值完成的控制器实例。
// 即使 config.json 缺失或存在语法错误也不会失败，而是记录 ConfigError 供界面提示与热重载恢复；
// 若主数据文件损坏且无可用备份，将进入只读修复模式（ReadOnlyRepair=true）而不覆盖现场。
func OpenController(dataDir string, nowFn func() time.Time, storeOpts ...store.Option) (*Controller, error) {
	if nowFn == nil {
		nowFn = time.Now
	}

	now := nowFn()
	configPath := filepath.Join(dataDir, "config.json")
	watcher := store.NewConfigWatcher(configPath)

	var configErr string
	if _, err := watcher.LoadInitial(); err != nil {
		configErr = err.Error()
	}

	st, loadRes, err := store.Open(dataDir, now, storeOpts...)
	if err != nil && !errors.Is(err, store.ErrCorruptNoBackup) {
		return nil, err
	}

	readOnlyRepair := loadRes.ReadOnlyRepair || errors.Is(err, store.ErrCorruptNoBackup)
	recoveryNotice := loadRes.Notice
	if readOnlyRepair && recoveryNotice == "" && err != nil {
		recoveryNotice = err.Error()
	}

	c := &Controller{
		dataDir:        dataDir,
		store:          st,
		watcher:        watcher,
		planner:        core.NewReminderPlanner(),
		nowFn:          nowFn,
		configErr:      configErr,
		recoveryNotice: recoveryNotice,
		readOnlyRepair: readOnlyRepair,
		lastMonthKey:   core.DateFromTime(now).MonthKey(),
	}

	c.rebuildSnapshotLocked(now)
	return c, nil
}

// DataDir 返回当前控制器绑定的数据目录。
func (c *Controller) DataDir() string {
	return c.dataDir
}

// Snapshot 线程安全地返回最新只读视图快照。
func (c *Controller) Snapshot() ViewSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cloneSnapshotLocked()
}

// ToggleStep 勾选或取消指定任务实例的 SOP 子步骤。
func (c *Controller) ToggleStep(monthKey, instanceKey, stepID string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	cfg := c.watcher.Current()
	err := c.store.Update(now, func(st *core.State) error {
		_, err := core.ToggleStep(cfg, st, monthKey, instanceKey, stepID, now)
		return err
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// ToggleTaskDone 手动完成或撤销完成指定周期任务实例。
func (c *Controller) ToggleTaskDone(monthKey, instanceKey string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	cfg := c.watcher.Current()
	err := c.store.Update(now, func(st *core.State) error {
		_, err := core.ToggleTaskDone(cfg, st, monthKey, instanceKey, now)
		return err
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// Snooze 推迟指定任务实例的提醒时间。
func (c *Controller) Snooze(monthKey, instanceKey string, d time.Duration) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.SnoozeInstance(st, monthKey, instanceKey, d, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// MuteToday 将指定任务实例标记为今日不再提示。
func (c *Controller) MuteToday(monthKey, instanceKey string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.MuteInstanceToday(st, monthKey, instanceKey, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// CreateManualInstance 为 manual_recurring 模板创建本月新的执行实例。
func (c *Controller) CreateManualInstance(taskID, note string) (string, ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	cfg := c.watcher.Current()
	if cfg == nil {
		return "", c.cloneSnapshotLocked(), fmt.Errorf("当前未加载有效配置，无法新建模板实例")
	}

	monthKey := core.DateFromTime(now).MonthKey()
	var createdKey string
	err := c.store.Update(now, func(st *core.State) error {
		key, err := core.CreateManualInstance(cfg, st, monthKey, taskID, note, now)
		if err != nil {
			return err
		}
		createdKey = key
		return nil
	})
	if err != nil {
		return "", c.cloneSnapshotLocked(), err
	}
	c.lastMonthKey = monthKey
	c.rebuildSnapshotLocked(now)
	return createdKey, c.cloneSnapshotLocked(), nil
}

// SetManualInstanceDueDate 为指定 manual_recurring 实例设置或清空预约提醒日并原子落盘。
func (c *Controller) SetManualInstanceDueDate(monthKey, instanceKey, dueDate string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.SetManualInstanceDueDate(st, monthKey, instanceKey, dueDate, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// ToggleManualInstanceWaiting 切换指定 manual_recurring 实例的「等待中」状态并原子落盘。
func (c *Controller) ToggleManualInstanceWaiting(monthKey, instanceKey string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		_, err := core.ToggleManualInstanceWaiting(st, monthKey, instanceKey, now)
		return err
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// DeleteManualInstance 删除指定月份的 manual_recurring 实例并原子落盘。
func (c *Controller) DeleteManualInstance(monthKey, instanceKey string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.DeleteManualInstance(st, monthKey, instanceKey, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// AddManualTodo 新增一条临时待办并原子落盘。
func (c *Controller) AddManualTodo(title string, dueDate *string) (*core.ManualTodo, ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	var created *core.ManualTodo
	err := c.store.Update(now, func(st *core.State) error {
		td, err := core.AddManualTodo(st, title, dueDate, now)
		if err != nil {
			return err
		}
		created = cloneManualTodo(td)
		return nil
	})
	if err != nil {
		return nil, c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return created, c.cloneSnapshotLocked(), nil
}

// ToggleManualTodo 切换临时待办的完成状态。
func (c *Controller) ToggleManualTodo(todoID string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		_, err := core.ToggleManualTodo(st, todoID, now)
		return err
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// ToggleManualTodoWaiting 切换临时待办的「等待中」状态并原子落盘。
func (c *Controller) ToggleManualTodoWaiting(todoID string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		_, err := core.ToggleManualTodoWaiting(st, todoID, now)
		return err
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// PinManualTodo 将指定临时待办置顶。
func (c *Controller) PinManualTodo(todoID string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.PinManualTodo(st, todoID, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// MoveManualTodo 按相对位移 delta（负值上移、正值下移）移动临时待办并重排稳定顺序。
func (c *Controller) MoveManualTodo(todoID string, delta int) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		ordered := make([]*core.ManualTodo, len(st.ManualTodos))
		copy(ordered, st.ManualTodos)
		sort.SliceStable(ordered, func(i, j int) bool {
			if ordered[i].Order != ordered[j].Order {
				return ordered[i].Order < ordered[j].Order
			}
			return ordered[i].CreatedAt < ordered[j].CreatedAt
		})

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

		targetIdx := curIdx + delta
		if targetIdx < 0 {
			targetIdx = 0
		}
		if targetIdx >= len(ordered) {
			targetIdx = len(ordered) - 1
		}
		return core.MoveManualTodo(st, todoID, targetIdx, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// DeleteManualTodo 删除指定 ID 的临时待办。
func (c *Controller) DeleteManualTodo(todoID string) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		return core.DeleteManualTodo(st, todoID, now)
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// TransferPrevUnfinished 将上月未清零周期项防重转入本月临时待办。
func (c *Controller) TransferPrevUnfinished(fromMonth, fromKey, title string) (todoID string, alreadyExists bool, snap ViewSnapshot, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	err = c.store.Update(now, func(st *core.State) error {
		td, exists, tErr := core.TransferUnfinishedToTodo(st, fromMonth, fromKey, title, now)
		if tErr != nil {
			return tErr
		}
		if td != nil {
			todoID = td.ID
		}
		alreadyExists = exists
		return nil
	})
	if err != nil {
		return "", false, c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return todoID, alreadyExists, c.cloneSnapshotLocked(), nil
}

// UpdateUIState 更新并持久化窗口形态与几何位置。
func (c *Controller) UpdateUIState(fn func(*core.UIState)) (ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if fn == nil {
		return c.cloneSnapshotLocked(), fmt.Errorf("UI 状态更新回调函数不能为空")
	}

	now := c.nowFn()
	err := c.store.Update(now, func(st *core.State) error {
		fn(&st.UIState)
		return nil
	})
	if err != nil {
		return c.cloneSnapshotLocked(), err
	}
	c.rebuildSnapshotLocked(now)
	return c.cloneSnapshotLocked(), nil
}

// ReloadConfigNow 立即重新读取并校验 config.json；失败时保留内存中上一份有效配置。
func (c *Controller) ReloadConfigNow() (reloaded bool, snap ViewSnapshot, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	res := c.watcher.ReloadNow()
	if res.Err != nil {
		c.configErr = res.Err.Error()
		c.rebuildSnapshotLocked(now)
		return false, c.cloneSnapshotLocked(), res.Err
	}

	c.configErr = ""
	c.rebuildSnapshotLocked(now)
	return res.Reloaded, c.cloneSnapshotLocked(), nil
}

// PollConfig 执行非阻塞配置轮询（防半写双检）。
// 配置未变更且无须提示错误、也未从错误状态恢复时直接返回已有快照，避免每 2 秒触发全状态深拷贝与重算。
func (c *Controller) PollConfig() (reloaded bool, notifyErr error, snap ViewSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()

	res := c.watcher.Poll()
	errorCleared := c.configErr != "" && c.watcher.LastError() == nil
	if !res.Reloaded && !res.ShouldNotifyError && !errorCleared {
		return false, nil, c.cloneSnapshotLocked()
	}

	if res.Err != nil {
		c.configErr = res.Err.Error()
		if res.ShouldNotifyError {
			notifyErr = res.Err
		}
	} else if c.watcher.LastError() == nil {
		c.configErr = ""
	}

	c.rebuildSnapshotLocked(c.nowFn())
	return res.Reloaded, notifyErr, c.cloneSnapshotLocked()
}

// CheckRemindersTick 执行分钟级定时检查：自动检测跨零点切月、计算新到点提醒并写回 MarkReminded。
func (c *Controller) CheckRemindersTick() ([]core.ReminderItem, ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	curMonthKey := core.DateFromTime(now).MonthKey()

	// 跨零点切月时初始化当月空白节点（保留历史月份归档）。
	if curMonthKey != c.lastMonthKey {
		c.lastMonthKey = curMonthKey
		if !c.readOnlyRepair {
			if err := c.store.Update(now, func(st *core.State) error {
				core.EnsureMonth(st, curMonthKey)
				return nil
			}); err != nil {
				c.rebuildSnapshotLocked(now)
				return nil, c.cloneSnapshotLocked(), err
			}
		}
	}

	cfg := c.watcher.Current()
	if cfg == nil {
		c.rebuildSnapshotLocked(now)
		return nil, c.cloneSnapshotLocked(), nil
	}

	stSnap := c.store.StateSnapshot()
	dueItems := c.planner.EvaluateTick(cfg, stSnap, now)
	if len(dueItems) > 0 {
		if !c.readOnlyRepair {
			var committed []core.ReminderItem
			err := c.store.Update(now, func(st *core.State) error {
				committed = c.planner.EvaluateTick(cfg, st, now)
				if len(committed) > 0 {
					c.planner.MarkReminded(st, committed, now, "")
				}
				return nil
			})
			if err != nil {
				c.rebuildSnapshotLocked(now)
				return nil, c.cloneSnapshotLocked(), err
			}
			dueItems = committed
		}
		c.lastReminders = cloneReminderItems(dueItems)
	}

	c.rebuildSnapshotLocked(now)
	return cloneReminderItems(dueItems), c.cloneSnapshotLocked(), nil
}

// CheckMissedReminders 供启动与系统休眠唤醒时执行漏提醒补扫描，遵循 settings.startup_missed_reminder。
func (c *Controller) CheckMissedReminders(batchID string) ([]core.ReminderItem, ViewSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn()
	curMonthKey := core.DateFromTime(now).MonthKey()
	if curMonthKey != c.lastMonthKey {
		c.lastMonthKey = curMonthKey
		if !c.readOnlyRepair {
			_ = c.store.Update(now, func(st *core.State) error {
				core.EnsureMonth(st, curMonthKey)
				return nil
			})
		}
	}

	cfg := c.watcher.Current()
	if cfg == nil {
		c.rebuildSnapshotLocked(now)
		return nil, c.cloneSnapshotLocked(), nil
	}

	stSnap := c.store.StateSnapshot()
	missed := c.planner.EvaluateMissed(cfg, stSnap, now, batchID)
	if len(missed) > 0 {
		if !c.readOnlyRepair {
			var committed []core.ReminderItem
			err := c.store.Update(now, func(st *core.State) error {
				committed = c.planner.EvaluateMissed(cfg, st, now, batchID)
				if len(committed) > 0 {
					c.planner.MarkReminded(st, committed, now, batchID)
				}
				return nil
			})
			if err != nil {
				c.rebuildSnapshotLocked(now)
				return nil, c.cloneSnapshotLocked(), err
			}
			missed = committed
		}
		c.lastReminders = cloneReminderItems(missed)
	}

	c.rebuildSnapshotLocked(now)
	return cloneReminderItems(missed), c.cloneSnapshotLocked(), nil
}

// Close 安全关闭 StateStore 并释放目录独占锁。
func (c *Controller) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store == nil {
		return nil
	}
	return c.store.Close()
}

func (c *Controller) rebuildSnapshotLocked(now time.Time) {
	st := c.store.StateSnapshot()
	cfg := c.watcher.Current()
	hasConfig := cfg != nil

	evalCfg := cfg
	settings := config.DefaultSettings()
	if cfg != nil {
		settings = cfg.Settings
	} else {
		// 即使配置缺失或损坏，仍使用默认空配置求值以完整呈现已有的临时待办与今日日期信息。
		evalCfg = &config.Config{
			SchemaVersion: config.CurrentSchemaVersion,
			Settings:      settings,
		}
	}

	eval := core.NewRuleEvaluator(evalCfg)
	mv := eval.Evaluate(now, st)
	if !hasConfig {
		// 无有效配置时仅展示配置错误横幅，不叠加无意义的节假日表缺失警告。
		mv.MissingHolidayYears = nil
		mv.Warnings = nil
	}

	c.snapshot = ViewSnapshot{
		Now:            now,
		MonthKey:       mv.MonthKey,
		WorkdayIndex:   mv.TodayWorkdayIndex,
		IsTodayWorkday: mv.IsTodayWorkday,
		MonthView:      mv,
		Settings:       settings,
		UIState:        st.UIState,
		ConfigError:    c.configErr,
		RecoveryNotice: c.recoveryNotice,
		ReadOnlyRepair: c.readOnlyRepair,
		HasConfig:      hasConfig,
		LastReminders:  cloneReminderItems(c.lastReminders),
	}
}

func (c *Controller) cloneSnapshotLocked() ViewSnapshot {
	snap := c.snapshot
	snap.LastReminders = cloneReminderItems(c.snapshot.LastReminders)
	return snap
}

func cloneManualTodo(td *core.ManualTodo) *core.ManualTodo {
	if td == nil {
		return nil
	}
	cp := *td
	if td.DueDate != nil {
		v := *td.DueDate
		cp.DueDate = &v
	}
	if td.CompletedAt != nil {
		v := *td.CompletedAt
		cp.CompletedAt = &v
	}
	if td.FromMonth != nil {
		v := *td.FromMonth
		cp.FromMonth = &v
	}
	if td.FromKey != nil {
		v := *td.FromKey
		cp.FromKey = &v
	}
	return &cp
}

func cloneReminderItems(items []core.ReminderItem) []core.ReminderItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]core.ReminderItem, len(items))
	for i, it := range items {
		out[i] = it
		if it.ScheduledDate != nil {
			d := *it.ScheduledDate
			out[i].ScheduledDate = &d
		}
	}
	return out
}
