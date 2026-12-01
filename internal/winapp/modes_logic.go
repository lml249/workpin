package winapp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"workpin/internal/config"
	"workpin/internal/core"
)

// WorkRect 表示跨平台的屏幕工作区或窗口矩形（支持多屏负坐标）。
type WorkRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// Width 返回矩形宽度（非负）。
func (r WorkRect) Width() int32 {
	if r.Right <= r.Left {
		return 0
	}
	return r.Right - r.Left
}

// Height 返回矩形高度（非负）。
func (r WorkRect) Height() int32 {
	if r.Bottom <= r.Top {
		return 0
	}
	return r.Bottom - r.Top
}

// EdgeGuardState 描述贴边自动收起时的交互保护状态。
// 任意一项为 true 时均应保持展开，防止误收打断用户操作。
type EdgeGuardState struct {
	CursorInside    bool // 光标仍在贴纸窗口区域内
	InputFocused    bool // 底部临时待办 EDIT 输入框持有焦点
	IMEComposing    bool // 输入法正在组字合成
	MenuOpen        bool // 托盘菜单或右键菜单处于打开状态
	Dragging        bool // 正在拖拽移动或调整窗口大小
	PulseHoldActive bool // 提醒触发后的强保持期尚未结束
}

// ShouldCollapseEdge 决定贴边模式在延迟到期后是否允许自动收起。
// 仅当全部 6 类保护态均为 false 时返回 true。
func ShouldCollapseEdge(state EdgeGuardState) bool {
	if state.CursorInside ||
		state.InputFocused ||
		state.IMEComposing ||
		state.MenuOpen ||
		state.Dragging ||
		state.PulseHoldActive {
		return false
	}
	return true
}

// EdgeSlotColor 表示贴边短条单个切片格的语义颜色。
type EdgeSlotColor int

const (
	EdgeSlotGreen  EdgeSlotColor = iota // 空闲绿
	EdgeSlotYellow                      // 本月进行中黄
	EdgeSlotRed                         // 今日重点/逾期红
)

// EdgeStripState 描述贴边 4 格彩色切片短条的状态。
type EdgeStripState struct {
	Slots    [4]EdgeSlotColor
	Overflow bool
}

// TaskMetaTone 表示任务卡片元信息的语义色调。
type TaskMetaTone int

const (
	TaskMetaToneMuted TaskMetaTone = iota
	TaskMetaToneDisabled
	TaskMetaToneAccent
	TaskMetaToneSuccess
	TaskMetaToneWarn
	TaskMetaToneDanger
)

// FormatTaskMeta 格式化任务卡片元信息文案与语义色调。
// 状态优先级：已完成 > 已逾期 > 窗口期内 > 今日到期；日期优先展示完整窗口区间，避免窗口期每日提醒误报「今日到期」或隐藏结束日。
func FormatTaskMeta(item core.TaskItemView) (string, TaskMetaTone) {
	var parts []string
	tone := TaskMetaToneMuted

	if item.WaitingReason != "" {
		return item.WaitingReason, TaskMetaToneWarn
	}
	if item.NoTriggerThisMonth && item.NoTriggerReason != "" {
		return item.NoTriggerReason, TaskMetaToneDisabled
	}
	dateHandled := false
	if item.Status == core.StatusDone {
		if item.CompletedAt != nil && len(*item.CompletedAt) >= 10 {
			parts = append(parts, "已完成 "+(*item.CompletedAt)[5:10])
		} else {
			parts = append(parts, "已完成")
		}
		tone = TaskMetaToneSuccess
	} else if item.ScheduleType == config.ScheduleTypeManualRecurring {
		if item.Waiting {
			parts = append(parts, "等待中")
			tone = TaskMetaToneWarn
		} else if item.ScheduledDate != nil && !item.IsOverdue && !item.IsDueToday {
			parts = append(parts, "待 "+item.ScheduledDate.String()[5:]+" 提醒")
			tone = TaskMetaToneAccent
			dateHandled = true
		} else if item.IsOverdue {
			parts = append(parts, "已逾期")
			tone = TaskMetaToneDanger
		} else if item.IsDueToday {
			parts = append(parts, "今日到期")
			tone = TaskMetaToneDanger
		} else if item.IsCrossMonth && item.SourceMonth != "" {
			parts = append(parts, "续自 "+item.SourceMonth)
		} else {
			parts = append(parts, "随来随办")
		}
	} else if item.IsOverdue {
		parts = append(parts, "已逾期")
		tone = TaskMetaToneDanger
	} else if item.IsInWindow {
		parts = append(parts, "窗口期内")
		tone = TaskMetaToneAccent
	} else if item.IsDueToday {
		parts = append(parts, "今日到期")
		tone = TaskMetaToneDanger
	}

	if !dateHandled {
		if item.WindowStart != nil && item.WindowEnd != nil {
			parts = append(parts, item.WindowStart.String()[5:]+"~"+item.WindowEnd.String()[5:])
		} else if item.ScheduledDate != nil {
			parts = append(parts, item.ScheduledDate.String()[5:])
		}
	}

	if len(item.Steps) > 0 {
		doneCnt := 0
		for _, st := range item.Steps {
			if st.Done {
				doneCnt++
			}
		}
		parts = append(parts, fmt.Sprintf("步骤 %d/%d", doneCnt, len(item.Steps)))
	}

	if item.SnoozedUntil != nil && *item.SnoozedUntil != "" {
		parts = append(parts, "已推迟")
	} else if item.MutedDate != nil && *item.MutedDate != "" {
		parts = append(parts, "今日静默")
	}

	if len(parts) == 0 {
		return "点击展开详情", tone
	}
	return strings.Join(parts, " · "), tone
}

// FormatManualInstanceTitle 格式化随来随办实例显示标题（模板名 · 备注/批次）。
func FormatManualInstanceTitle(title, note string) string {
	return core.FormatTaskDisplayTitle(title, note)
}

// ShouldShowTemplateEdit 判断随来随办内联备注 EDIT 控件在当前视口与窗口状态下是否应当显示。
// 仅当抽屉展开、区块未折叠、窗口未处于贴边收起/动画期、且输入框完整落在可滚动视口内时返回 true，防止原生子控件穿透顶栏或底栏。
func ShouldShowTemplateEdit(templateOpen, sectionCollapsed, edgeCollapsed, edgeAnimActive bool, inputRect, viewport WorkRect) bool {
	if !templateOpen || sectionCollapsed || edgeCollapsed || edgeAnimActive {
		return false
	}
	if inputRect.Width() <= 0 || inputRect.Height() <= 0 {
		return false
	}
	if viewport.Width() <= 0 || viewport.Height() <= 0 {
		return false
	}
	return inputRect.Top >= viewport.Top && inputRect.Bottom <= viewport.Bottom
}

// IsManualInstanceDeferredWaiting 判断一条随来随办实例是否属于免打扰「等待中」态：
// 未完成且（手动标记等待中，或已预约未来提醒日且尚未到期）。
func IsManualInstanceDeferredWaiting(item core.TaskItemView) bool {
	if item.Status == core.StatusDone || item.ScheduleType != config.ScheduleTypeManualRecurring {
		return false
	}
	if item.Waiting {
		return true
	}
	return item.ScheduledDate != nil && !item.IsDueToday && !item.IsOverdue
}

// PartitionWaitingItems 将 MonthView 中的进行中任务与临时待办按「当前干活区 / 等待中区」严格分流，
// 确保主贴纸界面分区与贴边 4 格胶囊红/黄格计数 100% 一致。
func PartitionWaitingItems(mv *core.MonthView) (
	activeInProgress []core.TaskItemView,
	waitingTasks []core.TaskItemView,
	activeTodos []core.ManualTodoView,
	waitingTodos []core.ManualTodoView,
) {
	if mv == nil {
		return nil, nil, nil, nil
	}
	for _, it := range mv.InProgress {
		if IsManualInstanceDeferredWaiting(it) {
			waitingTasks = append(waitingTasks, it)
		} else {
			activeInProgress = append(activeInProgress, it)
		}
	}
	for _, td := range mv.ManualTodos {
		if !td.Done && td.Waiting {
			waitingTodos = append(waitingTodos, td)
		} else {
			activeTodos = append(activeTodos, td)
		}
	}
	return activeInProgress, waitingTasks, activeTodos, waitingTodos
}

// CountEdgeStripTasks 统计贴边 4 格短条所需的今日待处理数（红格）与本月进行中数（黄格）。
// 红格合并 TodayFocus 未完成非等待项与未完成非等待临时待办（ManualTodos，与 TodayFocus 中到期/逾期临时待办按 TodoID 去重）；
// 黄格统计 InProgress 未完成且非免打扰等待态（非等待中、非预约未来日期的随来随办）项；
// 凡归入「等待中」分区的项均既不占红格也不占黄格，且不计入 PrevMonthUnfinished、Upcoming、WaitingDeps、Completed。
func CountEdgeStripTasks(mv *core.MonthView) (todayPending, inProgress int) {
	if mv == nil {
		return 0, 0
	}

	var seenTodoIDs map[string]struct{}
	for _, it := range mv.TodayFocus {
		if it.Status == core.StatusDone || it.Waiting {
			continue
		}
		todayPending++
		if it.Kind == core.ItemKindTodo && it.TodoID != "" {
			if seenTodoIDs == nil {
				seenTodoIDs = make(map[string]struct{})
			}
			seenTodoIDs[it.TodoID] = struct{}{}
		}
	}

	for _, td := range mv.ManualTodos {
		if td.Done || td.Waiting {
			continue
		}
		if td.ID != "" {
			if _, ok := seenTodoIDs[td.ID]; ok {
				continue
			}
		} else if td.IsDueToday || td.IsOverdue {
			continue
		}
		todayPending++
	}

	for _, it := range mv.InProgress {
		if it.Status == core.StatusDone || IsManualInstanceDeferredWaiting(it) {
			continue
		}
		inProgress++
	}

	return todayPending, inProgress
}

// ComputeEdgeStripSlots 根据今日待处理数与本月进行中数计算 4 格切片颜色（从上到下：红 -> 黄 -> 绿）及溢出标记。
func ComputeEdgeStripSlots(todayPending, inProgress int) EdgeStripState {
	if todayPending < 0 {
		todayPending = 0
	}
	if inProgress < 0 {
		inProgress = 0
	}

	redSlots := todayPending
	if redSlots > 4 {
		redSlots = 4
	}
	yellowSlots := inProgress
	if yellowSlots > 4-redSlots {
		yellowSlots = 4 - redSlots
	}

	var st EdgeStripState
	for i := 0; i < 4; i++ {
		switch {
		case i < redSlots:
			st.Slots[i] = EdgeSlotRed
		case i < redSlots+yellowSlots:
			st.Slots[i] = EdgeSlotYellow
		default:
			st.Slots[i] = EdgeSlotGreen
		}
	}
	st.Overflow = (todayPending + inProgress) > 4
	return st
}

// ComputeEdgeStripClientRect 计算贴边短条在主窗口客户区坐标系中的精确矩形（含矮窗口夹紧）。
func ComputeEdgeStripClientRect(clientW, clientH int32, side string, stripW, stripH, offsetY int32) WorkRect {
	if clientW <= 0 || clientH <= 0 {
		return WorkRect{}
	}

	w := stripW
	if w < 1 {
		w = 1
	}
	if w > clientW {
		w = clientW
	}

	h := stripH
	if h < 1 {
		h = 1
	}

	var top, bottom int32
	if h >= clientH {
		top = 0
		bottom = clientH
	} else {
		top = offsetY
		if top < 0 {
			top = 0
		}
		if top+h > clientH {
			top = clientH - h
		}
		bottom = top + h
	}

	normSide := strings.ToLower(strings.TrimSpace(side))
	if normSide == "left" {
		return WorkRect{
			Left:   0,
			Top:    top,
			Right:  w,
			Bottom: bottom,
		}
	}
	return WorkRect{
		Left:   clientW - w,
		Top:    top,
		Right:  clientW,
		Bottom: bottom,
	}
}

// EaseOutCubic 返回三次缓出曲线值 1 - (1-t)^3（用于展开动画）。
func EaseOutCubic(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1.0 - t
	return 1.0 - u*u*u
}

// EaseInCubic 返回三次缓入曲线值 t^3（用于收起动画）。
func EaseInCubic(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * t
}

// ComputeEdgeAnimStep 计算贴边滑出/收起动画在当前耗时下的进度 curP ∈ [0,1] 及是否完成。
// 支持任意中途反向无缝折返：时长按 fullDurationMS * |targetP - startP| 缩放。
func ComputeEdgeAnimStep(startP, targetP float64, elapsedMS, fullDurationMS float64) (curP float64, done bool) {
	if startP < 0 {
		startP = 0
	} else if startP > 1 {
		startP = 1
	}
	if targetP < 0 {
		targetP = 0
	} else if targetP > 1 {
		targetP = 1
	}

	dist := math.Abs(targetP - startP)
	if dist <= 1e-6 || fullDurationMS <= 0 {
		return targetP, true
	}

	dur := fullDurationMS * dist
	if elapsedMS <= 0 {
		return startP, false
	}
	if elapsedMS >= dur {
		return targetP, true
	}

	t := elapsedMS / dur
	var eased float64
	if targetP > startP {
		eased = EaseOutCubic(t)
	} else {
		eased = EaseInCubic(t)
	}

	curP = startP + (targetP-startP)*eased
	if curP < 0 {
		curP = 0
	} else if curP > 1 {
		curP = 1
	}
	return curP, false
}

// ComputeEdgeSlideGeometry 根据滑出进度 p ∈ [0,1] 计算当前可见面板矩形及离屏快照源 X 偏移。
func ComputeEdgeSlideGeometry(clientW, clientH int32, side string, p float64) (panelRc WorkRect, srcX int32) {
	if clientW <= 0 || clientH <= 0 {
		return WorkRect{}, 0
	}
	if p < 0 {
		p = 0
	} else if p > 1 {
		p = 1
	}

	w := int32(math.Round(float64(clientW) * p))
	if w < 0 {
		w = 0
	}
	if w > clientW {
		w = clientW
	}

	normSide := strings.ToLower(strings.TrimSpace(side))
	if normSide == "left" {
		return WorkRect{
			Left:   0,
			Top:    0,
			Right:  w,
			Bottom: clientH,
		}, clientW - w
	}

	return WorkRect{
		Left:   clientW - w,
		Top:    0,
		Right:  clientW,
		Bottom: clientH,
	}, 0
}

// ComputeEdgeRects 根据目标屏幕工作区与贴边方向，计算左/右贴边展开矩形与收起态短条屏幕矩形。
// 完整支持多屏负坐标、同侧任务栏工作区，并在分辨率缩小或拔屏时自动夹紧防丢窗。
func ComputeEdgeRects(work WorkRect, side string, expandedW, expandedH, stripW, stripH, stripOffsetY, y int32) (expanded, collapsed WorkRect) {
	workW := work.Width()
	workH := work.Height()
	if workW <= 0 || workH <= 0 {
		// 极端异常工作区兜底，防止产出负尺寸矩形
		if expandedW < 1 {
			expandedW = 1
		}
		if expandedH < 1 {
			expandedH = 1
		}
		exp := WorkRect{Left: work.Left, Top: work.Top, Right: work.Left + expandedW, Bottom: work.Top + expandedH}
		stripClient := ComputeEdgeStripClientRect(exp.Width(), exp.Height(), side, stripW, stripH, stripOffsetY)
		col := WorkRect{
			Left:   exp.Left + stripClient.Left,
			Top:    exp.Top + stripClient.Top,
			Right:  exp.Left + stripClient.Right,
			Bottom: exp.Top + stripClient.Bottom,
		}
		return exp, col
	}

	if expandedW < 1 {
		expandedW = 1
	}
	if expandedW > workW {
		expandedW = workW
	}

	if expandedH < 1 {
		expandedH = 1
	}
	if expandedH > workH {
		expandedH = workH
	}

	// 将垂直坐标夹紧到可见工作区，避免标题栏或底部越界
	clampedY := y
	maxTop := work.Bottom - expandedH
	if clampedY < work.Top {
		clampedY = work.Top
	}
	if clampedY > maxTop {
		clampedY = maxTop
	}

	normSide := strings.ToLower(strings.TrimSpace(side))
	if normSide == "left" {
		expanded = WorkRect{
			Left:   work.Left,
			Top:    clampedY,
			Right:  work.Left + expandedW,
			Bottom: clampedY + expandedH,
		}
	} else {
		// 默认右贴边
		expanded = WorkRect{
			Left:   work.Right - expandedW,
			Top:    clampedY,
			Right:  work.Right,
			Bottom: clampedY + expandedH,
		}
	}

	stripClient := ComputeEdgeStripClientRect(expanded.Width(), expanded.Height(), normSide, stripW, stripH, stripOffsetY)
	collapsed = WorkRect{
		Left:   expanded.Left + stripClient.Left,
		Top:    expanded.Top + stripClient.Top,
		Right:  expanded.Left + stripClient.Right,
		Bottom: expanded.Top + stripClient.Bottom,
	}
	return expanded, collapsed
}

// ClampFloatingRect 对悬浮置顶或贴桌面模式窗口进行位置与尺寸裁剪，
// 确保拔屏或分辨率变化后窗口与标题栏始终完全位于可见工作区内。
func ClampFloatingRect(work WorkRect, x, y, w, h int32) WorkRect {
	workW := work.Width()
	workH := work.Height()
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if workW > 0 && w > workW {
		w = workW
	}
	if workH > 0 && h > workH {
		h = workH
	}

	cx := x
	cy := y
	if workW > 0 {
		maxX := work.Right - w
		if cx < work.Left {
			cx = work.Left
		}
		if cx > maxX {
			cx = maxX
		}
	}
	if workH > 0 {
		maxY := work.Bottom - h
		if cy < work.Top {
			cy = work.Top
		}
		if cy > maxY {
			cy = maxY
		}
	}

	return WorkRect{
		Left:   cx,
		Top:    cy,
		Right:  cx + w,
		Bottom: cy + h,
	}
}

// ClampOpacityByte 将逻辑透明度 [0.75, 1.0] 映射为 Win32 SetLayeredWindowAttributes 字节值 [191, 255]。
// 非法值或越界值会被安全夹紧，绝不产生不可见透明窗口。
func ClampOpacityByte(opacity float64) byte {
	if math.IsNaN(opacity) || math.IsInf(opacity, 0) {
		return 242 // 默认 0.95 对应的安全值
	}
	if opacity < 0.75 {
		opacity = 0.75
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	v := int(math.Round(opacity * 255.0))
	if v < 191 {
		return 191
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// dataDirHash16 将数据目录路径规范化后计算稳定的 16 位十六进制 SHA-256 摘要，
// 保证同一目录（忽略大小写与尾部斜杠差异）生成一致标识，不同目录严格隔离。
func dataDirHash16(dataDir string) string {
	norm := strings.TrimSpace(dataDir)
	if norm != "" {
		// 同时兼容 Windows 反斜杠与 Unix 斜杠，便于跨平台单测与 Windows 运行一致
		norm = strings.ReplaceAll(norm, "\\", "/")
		norm = filepath.Clean(norm)
		norm = strings.ReplaceAll(norm, "\\", "/")
		norm = strings.TrimRight(norm, "/")
		norm = strings.ToLower(norm)
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8])
}

// SingleInstanceMutexName 构造同目录唯一的会话级 Windows 互斥锁名称。
func SingleInstanceMutexName(dataDir string) string {
	return `Local\WorkPin_SingleInstance_` + dataDirHash16(dataDir)
}

// WakeWindowClassName 构造与数据目录绑定的稳定窗口类名，供副实例 FindWindowW 精准定位主实例。
func WakeWindowClassName(dataDir string) string {
	return "WorkPinStickyWindow_" + dataDirHash16(dataDir)
}

// WakeMessageName 构造与数据目录绑定的 RegisterWindowMessageW 唤醒消息名。
func WakeMessageName(dataDir string) string {
	return "WorkPin_WakeUp_" + dataDirHash16(dataDir)
}
