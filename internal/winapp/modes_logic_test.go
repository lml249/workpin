package winapp

import (
	"math"
	"strings"
	"testing"
	"time"

	"workpin/internal/config"
	"workpin/internal/core"
)

func TestComputeEdgeRects(t *testing.T) {
	tests := []struct {
		name         string
		work         WorkRect
		side         string
		expandedW    int32
		expandedH    int32
		stripW       int32
		stripH       int32
		stripOffsetY int32
		y            int32
		wantExpanded WorkRect
		wantCollapse WorkRect
	}{
		{
			name:         "主屏右侧贴边正常居中",
			work:         WorkRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040},
			side:         "right",
			expandedW:    348,
			expandedH:    620,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            200,
			wantExpanded: WorkRect{Left: 1572, Top: 200, Right: 1920, Bottom: 820},
			wantCollapse: WorkRect{Left: 1908, Top: 256, Right: 1920, Bottom: 376},
		},
		{
			name:         "主屏左侧贴边带左侧任务栏工作区",
			work:         WorkRect{Left: 64, Top: 0, Right: 1920, Bottom: 1080},
			side:         "left",
			expandedW:    348,
			expandedH:    620,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            120,
			wantExpanded: WorkRect{Left: 64, Top: 120, Right: 412, Bottom: 740},
			wantCollapse: WorkRect{Left: 64, Top: 176, Right: 76, Bottom: 296},
		},
		{
			name:         "负坐标左侧副屏左贴边",
			work:         WorkRect{Left: -1920, Top: -120, Right: 0, Bottom: 920},
			side:         "left",
			expandedW:    360,
			expandedH:    600,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            -200, // 超出上界，需夹紧到 work.Top (-120)
			wantExpanded: WorkRect{Left: -1920, Top: -120, Right: -1560, Bottom: 480},
			wantCollapse: WorkRect{Left: -1920, Top: -64, Right: -1908, Bottom: 56},
		},
		{
			name:         "负坐标左侧副屏右贴边且底部越界夹紧",
			work:         WorkRect{Left: -1920, Top: 0, Right: 0, Bottom: 1040},
			side:         "right",
			expandedW:    360,
			expandedH:    600,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            800, // 800+600 > 1040，需夹紧到 440
			wantExpanded: WorkRect{Left: -360, Top: 440, Right: 0, Bottom: 1040},
			wantCollapse: WorkRect{Left: -12, Top: 496, Right: 0, Bottom: 616},
		},
		{
			name:         "小分辨率屏幕宽高溢出自动裁剪",
			work:         WorkRect{Left: 0, Top: 0, Right: 320, Bottom: 500},
			side:         "right",
			expandedW:    400,
			expandedH:    620,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            50,
			wantExpanded: WorkRect{Left: 0, Top: 0, Right: 320, Bottom: 500},
			wantCollapse: WorkRect{Left: 308, Top: 56, Right: 320, Bottom: 176},
		},
		{
			name:         "未知方向默认回落右侧贴边",
			work:         WorkRect{Left: 0, Top: 0, Right: 1366, Bottom: 728},
			side:         "",
			expandedW:    348,
			expandedH:    600,
			stripW:       12,
			stripH:       120,
			stripOffsetY: 56,
			y:            60,
			wantExpanded: WorkRect{Left: 1018, Top: 60, Right: 1366, Bottom: 660},
			wantCollapse: WorkRect{Left: 1354, Top: 116, Right: 1366, Bottom: 236},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			exp, col := ComputeEdgeRects(tc.work, tc.side, tc.expandedW, tc.expandedH, tc.stripW, tc.stripH, tc.stripOffsetY, tc.y)
			if exp != tc.wantExpanded {
				t.Fatalf("expanded = %+v, want %+v", exp, tc.wantExpanded)
			}
			if col != tc.wantCollapse {
				t.Fatalf("collapsed = %+v, want %+v", col, tc.wantCollapse)
			}
		})
	}
}

func TestComputeEdgeStripSlots(t *testing.T) {
	tests := []struct {
		name         string
		todayPending int
		inProgress   int
		wantSlots    [4]EdgeSlotColor
		wantOverflow bool
	}{
		{
			name:         "0红0黄全绿无溢出",
			todayPending: 0,
			inProgress:   0,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "1红0黄",
			todayPending: 1,
			inProgress:   0,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "2红0黄",
			todayPending: 2,
			inProgress:   0,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "0红1黄",
			todayPending: 0,
			inProgress:   1,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotYellow, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "1红1黄",
			todayPending: 1,
			inProgress:   1,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotYellow, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "2红2黄满格无溢出",
			todayPending: 2,
			inProgress:   2,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotYellow, EdgeSlotYellow},
			wantOverflow: false,
		},
		{
			name:         "3红2黄红优先并溢出",
			todayPending: 3,
			inProgress:   2,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotRed, EdgeSlotYellow},
			wantOverflow: true,
		},
		{
			name:         "4红1黄全红并溢出",
			todayPending: 4,
			inProgress:   1,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotRed, EdgeSlotRed},
			wantOverflow: true,
		},
		{
			name:         "5红0黄全红并溢出",
			todayPending: 5,
			inProgress:   0,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotRed, EdgeSlotRed},
			wantOverflow: true,
		},
		{
			name:         "负数安全兜底",
			todayPending: -3,
			inProgress:   -2,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow: false,
		},
		{
			name:         "红负黄正安全兜底",
			todayPending: -1,
			inProgress:   5,
			wantSlots:    [4]EdgeSlotColor{EdgeSlotYellow, EdgeSlotYellow, EdgeSlotYellow, EdgeSlotYellow},
			wantOverflow: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeEdgeStripSlots(tc.todayPending, tc.inProgress)
			if got.Slots != tc.wantSlots {
				t.Fatalf("Slots = %+v, want %+v", got.Slots, tc.wantSlots)
			}
			if got.Overflow != tc.wantOverflow {
				t.Fatalf("Overflow = %v, want %v", got.Overflow, tc.wantOverflow)
			}
		})
	}
}

func TestCountEdgeStripTasks(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name             string
		mv               *core.MonthView
		wantTodayPending int
		wantInProgress   int
		wantSlots        [4]EdgeSlotColor
		wantOverflow     bool
	}{
		{
			name:             "nil视图返回零计数且全绿",
			mv:               nil,
			wantTodayPending: 0,
			wantInProgress:   0,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow:     false,
		},
		{
			name: "仅有无截止日未完成临时待办计入红格",
			mv: &core.MonthView{
				ManualTodos: []core.ManualTodoView{
					{ID: "todo_1", Title: "整理会议纪要", Done: false},
					{ID: "todo_2", Title: "回复邮件", Done: false},
				},
			},
			wantTodayPending: 2,
			wantInProgress:   0,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow:     false,
		},
		{
			name: "仅有未来截止日未完成临时待办计入红格",
			mv: &core.MonthView{
				ManualTodos: []core.ManualTodoView{
					{ID: "todo_future", Title: "准备下周汇报材料", DueDate: strPtr("2026-12-10"), Done: false},
				},
			},
			wantTodayPending: 1,
			wantInProgress:   0,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow:     false,
		},
		{
			name: "已完成临时待办不计入红格",
			mv: &core.MonthView{
				ManualTodos: []core.ManualTodoView{
					{ID: "todo_done_1", Title: "归档周报", Done: true},
					{ID: "todo_done_2", Title: "确认行程", DueDate: strPtr("2026-11-30"), Done: true, IsDueToday: true},
				},
			},
			wantTodayPending: 0,
			wantInProgress:   0,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow:     false,
		},
		{
			name: "带截止日今日到期或逾期临时待办按ID去重仅计一次",
			mv: &core.MonthView{
				TodayFocus: []core.TaskItemView{
					{Kind: core.ItemKindTodo, TodoID: "todo_due", Title: "提交月度总结", Status: core.StatusPending, IsDueToday: true},
					{Kind: core.ItemKindTodo, TodoID: "todo_over", Title: "补交报销单", Status: core.StatusPending, IsOverdue: true},
				},
				ManualTodos: []core.ManualTodoView{
					{ID: "todo_due", Title: "提交月度总结", DueDate: strPtr("2026-11-30"), Done: false, IsDueToday: true},
					{ID: "todo_over", Title: "补交报销单", DueDate: strPtr("2026-11-28"), Done: false, IsOverdue: true},
					// 无 ID 且已标记到期/逾期的防御性去重
					{ID: "", Title: "无ID到期项", DueDate: strPtr("2026-11-30"), Done: false, IsDueToday: true},
				},
			},
			wantTodayPending: 2,
			wantInProgress:   0,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotGreen, EdgeSlotGreen},
			wantOverflow:     false,
		},
		{
			name: "混合场景周期任务与临时待办及进行中精准计数并触发溢出",
			mv: &core.MonthView{
				TodayFocus: []core.TaskItemView{
					{Kind: core.ItemKindTask, TaskID: "task_1", Title: "核对月度考勤", Status: core.StatusPending},
					{Kind: core.ItemKindTask, TaskID: "task_done", Title: "已完成的今日任务", Status: core.StatusDone},
					{Kind: core.ItemKindTodo, TodoID: "todo_due", Title: "发送项目进度表", Status: core.StatusPending, IsDueToday: true},
				},
				ManualTodos: []core.ManualTodoView{
					{ID: "todo_due", Title: "发送项目进度表", DueDate: strPtr("2026-11-30"), Done: false, IsDueToday: true},
					{ID: "todo_nodue", Title: "更新通讯录", Done: false},
					{ID: "todo_done", Title: "预订会议室", Done: true},
				},
				InProgress: []core.TaskItemView{
					{Kind: core.ItemKindTask, TaskID: "prog_1", Title: "整理季度文档", Status: core.StatusInProgress},
					{Kind: core.ItemKindTask, TaskID: "prog_2", Title: "汇总部门计划", Status: core.StatusPending},
					{Kind: core.ItemKindTask, TaskID: "prog_done", Title: "已完成项", Status: core.StatusDone},
				},
				PrevMonthUnfinished: []core.PrevUnfinishedItem{
					{FromMonth: "2026-10", FromKey: "prev_1", TaskID: "prev_1", Title: "上月遗留项"},
				},
				Upcoming: []core.TaskItemView{
					{Kind: core.ItemKindTask, TaskID: "up_1", Title: "下周例会", Status: core.StatusPending},
				},
				WaitingDeps: []core.TaskItemView{
					{Kind: core.ItemKindTask, TaskID: "wait_1", Title: "等待上游确认", Status: core.StatusPending},
				},
				Completed: []core.TaskItemView{
					{Kind: core.ItemKindTask, TaskID: "comp_1", Title: "已完成归档", Status: core.StatusDone},
				},
			},
			// 红: task_1 + todo_due(去重) + todo_nodue = 3；黄: prog_1 + prog_2 = 2；总计 5 > 4 溢出
			wantTodayPending: 3,
			wantInProgress:   2,
			wantSlots:        [4]EdgeSlotColor{EdgeSlotRed, EdgeSlotRed, EdgeSlotRed, EdgeSlotYellow},
			wantOverflow:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			todayPending, inProgress := CountEdgeStripTasks(tc.mv)
			if todayPending != tc.wantTodayPending || inProgress != tc.wantInProgress {
				t.Fatalf("CountEdgeStripTasks() = (%d, %d), want (%d, %d)",
					todayPending, inProgress, tc.wantTodayPending, tc.wantInProgress)
			}
			got := ComputeEdgeStripSlots(todayPending, inProgress)
			if got.Slots != tc.wantSlots {
				t.Fatalf("ComputeEdgeStripSlots(%d, %d).Slots = %+v, want %+v",
					todayPending, inProgress, got.Slots, tc.wantSlots)
			}
			if got.Overflow != tc.wantOverflow {
				t.Fatalf("ComputeEdgeStripSlots(%d, %d).Overflow = %v, want %v",
					todayPending, inProgress, got.Overflow, tc.wantOverflow)
			}
		})
	}
}

func TestFormatTaskMeta(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	datePtr := func(y int, m time.Month, d int) *core.Date {
		dt := core.NewDate(y, m, d)
		return &dt
	}

	tests := []struct {
		name     string
		item     core.TaskItemView
		wantText string
		wantTone TaskMetaTone
	}{
		{
			name: "窗口期内启用每日提醒展示窗口期内与起止区间而非今日到期",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "月度报表汇总",
				Status:        core.StatusInProgress,
				DailyRemind:   true,
				IsInWindow:    true,
				IsDueToday:    true,
				IsOverdue:     false,
				ScheduledDate: datePtr(2026, 11, 10),
				WindowStart:   datePtr(2026, 11, 10),
				WindowEnd:     datePtr(2026, 11, 30),
			},
			wantText: "窗口期内 · 11-10~11-30",
			wantTone: TaskMetaToneAccent,
		},
		{
			name: "窗口已逾期展示已逾期与起止区间",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "季度资料归档",
				Status:        core.StatusPending,
				IsInWindow:    false,
				IsOverdue:     true,
				ScheduledDate: datePtr(2026, 11, 10),
				WindowStart:   datePtr(2026, 11, 10),
				WindowEnd:     datePtr(2026, 11, 30),
			},
			wantText: "已逾期 · 11-10~11-30",
			wantTone: TaskMetaToneDanger,
		},
		{
			name: "非窗口普通今日到期展示今日到期与计划日",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "发送月度通知",
				Status:        core.StatusPending,
				IsInWindow:    false,
				IsDueToday:    true,
				ScheduledDate: datePtr(2026, 11, 30),
			},
			wantText: "今日到期 · 11-30",
			wantTone: TaskMetaToneDanger,
		},
		{
			name: "已完成任务保留完成日期与步骤进度",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "考勤核对",
				Status:        core.StatusDone,
				CompletedAt:   strPtr("2026-11-29T10:30:00+08:00"),
				ScheduledDate: datePtr(2026, 11, 30),
				Steps: []core.StepView{
					{ID: "s1", Text: "导出记录", Done: true},
					{ID: "s2", Text: "确认签字", Done: true},
				},
			},
			wantText: "已完成 11-29 · 11-30 · 步骤 2/2",
			wantTone: TaskMetaToneSuccess,
		},
		{
			name: "等待前置任务直接返回等待原因",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "后继分析表",
				Status:        core.StatusPending,
				WaitingReason: "等待「前置数据核对」完成",
			},
			wantText: "等待「前置数据核对」完成",
			wantTone: TaskMetaToneWarn,
		},
		{
			name: "本月无触发日任务返回跳过原因",
			item: core.TaskItemView{
				Kind:               core.ItemKindTask,
				Title:              "月底核销",
				Status:             core.StatusPending,
				NoTriggerThisMonth: true,
				NoTriggerReason:    "本月无 31 日，已跳过",
			},
			wantText: "本月无 31 日，已跳过",
			wantTone: TaskMetaToneDisabled,
		},
		{
			name: "步骤与推迟标记共存",
			item: core.TaskItemView{
				Kind:          core.ItemKindTask,
				Title:         "整理部门计划",
				Status:        core.StatusInProgress,
				IsInWindow:    true,
				WindowStart:   datePtr(2026, 11, 10),
				WindowEnd:     datePtr(2026, 11, 30),
				SnoozedUntil:  strPtr("2026-11-30T15:00:00+08:00"),
				Steps: []core.StepView{
					{ID: "s1", Text: "收集草案", Done: true},
					{ID: "s2", Text: "汇总提交", Done: false},
				},
			},
			wantText: "窗口期内 · 11-10~11-30 · 步骤 1/2 · 已推迟",
			wantTone: TaskMetaToneAccent,
		},
		{
			name: "今日静默与默认兜底",
			item: core.TaskItemView{
				Kind:      core.ItemKindTask,
				Title:     "常规巡检",
				Status:    core.StatusPending,
				MutedDate: strPtr("2026-11-30"),
			},
			wantText: "今日静默",
			wantTone: TaskMetaToneMuted,
		},
		{
			name: "无元信息时回落点击展开详情",
			item: core.TaskItemView{
				Kind:   core.ItemKindTask,
				Title:  "空白任务",
				Status: core.StatusPending,
			},
			wantText: "点击展开详情",
			wantTone: TaskMetaToneMuted,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotTone := FormatTaskMeta(tc.item)
			if gotText != tc.wantText || gotTone != tc.wantTone {
				t.Fatalf("FormatTaskMeta() = (%q, %v), want (%q, %v)", gotText, gotTone, tc.wantText, tc.wantTone)
			}
		})
	}
}

func TestComputeEdgeStripClientRect(t *testing.T) {
	tests := []struct {
		name             string
		clientW, clientH int32
		side             string
		stripW, stripH   int32
		offsetY          int32
		want             WorkRect
	}{
		{
			name:    "右贴边正常窗口",
			clientW: 348, clientH: 620,
			side: "right", stripW: 12, stripH: 120, offsetY: 56,
			want: WorkRect{Left: 336, Top: 56, Right: 348, Bottom: 176},
		},
		{
			name:    "左贴边正常窗口",
			clientW: 348, clientH: 620,
			side: "left", stripW: 12, stripH: 120, offsetY: 56,
			want: WorkRect{Left: 0, Top: 56, Right: 12, Bottom: 176},
		},
		{
			name:    "矮窗口纵向向上夹紧",
			clientW: 348, clientH: 150,
			side: "right", stripW: 12, stripH: 120, offsetY: 56,
			want: WorkRect{Left: 336, Top: 30, Right: 348, Bottom: 150},
		},
		{
			name:    "极端极矮窗口短条高大于客户区",
			clientW: 348, clientH: 80,
			side: "left", stripW: 12, stripH: 120, offsetY: 56,
			want: WorkRect{Left: 0, Top: 0, Right: 12, Bottom: 80},
		},
		{
			name:    "负偏移安全归零",
			clientW: 348, clientH: 620,
			side: "right", stripW: 12, stripH: 120, offsetY: -20,
			want: WorkRect{Left: 336, Top: 0, Right: 348, Bottom: 120},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeEdgeStripClientRect(tc.clientW, tc.clientH, tc.side, tc.stripW, tc.stripH, tc.offsetY)
			if got != tc.want {
				t.Fatalf("ComputeEdgeStripClientRect = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEdgeEasingAndAnimStep(t *testing.T) {
	if EaseOutCubic(-0.5) != 0 || EaseOutCubic(0) != 0 || EaseOutCubic(1) != 1 || EaseOutCubic(1.5) != 1 {
		t.Fatalf("EaseOutCubic boundary mismatch")
	}
	if EaseInCubic(-0.5) != 0 || EaseInCubic(0) != 0 || EaseInCubic(1) != 1 || EaseInCubic(1.5) != 1 {
		t.Fatalf("EaseInCubic boundary mismatch")
	}
	// 单调递增校验
	prevOut, prevIn := -1.0, -1.0
	for i := 0; i <= 20; i++ {
		x := float64(i) / 20.0
		vo := EaseOutCubic(x)
		vi := EaseInCubic(x)
		if vo < prevOut || vi < prevIn {
			t.Fatalf("easing not monotonic at %v: out=%v in=%v", x, vo, vi)
		}
		prevOut, prevIn = vo, vi
	}
	// 中点特征：EaseOutCubic(0.5) = 0.875 > 0.5；EaseInCubic(0.5) = 0.125 < 0.5
	if math.Abs(EaseOutCubic(0.5)-0.875) > 1e-9 {
		t.Fatalf("EaseOutCubic(0.5) = %v, want 0.875", EaseOutCubic(0.5))
	}
	if math.Abs(EaseInCubic(0.5)-0.125) > 1e-9 {
		t.Fatalf("EaseInCubic(0.5) = %v, want 0.125", EaseInCubic(0.5))
	}

	// 展开过程 0 -> 1（180ms）
	p0, done0 := ComputeEdgeAnimStep(0, 1, 0, 180)
	if p0 != 0 || done0 {
		t.Fatalf("expand t=0: got (%v, %v), want (0, false)", p0, done0)
	}
	pHalf, doneHalf := ComputeEdgeAnimStep(0, 1, 90, 180)
	if doneHalf || math.Abs(pHalf-0.875) > 1e-6 {
		t.Fatalf("expand t=90ms: got (%v, %v), want (~0.875, false)", pHalf, doneHalf)
	}
	pEnd, doneEnd := ComputeEdgeAnimStep(0, 1, 180, 180)
	if pEnd != 1 || !doneEnd {
		t.Fatalf("expand t=180ms: got (%v, %v), want (1, true)", pEnd, doneEnd)
	}

	// 展开中途反向收起 0.6 -> 0（满程 140ms -> 缩放时长 84ms）
	revC, revCDone := ComputeEdgeAnimStep(0.6, 0, 42, 140)
	// t = 0.5 -> EaseInCubic(0.5) = 0.125 -> 0.6 + (-0.6)*0.125 = 0.525
	if revCDone || math.Abs(revC-0.525) > 1e-6 {
		t.Fatalf("reverse collapse mid: got (%v, %v), want (~0.525, false)", revC, revCDone)
	}
	revCEnd, revCEndDone := ComputeEdgeAnimStep(0.6, 0, 84, 140)
	if revCEnd != 0 || !revCEndDone {
		t.Fatalf("reverse collapse end: got (%v, %v), want (0, true)", revCEnd, revCEndDone)
	}

	// 收起中途反向展开 0.4 -> 1.0（满程 180ms -> 缩放时长 108ms）
	revE, revEDone := ComputeEdgeAnimStep(0.4, 1.0, 54, 180)
	// t = 0.5 -> EaseOutCubic(0.5) = 0.875 -> 0.4 + 0.6*0.875 = 0.925
	if revEDone || math.Abs(revE-0.925) > 1e-6 {
		t.Fatalf("reverse expand mid: got (%v, %v), want (~0.925, false)", revE, revEDone)
	}

	// 已达目标直接完成
	sameP, sameDone := ComputeEdgeAnimStep(1.0, 1.0, 10, 180)
	if sameP != 1.0 || !sameDone {
		t.Fatalf("already at target: got (%v, %v), want (1, true)", sameP, sameDone)
	}
}

func TestComputeEdgeSlideGeometry(t *testing.T) {
	tests := []struct {
		name      string
		clientW   int32
		clientH   int32
		side      string
		p         float64
		wantPanel WorkRect
		wantSrcX  int32
	}{
		{
			name:      "右贴边 p=0",
			clientW:   348,
			clientH:   620,
			side:      "right",
			p:         0.0,
			wantPanel: WorkRect{Left: 348, Top: 0, Right: 348, Bottom: 620},
			wantSrcX:  0,
		},
		{
			name:      "右贴边 p=0.5",
			clientW:   348,
			clientH:   620,
			side:      "right",
			p:         0.5,
			wantPanel: WorkRect{Left: 174, Top: 0, Right: 348, Bottom: 620},
			wantSrcX:  0,
		},
		{
			name:      "右贴边 p=1.0",
			clientW:   348,
			clientH:   620,
			side:      "right",
			p:         1.0,
			wantPanel: WorkRect{Left: 0, Top: 0, Right: 348, Bottom: 620},
			wantSrcX:  0,
		},
		{
			name:      "左贴边 p=0",
			clientW:   348,
			clientH:   620,
			side:      "left",
			p:         0.0,
			wantPanel: WorkRect{Left: 0, Top: 0, Right: 0, Bottom: 620},
			wantSrcX:  348,
		},
		{
			name:      "左贴边 p=0.5",
			clientW:   348,
			clientH:   620,
			side:      "left",
			p:         0.5,
			wantPanel: WorkRect{Left: 0, Top: 0, Right: 174, Bottom: 620},
			wantSrcX:  174,
		},
		{
			name:      "左贴边 p=1.0",
			clientW:   348,
			clientH:   620,
			side:      "left",
			p:         1.0,
			wantPanel: WorkRect{Left: 0, Top: 0, Right: 348, Bottom: 620},
			wantSrcX:  0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			panel, srcX := ComputeEdgeSlideGeometry(tc.clientW, tc.clientH, tc.side, tc.p)
			if panel != tc.wantPanel || srcX != tc.wantSrcX {
				t.Fatalf("ComputeEdgeSlideGeometry = (%+v, %d), want (%+v, %d)", panel, srcX, tc.wantPanel, tc.wantSrcX)
			}
		})
	}
}

func TestClampFloatingRect(t *testing.T) {
	tests := []struct {
		name string
		work WorkRect
		x, y int32
		w, h int32
		want WorkRect
	}{
		{
			name: "正常落在工作区内不变",
			work: WorkRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040},
			x:    1200, y: 150, w: 348, h: 620,
			want: WorkRect{Left: 1200, Top: 150, Right: 1548, Bottom: 770},
		},
		{
			name: "拔掉右侧副屏后坐标回落到主屏可见区",
			work: WorkRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040},
			x:    2400, y: 500, w: 348, h: 620,
			want: WorkRect{Left: 1572, Top: 420, Right: 1920, Bottom: 1040},
		},
		{
			name: "拔掉左侧负坐标副屏后回落到主屏左上",
			work: WorkRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040},
			x:    -800, y: -200, w: 348, h: 620,
			want: WorkRect{Left: 0, Top: 0, Right: 348, Bottom: 620},
		},
		{
			name: "窗口大于工作区时裁剪宽高至工作区",
			work: WorkRect{Left: 100, Top: 40, Right: 400, Bottom: 440},
			x:    200, y: 100, w: 500, h: 600,
			want: WorkRect{Left: 100, Top: 40, Right: 400, Bottom: 440},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClampFloatingRect(tc.work, tc.x, tc.y, tc.w, tc.h)
			if got != tc.want {
				t.Fatalf("ClampFloatingRect = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestShouldCollapseEdge(t *testing.T) {
	tests := []struct {
		name  string
		state EdgeGuardState
		want  bool
	}{
		{name: "全部保护态关闭时允许收起", state: EdgeGuardState{}, want: true},
		{name: "鼠标在窗口内禁止收起", state: EdgeGuardState{CursorInside: true}, want: false},
		{name: "底部输入框有焦点禁止收起", state: EdgeGuardState{InputFocused: true}, want: false},
		{name: "IME组字合成中禁止收起", state: EdgeGuardState{IMEComposing: true}, want: false},
		{name: "托盘或右键菜单打开禁止收起", state: EdgeGuardState{MenuOpen: true}, want: false},
		{name: "拖拽窗口过程中禁止收起", state: EdgeGuardState{Dragging: true}, want: false},
		{name: "强提醒脉冲保持期未过禁止收起", state: EdgeGuardState{PulseHoldActive: true}, want: false},
		{
			name: "多保护态叠加禁止收起",
			state: EdgeGuardState{
				CursorInside:    true,
				InputFocused:    true,
				PulseHoldActive: true,
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldCollapseEdge(tc.state); got != tc.want {
				t.Fatalf("ShouldCollapseEdge(%+v) = %v, want %v", tc.state, got, tc.want)
			}
		})
	}
}

func TestClampOpacityByte(t *testing.T) {
	tests := []struct {
		name    string
		opacity float64
		want    byte
	}{
		{name: "下界0.75映射为191", opacity: 0.75, want: 191},
		{name: "0.85映射为217", opacity: 0.85, want: 217},
		{name: "默认0.95映射为242", opacity: 0.95, want: 242},
		{name: "上界1.0映射为255", opacity: 1.0, want: 255},
		{name: "过小0.1夹紧至191", opacity: 0.1, want: 191},
		{name: "负数夹紧至191", opacity: -0.5, want: 191},
		{name: "超大1.5夹紧至255", opacity: 1.5, want: 255},
		{name: "NaN回落安全值242", opacity: math.NaN(), want: 242},
		{name: "Inf回落安全值242", opacity: math.Inf(1), want: 242},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClampOpacityByte(tc.opacity); got != tc.want {
				t.Fatalf("ClampOpacityByte(%v) = %d, want %d", tc.opacity, got, tc.want)
			}
		})
	}
}

func TestSingleInstanceIdentityNormalization(t *testing.T) {
	a := `C:\Users\Alice\WorkPin\`
	b := `c:/users/alice/workpin`
	c := `C:\Users\Bob\WorkPin`

	ma := SingleInstanceMutexName(a)
	mb := SingleInstanceMutexName(b)
	mc := SingleInstanceMutexName(c)

	if !strings.HasPrefix(ma, `Local\WorkPin_SingleInstance_`) {
		t.Fatalf("unexpected mutex prefix: %q", ma)
	}
	if len(ma) != len(`Local\WorkPin_SingleInstance_`)+16 {
		t.Fatalf("unexpected mutex length: %d (%q)", len(ma), ma)
	}
	if ma != mb {
		t.Fatalf("expected equivalent dirs to share mutex name: %q != %q", ma, mb)
	}
	if ma == mc {
		t.Fatalf("expected distinct dirs to isolate mutex name: %q == %q", ma, mc)
	}

	ca := WakeWindowClassName(a)
	cb := WakeWindowClassName(b)
	cc := WakeWindowClassName(c)
	if ca != cb || ca == cc {
		t.Fatalf("unexpected wake window class names: a=%q b=%q c=%q", ca, cb, cc)
	}

	wa := WakeMessageName(a)
	wb := WakeMessageName(b)
	wc := WakeMessageName(c)
	if wa != wb || wa == wc {
		t.Fatalf("unexpected wake message names: a=%q b=%q c=%q", wa, wb, wc)
	}
}

func TestFormatTaskMetaManualRecurring(t *testing.T) {
	d20 := core.NewDate(2026, 12, 20)
	doneAt := "2026-12-20T10:00:00+08:00"
	steps := []core.StepView{
		{ID: "s1", Text: "阶段一", Done: true},
		{ID: "s2", Text: "阶段二", Done: false},
	}

	cases := []struct {
		name     string
		item     core.TaskItemView
		wantText string
		wantTone TaskMetaTone
	}{
		{
			name: "无预约当月随来随办",
			item: core.TaskItemView{
				ScheduleType: config.ScheduleTypeManualRecurring,
				Status:       core.StatusInProgress,
				Steps:        steps,
			},
			wantText: "随来随办 · 步骤 1/2",
			wantTone: TaskMetaToneMuted,
		},
		{
			name: "无预约跨月续办",
			item: core.TaskItemView{
				ScheduleType: config.ScheduleTypeManualRecurring,
				Status:       core.StatusInProgress,
				IsCrossMonth: true,
				SourceMonth:  "2026-11",
				Steps:        steps,
			},
			wantText: "续自 2026-11 · 步骤 1/2",
			wantTone: TaskMetaToneMuted,
		},
		{
			name: "已设预约未到日",
			item: core.TaskItemView{
				ScheduleType:  config.ScheduleTypeManualRecurring,
				Status:        core.StatusInProgress,
				ScheduledDate: &d20,
				Steps:         steps,
			},
			wantText: "待 12-20 提醒 · 步骤 1/2",
			wantTone: TaskMetaToneAccent,
		},
		{
			name: "预约日今日到期",
			item: core.TaskItemView{
				ScheduleType:  config.ScheduleTypeManualRecurring,
				Status:        core.StatusInProgress,
				ScheduledDate: &d20,
				IsDueToday:    true,
				Steps:         steps,
			},
			wantText: "今日到期 · 12-20 · 步骤 1/2",
			wantTone: TaskMetaToneDanger,
		},
		{
			name: "预约日已逾期",
			item: core.TaskItemView{
				ScheduleType:  config.ScheduleTypeManualRecurring,
				Status:        core.StatusInProgress,
				ScheduledDate: &d20,
				IsOverdue:     true,
				Steps:         steps,
			},
			wantText: "已逾期 · 12-20 · 步骤 1/2",
			wantTone: TaskMetaToneDanger,
		},
		{
			name: "等待中（无预约日）",
			item: core.TaskItemView{
				ScheduleType: config.ScheduleTypeManualRecurring,
				Status:       core.StatusInProgress,
				Waiting:      true,
				Steps:        steps,
			},
			wantText: "等待中 · 步骤 1/2",
			wantTone: TaskMetaToneWarn,
		},
		{
			name: "等待中（带原预约日）",
			item: core.TaskItemView{
				ScheduleType:  config.ScheduleTypeManualRecurring,
				Status:        core.StatusInProgress,
				Waiting:       true,
				ScheduledDate: &d20,
				Steps:         steps,
			},
			wantText: "等待中 · 12-20 · 步骤 1/2",
			wantTone: TaskMetaToneWarn,
		},
		{
			name: "已完成",
			item: core.TaskItemView{
				ScheduleType: config.ScheduleTypeManualRecurring,
				Status:       core.StatusDone,
				CompletedAt:  &doneAt,
			},
			wantText: "已完成 12-20",
			wantTone: TaskMetaToneSuccess,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotTone := FormatTaskMeta(tc.item)
			if gotText != tc.wantText || gotTone != tc.wantTone {
				t.Fatalf("FormatTaskMeta = (%q, %v), want (%q, %v)", gotText, gotTone, tc.wantText, tc.wantTone)
			}
		})
	}
}

func TestCountEdgeStripTasksManualRecurringDueDate(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays: map[string]config.YearHolidays{
			"2026": {},
		},
		Tasks: []config.Task{
			{
				ID:       "adhoc_archive",
				Title:    "常规专项建档",
				Schedule: config.Schedule{Type: config.ScheduleTypeManualRecurring},
			},
		},
	}
	st := core.NewEmptyState()
	t10 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	k, err := core.CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次A", t10)
	if err != nil {
		t.Fatalf("CreateManualInstance failed: %v", err)
	}
	eval := core.NewRuleEvaluator(cfg)

	// 无预约日、未等待：属于当前干活区，计入黄格（todayPending=0, inProgress=1）。
	mvActive := eval.Evaluate(t10, st)
	if tp, ip := CountEdgeStripTasks(mvActive); tp != 0 || ip != 1 {
		t.Fatalf("active manual instance CountEdgeStripTasks = (%d, %d), want (0, 1)", tp, ip)
	}

	// 预约未来提醒日（2026-12-20 未到）：免占黄格与红格（todayPending=0, inProgress=0）。
	if err := core.SetManualInstanceDueDate(st, "2026-12", k, "2026-12-20", t10); err != nil {
		t.Fatalf("SetManualInstanceDueDate failed: %v", err)
	}
	mvBefore := eval.Evaluate(time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local), st)
	if tp, ip := CountEdgeStripTasks(mvBefore); tp != 0 || ip != 0 {
		t.Fatalf("12-15 future scheduled CountEdgeStripTasks = (%d, %d), want (0, 0)", tp, ip)
	}

	// 到 20 日当天：升入 TodayFocus，自动计入红格（todayPending=1, inProgress=0）。
	mvDue := eval.Evaluate(time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local), st)
	if tp, ip := CountEdgeStripTasks(mvDue); tp != 1 || ip != 0 {
		t.Fatalf("12-20 due CountEdgeStripTasks = (%d, %d), want (1, 0)", tp, ip)
	}
}

func TestPartitionWaitingItemsAndEdgeStripConsistency(t *testing.T) {
	cfg := &config.Config{
		SchemaVersion: 1,
		Settings:      config.DefaultSettings(),
		Holidays: map[string]config.YearHolidays{
			"2026": {},
		},
		Tasks: []config.Task{
			{
				ID:       "adhoc_archive",
				Title:    "常规专项建档",
				Schedule: config.Schedule{Type: config.ScheduleTypeManualRecurring},
			},
		},
	}
	st := core.NewEmptyState()
	t10 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)

	// 1. 随来随办实例：active / waiting / future-scheduled
	kActive, _ := core.CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次A", t10)
	kWaiting, _ := core.CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次B", t10)
	kFuture, _ := core.CreateManualInstance(cfg, st, "2026-12", "adhoc_archive", "批次C", t10)
	if _, err := core.ToggleManualInstanceWaiting(st, "2026-12", kWaiting, t10); err != nil {
		t.Fatalf("ToggleManualInstanceWaiting failed: %v", err)
	}
	if err := core.SetManualInstanceDueDate(st, "2026-12", kFuture, "2026-12-20", t10); err != nil {
		t.Fatalf("SetManualInstanceDueDate failed: %v", err)
	}

	// 2. 临时待办：active / waiting / done
	tdActive, _ := core.AddManualTodo(st, "当前待办", nil, t10)
	tdWaiting, _ := core.AddManualTodo(st, "等待外部反馈", nil, t10)
	tdDone, _ := core.AddManualTodo(st, "已完成待办", nil, t10)
	if _, err := core.ToggleManualTodoWaiting(st, tdWaiting.ID, t10); err != nil {
		t.Fatalf("ToggleManualTodoWaiting failed: %v", err)
	}
	if _, err := core.ToggleManualTodo(st, tdDone.ID, t10); err != nil {
		t.Fatalf("ToggleManualTodo failed: %v", err)
	}

	eval := core.NewRuleEvaluator(cfg)
	mv := eval.Evaluate(time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local), st)
	activeInProg, waitingTasks, activeTodos, waitingTodos := PartitionWaitingItems(mv)

	if len(activeInProg) != 1 || activeInProg[0].InstanceKey != kActive {
		t.Fatalf("activeInProgress = %+v, want only %s", activeInProg, kActive)
	}
	if len(waitingTasks) != 2 {
		t.Fatalf("waitingTasks len = %d, want 2 (waiting + future-scheduled)", len(waitingTasks))
	}
	if len(activeTodos) != 2 || activeTodos[0].ID != tdActive.ID || activeTodos[1].ID != tdDone.ID {
		t.Fatalf("activeTodos = %+v, want [active, done]", activeTodos)
	}
	if len(waitingTodos) != 1 || waitingTodos[0].ID != tdWaiting.ID {
		t.Fatalf("waitingTodos = %+v, want only %s", waitingTodos, tdWaiting.ID)
	}

	// 胶囊计数与分区严格一致：红格=1(active todo)，黄格=1(active inProgress)。
	if tp, ip := CountEdgeStripTasks(mv); tp != 1 || ip != 1 {
		t.Fatalf("12-15 CountEdgeStripTasks = (%d, %d), want (1, 1)", tp, ip)
	}

	// 取消临时待办与随来随办的等待状态：恢复红格 +1、黄格 +1。
	if _, err := core.ToggleManualTodoWaiting(st, tdWaiting.ID, t10); err != nil {
		t.Fatalf("unwait todo failed: %v", err)
	}
	if _, err := core.ToggleManualInstanceWaiting(st, "2026-12", kWaiting, t10); err != nil {
		t.Fatalf("unwait instance failed: %v", err)
	}
	mvUnwait := eval.Evaluate(time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local), st)
	activeInProg2, waitingTasks2, activeTodos2, waitingTodos2 := PartitionWaitingItems(mvUnwait)
	if len(activeInProg2) != 2 || len(waitingTasks2) != 1 || len(activeTodos2) != 3 || len(waitingTodos2) != 0 {
		t.Fatalf("unwait partition mismatch: activeInProg=%d waitingTasks=%d activeTodos=%d waitingTodos=%d",
			len(activeInProg2), len(waitingTasks2), len(activeTodos2), len(waitingTodos2))
	}
	if tp, ip := CountEdgeStripTasks(mvUnwait); tp != 2 || ip != 2 {
		t.Fatalf("unwait CountEdgeStripTasks = (%d, %d), want (2, 2)", tp, ip)
	}

	// 到 20 日当天：kFuture 自动从 waitingTasks 升入 TodayFocus，红格 +1。
	mv20 := eval.Evaluate(time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local), st)
	_, waitingTasks20, _, _ := PartitionWaitingItems(mv20)
	if len(waitingTasks20) != 0 {
		t.Fatalf("12-20 waitingTasks should be empty, got %+v", waitingTasks20)
	}
	if len(mv20.TodayFocus) != 1 || mv20.TodayFocus[0].InstanceKey != kFuture {
		t.Fatalf("12-20 TodayFocus should contain %s, got %+v", kFuture, mv20.TodayFocus)
	}
	if tp, ip := CountEdgeStripTasks(mv20); tp != 3 || ip != 2 {
		t.Fatalf("12-20 CountEdgeStripTasks = (%d, %d), want (3, 2)", tp, ip)
	}
}

func TestShouldShowTemplateEdit(t *testing.T) {
	vp := WorkRect{Left: 0, Top: 50, Right: 360, Bottom: 500}
	inVP := WorkRect{Left: 16, Top: 120, Right: 280, Bottom: 138}
	clipTop := WorkRect{Left: 16, Top: 40, Right: 280, Bottom: 58}
	clipBot := WorkRect{Left: 16, Top: 490, Right: 280, Bottom: 508}

	if !ShouldShowTemplateEdit(true, false, false, false, inVP, vp) {
		t.Fatalf("expected visible when open and inside viewport")
	}
	if ShouldShowTemplateEdit(false, false, false, false, inVP, vp) {
		t.Fatalf("expected hidden when template drawer closed")
	}
	if ShouldShowTemplateEdit(true, true, false, false, inVP, vp) {
		t.Fatalf("expected hidden when in_progress section collapsed")
	}
	if ShouldShowTemplateEdit(true, false, true, false, inVP, vp) {
		t.Fatalf("expected hidden when edge collapsed")
	}
	if ShouldShowTemplateEdit(true, false, false, true, inVP, vp) {
		t.Fatalf("expected hidden during edge animation")
	}
	if ShouldShowTemplateEdit(true, false, false, false, clipTop, vp) {
		t.Fatalf("expected hidden when partially clipped above viewport top")
	}
	if ShouldShowTemplateEdit(true, false, false, false, clipBot, vp) {
		t.Fatalf("expected hidden when partially clipped below viewport bottom")
	}
	if ShouldShowTemplateEdit(true, false, false, false, WorkRect{}, vp) {
		t.Fatalf("expected hidden for zero input rect")
	}
}
