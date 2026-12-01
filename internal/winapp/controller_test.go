package winapp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"workpin/internal/config"
	"workpin/internal/core"
	"workpin/internal/store"
)

const testValidConfigJSON = `{
  "schema_version": 1,
  "settings": {
    "window_mode": "edge_hide",
    "edge_side": "right",
    "auto_hide_delay_ms": 400,
    "opacity": 0.95,
    "sound_enabled": false,
    "default_remind_time": "09:30",
    "startup_missed_reminder": true,
    "auto_start": false
  },
  "holidays": {
    "2026": {
      "off": ["2026-10-01", "2026-10-02"],
      "work": []
    }
  },
  "tasks": [
    {
      "id": "monthly_notice",
      "title": "周期性通知发送",
      "priority": "high",
      "schedule": {
        "type": "fixed_days",
        "days": [20],
        "holiday_adjust": "keep"
      },
      "remind_time": "09:30",
      "strong_remind": true,
      "auto_complete_on_steps": true,
      "steps": [
        { "id": "s1", "text": "核对名单", "required": true },
        { "id": "s2", "text": "发送通知", "required": true }
      ]
    },
    {
      "id": "window_reconcile",
      "title": "下旬单据核对",
      "priority": "normal",
      "schedule": {
        "type": "window",
        "start_day": 21,
        "end_day": 26,
        "daily_remind": true
      },
      "remind_time": "10:00",
      "steps": [
        { "id": "w1", "text": "收集单据", "required": true }
      ]
    },
    {
      "id": "special_case",
      "title": "常规专项建档",
      "schedule": {
        "type": "manual_recurring"
      },
      "steps": [
        { "id": "m1", "text": "录入台账", "required": true }
      ]
    }
  ]
}`

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入测试文件 %s 失败: %v", path, err)
	}
}

func TestControllerLifecycleAndRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, loc)

	ctrl, err := OpenController(dir, func() time.Time { return now }, store.WithBackupInterval(0))
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}

	snap := ctrl.Snapshot()
	if !snap.HasConfig || snap.ConfigError != "" {
		t.Fatalf("期望成功加载配置，got HasConfig=%v ConfigError=%q", snap.HasConfig, snap.ConfigError)
	}
	if snap.MonthKey != "2026-11" || snap.WorkdayIndex <= 0 {
		t.Fatalf("月份或工作日序号异常: MonthKey=%s WorkdayIndex=%d", snap.MonthKey, snap.WorkdayIndex)
	}

	// 1. 勾选子步骤并验证 auto_complete_on_steps 自动闭环。
	instKey := core.FixedDayInstanceKey("monthly_notice", 20)
	if _, err := ctrl.ToggleStep("2026-11", instKey, "s1"); err != nil {
		t.Fatalf("ToggleStep s1 失败: %v", err)
	}
	snap, err = ctrl.ToggleStep("2026-11", instKey, "s2")
	if err != nil {
		t.Fatalf("ToggleStep s2 失败: %v", err)
	}
	foundCompleted := false
	for _, it := range snap.MonthView.Completed {
		if it.InstanceKey == instKey && it.Status == core.StatusDone {
			foundCompleted = true
		}
	}
	if !foundCompleted {
		t.Fatalf("期望 %s 自动进入 Completed", instKey)
	}

	// 2. 创建随来随办实例。
	manualKey, snap, err := ctrl.CreateManualInstance("special_case", "11月专项A")
	if err != nil {
		t.Fatalf("CreateManualInstance 失败: %v", err)
	}
	if manualKey != "special_case@1" {
		t.Fatalf("期望实例键 special_case@1，got %s", manualKey)
	}
	foundManual := false
	for _, it := range snap.MonthView.InProgress {
		if it.InstanceKey == manualKey && it.Note == "11月专项A" {
			foundManual = true
		}
	}
	if !foundManual {
		t.Fatalf("期望新建模板实例 %s 出现在 InProgress", manualKey)
	}

	// 3. 临时待办增删改置顶移动。
	due := "2026-11-26"
	td1, _, err := ctrl.AddManualTodo("待办一", &due)
	if err != nil {
		t.Fatalf("AddManualTodo 1 失败: %v", err)
	}
	td2, _, err := ctrl.AddManualTodo("待办二", nil)
	if err != nil {
		t.Fatalf("AddManualTodo 2 失败: %v", err)
	}
	td3, _, err := ctrl.AddManualTodo("待办三", nil)
	if err != nil {
		t.Fatalf("AddManualTodo 3 失败: %v", err)
	}

	if _, err := ctrl.PinManualTodo(td3.ID); err != nil {
		t.Fatalf("PinManualTodo 失败: %v", err)
	}
	snap, err = ctrl.MoveManualTodo(td3.ID, 1) // 从 0 下移到 1
	if err != nil {
		t.Fatalf("MoveManualTodo 失败: %v", err)
	}
	if len(snap.MonthView.ManualTodos) != 3 || snap.MonthView.ManualTodos[1].ID != td3.ID {
		t.Fatalf("MoveManualTodo 排序异常: %+v", snap.MonthView.ManualTodos)
	}
	if _, err := ctrl.ToggleManualTodo(td1.ID); err != nil {
		t.Fatalf("ToggleManualTodo 失败: %v", err)
	}
	if _, err := ctrl.DeleteManualTodo(td2.ID); err != nil {
		t.Fatalf("DeleteManualTodo 失败: %v", err)
	}

	// 4. 更新 UIState。
	snap, err = ctrl.UpdateUIState(func(u *core.UIState) {
		u.WindowMode = config.WindowModePinTop
		u.EdgeSide = config.EdgeSideLeft
		u.X = 120
		u.Y = 80
		u.Height = 680
	})
	if err != nil {
		t.Fatalf("UpdateUIState 失败: %v", err)
	}
	if snap.UIState.WindowMode != config.WindowModePinTop || snap.UIState.X != 120 {
		t.Fatalf("UIState 未生效: %+v", snap.UIState)
	}

	// 关闭并重新打开，验证数据完整恢复。
	if err := ctrl.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	ctrl2, err := OpenController(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("重启 OpenController 失败: %v", err)
	}
	defer ctrl2.Close()

	snap2 := ctrl2.Snapshot()
	if snap2.UIState.WindowMode != config.WindowModePinTop || snap2.UIState.Height != 680 {
		t.Fatalf("重启后 UIState 丢失: %+v", snap2.UIState)
	}
	if len(snap2.MonthView.ManualTodos) != 2 {
		t.Fatalf("重启后临时待办数量不符，期望 2 got %d", len(snap2.MonthView.ManualTodos))
	}
	if len(snap2.MonthView.Completed) != 1 || snap2.MonthView.Completed[0].InstanceKey != instKey {
		t.Fatalf("重启后已完成任务丢失: %+v", snap2.MonthView.Completed)
	}
}

func TestControllerBadConfigAndHotReloadRecovery(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, loc)

	// 1. config.json 缺失也能正常启动，不崩溃。
	ctrl, err := OpenController(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("缺失 config.json 时不应报错退出: %v", err)
	}
	defer ctrl.Close()

	snap := ctrl.Snapshot()
	if snap.HasConfig || snap.ConfigError == "" {
		t.Fatalf("期望 HasConfig=false 且 ConfigError 非空，got HasConfig=%v err=%q", snap.HasConfig, snap.ConfigError)
	}

	// 2. 写入语法错误配置并手动重载：仍不崩溃且报告错误。
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"schema_version": 1, "tasks": [`)
	reloaded, snap, reloadErr := ctrl.ReloadConfigNow()
	if reloaded || reloadErr == nil || snap.ConfigError == "" {
		t.Fatalf("坏配置重载应失败并记录 ConfigError: reloaded=%v err=%v snapErr=%q", reloaded, reloadErr, snap.ConfigError)
	}

	// 3. 修复配置后通过 PollConfig 双检恢复。
	writeTestFile(t, cfgPath, testValidConfigJSON)
	// 第一次 Poll 捕获 pending
	reloaded1, notifyErr1, _ := ctrl.PollConfig()
	if reloaded1 || notifyErr1 != nil {
		t.Fatalf("首次 Poll 应进入 pending 等待稳定: reloaded=%v notifyErr=%v", reloaded1, notifyErr1)
	}
	// 第二次 Poll 确认稳定并热重载成功
	reloaded2, notifyErr2, snap2 := ctrl.PollConfig()
	if !reloaded2 || notifyErr2 != nil {
		t.Fatalf("第二次 Poll 应成功热重载: reloaded=%v notifyErr=%v", reloaded2, notifyErr2)
	}
	if !snap2.HasConfig || snap2.ConfigError != "" {
		t.Fatalf("热重载恢复后期望 HasConfig=true 且 ConfigError 为空: %+v", snap2)
	}
}

func TestControllerCorruptDataReadOnlyRepairAndBackupRecovery(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, loc)

	// 场景 A：损坏且无备份 -> 进入只读修复模式，不崩溃，拒绝写入。
	dirA := t.TempDir()
	writeTestFile(t, filepath.Join(dirA, "config.json"), testValidConfigJSON)
	writeTestFile(t, filepath.Join(dirA, "data.json"), `{corrupt json`)

	ctrlA, err := OpenController(dirA, func() time.Time { return now })
	if err != nil {
		t.Fatalf("只读修复模式不应导致 OpenController 失败: %v", err)
	}
	defer ctrlA.Close()

	snapA := ctrlA.Snapshot()
	if !snapA.ReadOnlyRepair || snapA.RecoveryNotice == "" {
		t.Fatalf("期望 ReadOnlyRepair=true 且 RecoveryNotice 非空: %+v", snapA)
	}
	if _, _, err := ctrlA.AddManualTodo("应被拒绝", nil); !errors.Is(err, store.ErrReadOnlyRepair) {
		t.Fatalf("只读修复模式下写入应返回 ErrReadOnlyRepair，got %v", err)
	}

	// 场景 B：存在合法备份但主文件损坏 -> 自动自愈并展示 RecoveryNotice。
	dirB := t.TempDir()
	writeTestFile(t, filepath.Join(dirB, "config.json"), testValidConfigJSON)
	ctrlB1, err := OpenController(dirB, func() time.Time { return now }, store.WithBackupInterval(0))
	if err != nil {
		t.Fatalf("OpenController B1 失败: %v", err)
	}
	if _, _, err := ctrlB1.AddManualTodo("备份前的待办", nil); err != nil {
		t.Fatalf("AddManualTodo 1 失败: %v", err)
	}
	if _, _, err := ctrlB1.AddManualTodo("触发滚动备份", nil); err != nil {
		t.Fatalf("AddManualTodo 2 失败: %v", err)
	}
	_ = ctrlB1.Close()

	// 破坏主文件
	writeTestFile(t, filepath.Join(dirB, "data.json"), `{broken`)
	ctrlB2, err := OpenController(dirB, func() time.Time { return now.Add(time.Minute) })
	if err != nil {
		t.Fatalf("自愈恢复 OpenController B2 失败: %v", err)
	}
	defer ctrlB2.Close()

	snapB2 := ctrlB2.Snapshot()
	if snapB2.ReadOnlyRepair || !strings.Contains(snapB2.RecoveryNotice, "自动从备份") {
		t.Fatalf("期望从备份自愈且带提示，got ReadOnly=%v Notice=%q", snapB2.ReadOnlyRepair, snapB2.RecoveryNotice)
	}
	if len(snapB2.MonthView.ManualTodos) == 0 {
		t.Fatalf("期望从备份恢复历史待办")
	}
}

func TestControllerCrossMonthAndTransferPrevUnfinished(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	curTime := time.Date(2026, 10, 31, 23, 59, 0, 0, loc)

	ctrl, err := OpenController(dir, func() time.Time { return curTime })
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}
	defer ctrl.Close()

	// 10 月勾选一个步骤，使 2026-10 存在运行态且未完成。
	instKey := core.FixedDayInstanceKey("monthly_notice", 20)
	if _, err := ctrl.ToggleStep("2026-10", instKey, "s1"); err != nil {
		t.Fatalf("ToggleStep 失败: %v", err)
	}

	// 推进时钟跨零点进入 2026-11-01 00:01。
	curTime = time.Date(2026, 11, 1, 0, 1, 0, 0, loc)
	_, snap, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("跨月 CheckRemindersTick 失败: %v", err)
	}
	if snap.MonthKey != "2026-11" {
		t.Fatalf("期望切换到 2026-11，got %s", snap.MonthKey)
	}
	if len(snap.MonthView.PrevMonthUnfinished) == 0 {
		t.Fatalf("期望检测到上月未清零项")
	}

	prevItem := snap.MonthView.PrevMonthUnfinished[0]
	todoID1, exists1, snap1, err := ctrl.TransferPrevUnfinished(prevItem.FromMonth, prevItem.FromKey, prevItem.Title)
	if err != nil || exists1 || todoID1 == "" {
		t.Fatalf("首次转入异常: todoID=%q exists=%v err=%v", todoID1, exists1, err)
	}

	// 再次转入同一项必须防重。
	todoID2, exists2, _, err := ctrl.TransferPrevUnfinished(prevItem.FromMonth, prevItem.FromKey, prevItem.Title)
	if err != nil || !exists2 || todoID2 != todoID1 {
		t.Fatalf("重复转入防重失效: id1=%q id2=%q exists2=%v err=%v", todoID1, todoID2, exists2, err)
	}

	// 确认转入后该条目从上月未清零列表中移除。
	for _, it := range snap1.MonthView.PrevMonthUnfinished {
		if it.FromMonth == prevItem.FromMonth && it.FromKey == prevItem.FromKey {
			t.Fatalf("已转入条目不应再出现在 PrevMonthUnfinished")
		}
	}
}

func TestControllerRemindersAndMissedSnoozeMute(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	curTime := time.Date(2026, 11, 25, 9, 0, 0, 0, loc)

	ctrl, err := OpenController(dir, func() time.Time { return curTime })
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}
	defer ctrl.Close()

	// 1. 启动补提醒（20 日固定任务已逾期，应命中补提醒）。
	missed, _, err := ctrl.CheckMissedReminders("startup-1")
	if err != nil {
		t.Fatalf("CheckMissedReminders 失败: %v", err)
	}
	if len(missed) == 0 {
		t.Fatalf("期望命中开机漏提醒")
	}
	// 同批次再次检查应去重。
	missedDup, _, err := ctrl.CheckMissedReminders("startup-1")
	if err != nil || len(missedDup) != 0 {
		t.Fatalf("同批次补提醒未去重: len=%d err=%v", len(missedDup), err)
	}

	// 2. 推迟 1 小时后，在到期前不提醒，到期后 CheckRemindersTick 重新触发。
	instKey := core.FixedDayInstanceKey("monthly_notice", 20)
	if _, err := ctrl.Snooze("2026-11", instKey, time.Hour); err != nil {
		t.Fatalf("Snooze 失败: %v", err)
	}

	curTime = time.Date(2026, 11, 25, 9, 30, 0, 0, loc)
	itemsBefore, _, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("CheckRemindersTick 失败: %v", err)
	}
	for _, it := range itemsBefore {
		if it.InstanceKey == instKey {
			t.Fatalf("推迟未到期不应触发提醒")
		}
	}

	curTime = time.Date(2026, 11, 25, 10, 1, 0, 0, loc)
	itemsAfter, _, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("CheckRemindersTick 到期失败: %v", err)
	}
	foundSnooze := false
	for _, it := range itemsAfter {
		if it.InstanceKey == instKey && it.IsSnoozeDue {
			foundSnooze = true
		}
	}
	if !foundSnooze {
		t.Fatalf("期望推迟到期的 %s 重新触发提醒", instKey)
	}

	// 3. 今日不再提示后，窗口任务也不再触发。
	if _, err := ctrl.MuteToday("2026-11", "window_reconcile"); err != nil {
		t.Fatalf("MuteToday 失败: %v", err)
	}
	curTime = time.Date(2026, 11, 25, 10, 5, 0, 0, loc)
	itemsMuted, _, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("CheckRemindersTick 静默后失败: %v", err)
	}
	for _, it := range itemsMuted {
		if it.InstanceKey == "window_reconcile" {
			t.Fatalf("今日静默的任务不应再提醒")
		}
	}
}

func TestControllerConcurrentRaceSafety(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, loc)

	ctrl, err := OpenController(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}
	defer ctrl.Close()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = ctrl.Snapshot()
				_, _, _ = ctrl.PollConfig()
				_, _, _ = ctrl.CheckRemindersTick()
				if id%2 == 0 {
					td, _, addErr := ctrl.AddManualTodo("并发待办", nil)
					if addErr == nil && td != nil {
						_, _ = ctrl.ToggleManualTodo(td.ID)
						_, _ = ctrl.DeleteManualTodo(td.ID)
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestControllerPollConfigNoRebuildOnUnchangedAndTickDetectsRollover(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	curTime := time.Date(2026, 11, 30, 23, 59, 0, 0, loc)

	ctrl, err := OpenController(dir, func() time.Time { return curTime })
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}
	defer ctrl.Close()

	snap0 := ctrl.Snapshot()
	if snap0.MonthKey != "2026-11" || snap0.Now.Format("2006-01-02") != "2026-11-30" {
		t.Fatalf("初始快照异常: MonthKey=%s Now=%s", snap0.MonthKey, snap0.Now.Format("2006-01-02"))
	}

	// 推进时间跨月且跨日，不修改 config.json：PollConfig 不得重建快照或偷偷推进 MonthKey/Now。
	curTime = time.Date(2026, 12, 1, 0, 1, 0, 0, loc)
	reloaded, notifyErr, pollSnap := ctrl.PollConfig()
	if reloaded || notifyErr != nil {
		t.Fatalf("配置未变更时 PollConfig 应返回 reloaded=false notifyErr=nil，got reloaded=%v err=%v", reloaded, notifyErr)
	}
	if pollSnap.MonthKey != "2026-11" || !pollSnap.Now.Equal(snap0.Now) {
		t.Fatalf("配置未变更时 PollConfig 不应推进快照时间: got MonthKey=%s Now=%v want MonthKey=2026-11 Now=%v",
			pollSnap.MonthKey, pollSnap.Now, snap0.Now)
	}

	// 交给 CheckRemindersTick 准确感知跨月与跨日并更新快照。
	_, tickSnap, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("跨月 CheckRemindersTick 失败: %v", err)
	}
	if tickSnap.MonthKey != "2026-12" || tickSnap.Now.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("CheckRemindersTick 应推进至 2026-12 / 2026-12-01，got MonthKey=%s Date=%s",
			tickSnap.MonthKey, tickSnap.Now.Format("2006-01-02"))
	}

	// 同月跨日：PollConfig 依然不推进 Now，CheckRemindersTick 准确推进到次日。
	curTime = time.Date(2026, 12, 2, 0, 1, 0, 0, loc)
	reloaded2, notifyErr2, pollSnap2 := ctrl.PollConfig()
	if reloaded2 || notifyErr2 != nil {
		t.Fatalf("配置未变更时第二次 PollConfig 异常: reloaded=%v err=%v", reloaded2, notifyErr2)
	}
	if pollSnap2.Now.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("同月跨日且配置未变更时 PollConfig 不应推进日期，got %s", pollSnap2.Now.Format("2006-01-02"))
	}

	_, tickSnap2, err := ctrl.CheckRemindersTick()
	if err != nil {
		t.Fatalf("跨日 CheckRemindersTick 失败: %v", err)
	}
	if tickSnap2.Now.Format("2006-01-02") != "2026-12-02" {
		t.Fatalf("跨日 CheckRemindersTick 应推进至 2026-12-02，got %s", tickSnap2.Now.Format("2006-01-02"))
	}
}

func TestControllerPollConfigClearsErrorWhenRevertedToValidConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, testValidConfigJSON)

	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, loc)

	// 1. 以有效配置 V1 启动。
	ctrl, err := OpenController(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}
	defer ctrl.Close()

	snap0 := ctrl.Snapshot()
	if !snap0.HasConfig || snap0.ConfigError != "" {
		t.Fatalf("初始 V1 应加载成功: HasConfig=%v ConfigError=%q", snap0.HasConfig, snap0.ConfigError)
	}

	// 2. 编辑为坏配置：首次轮询进入 pending，第二次轮询稳定后触发错误并保留 V1 有效配置。
	writeTestFile(t, cfgPath, `{"schema_version": 1, "tasks": [`)
	reloaded1, notifyErr1, snap1 := ctrl.PollConfig()
	if reloaded1 || notifyErr1 != nil || snap1.ConfigError != "" {
		t.Fatalf("坏配置首次轮询应处于 pending: reloaded=%v notifyErr=%v cfgErr=%q", reloaded1, notifyErr1, snap1.ConfigError)
	}

	reloaded2, notifyErr2, snap2 := ctrl.PollConfig()
	if reloaded2 || notifyErr2 == nil || snap2.ConfigError == "" {
		t.Fatalf("坏配置第二次轮询应上报错误并设置 ConfigError: reloaded=%v notifyErr=%v cfgErr=%q", reloaded2, notifyErr2, snap2.ConfigError)
	}
	if !snap2.HasConfig || snap2.Settings.DefaultRemindTime != "09:30" {
		t.Fatalf("坏配置报错时应保留 V1 有效配置: HasConfig=%v DefaultRemindTime=%q", snap2.HasConfig, snap2.Settings.DefaultRemindTime)
	}

	// 3. 编辑器 Ctrl+Z 还原回原有效配置 V1：两次轮询稳定后必须清空 ConfigError 且保留 V1。
	writeTestFile(t, cfgPath, testValidConfigJSON)
	reloaded3, notifyErr3, _ := ctrl.PollConfig()
	if reloaded3 || notifyErr3 != nil {
		t.Fatalf("还原 V1 首次轮询应处于 pending: reloaded=%v notifyErr=%v", reloaded3, notifyErr3)
	}

	reloaded4, notifyErr4, snap4 := ctrl.PollConfig()
	if reloaded4 || notifyErr4 != nil {
		t.Fatalf("还原回同哈希 V1 应返回 reloaded=false notifyErr=nil，got reloaded=%v notifyErr=%v", reloaded4, notifyErr4)
	}
	if snap4.ConfigError != "" {
		t.Fatalf("还原回 V1 后必须清除 ConfigError，got %q", snap4.ConfigError)
	}
	if !snap4.HasConfig || snap4.Settings.DefaultRemindTime != "09:30" {
		t.Fatalf("还原回 V1 后应保留有效配置: HasConfig=%v DefaultRemindTime=%q", snap4.HasConfig, snap4.Settings.DefaultRemindTime)
	}
	if gotSnap := ctrl.Snapshot(); gotSnap.ConfigError != "" {
		t.Fatalf("控制器缓存快照的 ConfigError 亦应清空，got %q", gotSnap.ConfigError)
	}
}

func TestControllerManualInstanceDueDateAndDeletePersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfgJSON := `{
  "schema_version": 1,
  "settings": {
    "default_remind_time": "09:30",
    "startup_missed_reminder": true
  },
  "holidays": {
    "2026": {"off_days": [], "work_days": []},
    "2027": {"off_days": [], "work_days": []}
  },
  "tasks": [
    {
      "id": "adhoc_archive",
      "title": "常规专项建档",
      "schedule": {"type": "manual_recurring"},
      "steps": [
        {"id": "s1", "text": "阶段一", "required": true},
        {"id": "s2", "text": "阶段二", "required": true}
      ]
    }
  ]
}`
	writeTestFile(t, cfgPath, cfgJSON)

	curNow := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	nowFn := func() time.Time { return curNow }

	ctrl, err := OpenController(dir, nowFn)
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}

	instKey, snap1, err := ctrl.CreateManualInstance("adhoc_archive", "批次A")
	if err != nil {
		t.Fatalf("CreateManualInstance 失败: %v", err)
	}
	if instKey != "adhoc_archive@1" {
		t.Fatalf("首次新建 key = %q, want adhoc_archive@1", instKey)
	}
	if len(snap1.MonthView.InProgress) != 1 || snap1.MonthView.InProgress[0].Note != "批次A" {
		t.Fatalf("新建实例未进入 InProgress: %+v", snap1.MonthView.InProgress)
	}

	// 设 2026-12-20 提醒并关闭重开，验证落盘与恢复。
	snap2, err := ctrl.SetManualInstanceDueDate("2026-12", instKey, "2026-12-20")
	if err != nil {
		t.Fatalf("SetManualInstanceDueDate 失败: %v", err)
	}
	if len(snap2.MonthView.InProgress) != 1 || snap2.MonthView.InProgress[0].ScheduledDate == nil || snap2.MonthView.InProgress[0].ScheduledDate.String() != "2026-12-20" {
		t.Fatalf("设提醒后 ScheduledDate 未生效: %+v", snap2.MonthView.InProgress)
	}
	if err := ctrl.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	// 重开控制器：到 2026-12-20 09:30 时应升入 TodayFocus。
	curNow = time.Date(2026, 12, 20, 9, 30, 0, 0, time.Local)
	ctrl2, err := OpenController(dir, nowFn)
	if err != nil {
		t.Fatalf("reopen OpenController 失败: %v", err)
	}

	snapReopen := ctrl2.Snapshot()
	if len(snapReopen.MonthView.TodayFocus) != 1 || snapReopen.MonthView.TodayFocus[0].InstanceKey != instKey || !snapReopen.MonthView.TodayFocus[0].IsDueToday {
		t.Fatalf("重开后 2026-12-20 应在 TodayFocus: %+v", snapReopen.MonthView.TodayFocus)
	}

	// 删除实例并重开验证彻底删除。
	snapDel, err := ctrl2.DeleteManualInstance("2026-12", instKey)
	if err != nil {
		t.Fatalf("DeleteManualInstance 失败: %v", err)
	}
	if len(snapDel.MonthView.TodayFocus) != 0 || len(snapDel.MonthView.InProgress) != 0 {
		t.Fatalf("删除实例后应从视图移除: today=%+v inProgress=%+v", snapDel.MonthView.TodayFocus, snapDel.MonthView.InProgress)
	}
	if err := ctrl2.Close(); err != nil {
		t.Fatalf("Close ctrl2 失败: %v", err)
	}

	ctrl3, err := OpenController(dir, nowFn)
	if err != nil {
		t.Fatalf("reopen3 OpenController 失败: %v", err)
	}
	defer ctrl3.Close()
	if snap3 := ctrl3.Snapshot(); len(snap3.MonthView.TodayFocus) != 0 || len(snap3.MonthView.InProgress) != 0 {
		t.Fatalf("删除持久化后重开不应再出现实例: today=%+v inProgress=%+v", snap3.MonthView.TodayFocus, snap3.MonthView.InProgress)
	}

	// 持久化重开后同月再次新建实例，序号必须单调递增为 @2，绝不复用已删除的 @1。
	instKey2, _, err := ctrl3.CreateManualInstance("adhoc_archive", "批次B")
	if err != nil {
		t.Fatalf("reopen3 CreateManualInstance 失败: %v", err)
	}
	if instKey2 != "adhoc_archive@2" {
		t.Fatalf("重开后再次新建 key = %q, want adhoc_archive@2（不得复用已删除序号）", instKey2)
	}
}

func TestControllerWaitingStatePersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfgJSON := `{
  "schema_version": 1,
  "settings": {
    "default_remind_time": "09:30",
    "startup_missed_reminder": true
  },
  "holidays": {
    "2026": {"off_days": [], "work_days": []}
  },
  "tasks": [
    {
      "id": "adhoc_archive",
      "title": "常规专项建档",
      "schedule": {"type": "manual_recurring"}
    }
  ]
}`
	writeTestFile(t, cfgPath, cfgJSON)

	curNow := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	nowFn := func() time.Time { return curNow }

	ctrl, err := OpenController(dir, nowFn)
	if err != nil {
		t.Fatalf("OpenController 失败: %v", err)
	}

	td, _, err := ctrl.AddManualTodo("等待外部反馈的事项", nil)
	if err != nil {
		t.Fatalf("AddManualTodo 失败: %v", err)
	}
	instKey, _, err := ctrl.CreateManualInstance("adhoc_archive", "批次A")
	if err != nil {
		t.Fatalf("CreateManualInstance 失败: %v", err)
	}

	snap1, err := ctrl.ToggleManualTodoWaiting(td.ID)
	if err != nil {
		t.Fatalf("ToggleManualTodoWaiting 失败: %v", err)
	}
	if len(snap1.MonthView.ManualTodos) != 1 || !snap1.MonthView.ManualTodos[0].Waiting {
		t.Fatalf("临时待办 Waiting 状态未生效: %+v", snap1.MonthView.ManualTodos)
	}

	snap2, err := ctrl.ToggleManualInstanceWaiting("2026-12", instKey)
	if err != nil {
		t.Fatalf("ToggleManualInstanceWaiting 失败: %v", err)
	}
	if len(snap2.MonthView.InProgress) != 1 || !snap2.MonthView.InProgress[0].Waiting {
		t.Fatalf("随来随办 Waiting 状态未生效: %+v", snap2.MonthView.InProgress)
	}
	if err := ctrl.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	// 重开控制器验证 Waiting 状态持久化恢复。
	ctrl2, err := OpenController(dir, nowFn)
	if err != nil {
		t.Fatalf("reopen OpenController 失败: %v", err)
	}
	defer ctrl2.Close()

	reopenSnap := ctrl2.Snapshot()
	if len(reopenSnap.MonthView.ManualTodos) != 1 || !reopenSnap.MonthView.ManualTodos[0].Waiting {
		t.Fatalf("重开后临时待办 Waiting 状态丢失: %+v", reopenSnap.MonthView.ManualTodos)
	}
	if len(reopenSnap.MonthView.InProgress) != 1 || !reopenSnap.MonthView.InProgress[0].Waiting {
		t.Fatalf("重开后随来随办 Waiting 状态丢失: %+v", reopenSnap.MonthView.InProgress)
	}
	if tp, ip := CountEdgeStripTasks(reopenSnap.MonthView); tp != 0 || ip != 0 {
		t.Fatalf("等待中事项重开后仍应不占红/黄格: got (%d, %d), want (0, 0)", tp, ip)
	}
}
