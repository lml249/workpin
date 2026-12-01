//go:build windows

package winapp

import (
	"math"
	"strings"
	"time"
	"unsafe"

	"workpin/internal/config"
	"workpin/internal/core"
)

const (
	edgeStripLogicalW      = 12
	edgeStripLogicalH      = 120
	edgeAnimIntervalMS     = 10
	edgeExpandDurationMS   = 180.0
	edgeCollapseDurationMS = 140.0
	edgeHoverExpandDelayMS = 150
	pulseHoldDuration      = 6 * time.Second
)

func (w *StickyWindow) effectiveEdgeSide() string {
	if w.snap.UIState.EdgeSide != "" {
		return w.snap.UIState.EdgeSide
	}
	if w.snap.Settings.EdgeSide != "" {
		return w.snap.Settings.EdgeSide
	}
	return config.EdgeSideRight
}

func (w *StickyWindow) effectiveOpacity() float64 {
	if w.ui.opacityOverride > 0 {
		return w.ui.opacityOverride
	}
	if w.snap.Settings.Opacity > 0 {
		return w.snap.Settings.Opacity
	}
	return 0.95
}

func (w *StickyWindow) autoHideDelayMS() uint32 {
	if w.snap.Settings.AutoHideDelayMS >= 50 {
		return uint32(w.snap.Settings.AutoHideDelayMS)
	}
	return 400
}

func (w *StickyWindow) currentWorkRect() WorkRect {
	if w.hwnd != 0 {
		var wr RECT
		_, _, _ = procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
		if wr.Width() > 0 && wr.Height() > 0 {
			return getMonitorWorkAreaForRect(wr)
		}
	}
	r := getMonitorWorkArea(0)
	return WorkRect{Left: r.Left, Top: r.Top, Right: r.Right, Bottom: r.Bottom}
}

func (w *StickyWindow) expandedSizePx() (int32, int32) {
	ew := w.expandedWidthPx
	eh := w.expandedHeightPx
	if ew <= 0 {
		ew = int32(Scale(DefaultWindowWidth, w.dpi))
	}
	if eh <= 0 {
		eh = int32(Scale(DefaultWindowHeight, w.dpi))
	}
	minW := int32(Scale(MinWindowWidth, w.dpi))
	maxW := int32(Scale(MaxWindowWidth, w.dpi))
	minH := int32(Scale(MinWindowHeight, w.dpi))
	maxH := int32(Scale(MaxWindowHeight, w.dpi))
	if ew < minW {
		ew = minW
	}
	if ew > maxW {
		ew = maxW
	}
	if eh < minH {
		eh = minH
	}
	if eh > maxH {
		eh = maxH
	}
	return ew, eh
}

func (w *StickyWindow) edgeStripMetricsPx() (stripW, stripH, offsetY int32) {
	return int32(Scale(edgeStripLogicalW, w.dpi)),
		int32(Scale(edgeStripLogicalH, w.dpi)),
		int32(Scale(HeaderHeightLogical, w.dpi))
}

func (w *StickyWindow) stripClientRect(clientW, clientH int32) RECT {
	stripW, stripH, offsetY := w.edgeStripMetricsPx()
	return workRectToRECT(ComputeEdgeStripClientRect(clientW, clientH, w.effectiveEdgeSide(), stripW, stripH, offsetY))
}

func (w *StickyWindow) clearWindowRegion() {
	if w.hwnd == 0 {
		return
	}
	_, _, _ = procSetWindowRgn.Call(w.hwnd, 0, 1)
}

func (w *StickyWindow) applyCollapsedRegion() {
	if w.hwnd == 0 {
		return
	}
	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}
	stripRc := w.stripClientRect(rc.Width(), rc.Height())
	rgn, _, _ := procCreateRectRgn.Call(
		uintptr(stripRc.Left), uintptr(stripRc.Top),
		uintptr(stripRc.Right), uintptr(stripRc.Bottom),
	)
	if rgn == 0 {
		return
	}
	ok, _, _ := procSetWindowRgn.Call(w.hwnd, rgn, 1)
	if ok == 0 {
		// 仅在 SetWindowRgn 失败时释放 Region；成功后所有权归系统，绝不可 DeleteObject。
		_, _, _ = procDeleteObject.Call(rgn)
	}
}

func (w *StickyWindow) applyAnimRegion(stripRc, panelRc RECT) {
	if w.hwnd == 0 {
		return
	}
	rgn, _, _ := procCreateRectRgn.Call(
		uintptr(stripRc.Left), uintptr(stripRc.Top),
		uintptr(stripRc.Right), uintptr(stripRc.Bottom),
	)
	if rgn == 0 {
		return
	}
	if panelRc.Width() > 0 && panelRc.Height() > 0 {
		panelRgn, _, _ := procCreateRectRgn.Call(
			uintptr(panelRc.Left), uintptr(panelRc.Top),
			uintptr(panelRc.Right), uintptr(panelRc.Bottom),
		)
		if panelRgn != 0 {
			_, _, _ = procCombineRgn.Call(rgn, rgn, panelRgn, RGN_OR)
			_, _, _ = procDeleteObject.Call(panelRgn)
		}
	}
	ok, _, _ := procSetWindowRgn.Call(w.hwnd, rgn, 0)
	if ok == 0 {
		_, _, _ = procDeleteObject.Call(rgn)
	}
}

func (w *StickyWindow) beginHighResTimer() {
	if w.timerPeriodActive {
		return
	}
	_, _, _ = procTimeBeginPeriod.Call(1)
	w.timerPeriodActive = true
}

func (w *StickyWindow) endHighResTimer() {
	if !w.timerPeriodActive {
		return
	}
	_, _, _ = procTimeEndPeriod.Call(1)
	w.timerPeriodActive = false
}

func (w *StickyWindow) shouldAnimateEdge() bool {
	if ret, _, _ := procGetSystemMetrics.Call(SM_REMOTESESSION); ret != 0 {
		return false
	}
	var enabled int32 = 1
	ok, _, _ := procSystemParametersInfoW.Call(
		SPI_GETCLIENTAREAANIMATION,
		0,
		uintptr(unsafe.Pointer(&enabled)),
		0,
	)
	if ok != 0 && enabled == 0 {
		return false
	}
	return true
}

func (w *StickyWindow) applyOpacity() {
	if w.hwnd == 0 {
		return
	}
	mode := w.effectiveMode()
	exStyle, _, _ := procGetWindowLongPtrW.Call(w.hwnd, GWL_EXSTYLE)
	if mode == config.WindowModePinTop {
		if exStyle&WS_EX_LAYERED == 0 {
			_, _, _ = procSetWindowLongPtrW.Call(w.hwnd, GWL_EXSTYLE, exStyle|WS_EX_LAYERED)
		}
		alpha := ClampOpacityByte(w.effectiveOpacity())
		_, _, _ = procSetLayeredWindowAttributes.Call(w.hwnd, 0, uintptr(alpha), LWA_ALPHA)
		return
	}
	// edge_hide 与 desktop_pin 模式彻底移除 WS_EX_LAYERED，避免 DWM 额外合成开销
	if exStyle&WS_EX_LAYERED != 0 {
		_, _, _ = procSetWindowLongPtrW.Call(w.hwnd, GWL_EXSTYLE, exStyle&^WS_EX_LAYERED)
	}
}

// applyWindowMode 应用三种窗口形态（edge_hide / pin_top / desktop_pin）的样式、Z 序与几何约束。
func (w *StickyWindow) applyWindowMode(mode string, fromUser bool) {
	if w.hwnd == 0 {
		return
	}

	// desktop_pin 前置检测 Explorer 桌面窗口，缺失时安全降级回 edge_hide，严禁 SetParent 跨进程挂载。
	if mode == config.WindowModeDesktopPin {
		shellWnd, _, _ := procGetShellWindow.Call()
		if shellWnd == 0 {
			mode = config.WindowModeEdgeHide
			if !w.snap.ReadOnlyRepair {
				if snap, err := w.ctrl.UpdateUIState(func(st *core.UIState) {
					st.WindowMode = config.WindowModeEdgeHide
				}); err == nil {
					w.snap = snap
				}
			}
			w.showToast("未检测到桌面窗口，已安全回落至贴边模式", true)
		}
	}

	// 清理可能残留的贴边动画、收起定时器与松键抑制标志
	w.stopEdgeTimers()
	w.suppressNextLButtonUp = false

	// 确保移除 WS_MINIMIZEBOX，且始终为 WS_EX_TOOLWINDOW（不占任务栏）
	style, _, _ := procGetWindowLongPtrW.Call(w.hwnd, GWL_STYLE)
	newStyle := style &^ WS_MINIMIZEBOX
	if newStyle != style {
		_, _, _ = procSetWindowLongPtrW.Call(w.hwnd, GWL_STYLE, newStyle)
	}

	exStyle, _, _ := procGetWindowLongPtrW.Call(w.hwnd, GWL_EXSTYLE)
	newEx := exStyle | WS_EX_TOOLWINDOW
	switch mode {
	case config.WindowModeEdgeHide:
		newEx = (newEx | WS_EX_TOPMOST) &^ WS_EX_LAYERED
	case config.WindowModePinTop:
		newEx |= WS_EX_TOPMOST | WS_EX_LAYERED
	case config.WindowModeDesktopPin:
		newEx &^= WS_EX_TOPMOST | WS_EX_LAYERED
	}
	if newEx != exStyle {
		_, _, _ = procSetWindowLongPtrW.Call(w.hwnd, GWL_EXSTYLE, newEx)
	}

	var wr RECT
	_, _, _ = procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
	work := w.currentWorkRect()
	ew, eh := w.expandedSizePx()
	stripW, stripH, offsetY := w.edgeStripMetricsPx()

	switch mode {
	case config.WindowModeEdgeHide:
		w.desktopTempFront = false
		w.ui.edgeCollapsed = false
		w.ui.edgeStripHovered = false
		w.edgeAnimP = 1.0
		w.clearWindowRegion()
		w.syncEditVisibility(true)
		exp, _ := ComputeEdgeRects(work, w.effectiveEdgeSide(), ew, eh, stripW, stripH, offsetY, wr.Top)
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, HWND_TOPMOST,
			uintptr(exp.Left), uintptr(exp.Top), uintptr(exp.Width()), uintptr(exp.Height()),
			SWP_NOACTIVATE|SWP_FRAMECHANGED,
		)
		w.applyOpacity()
		if fromUser {
			w.showToast("已切换：贴边自动隐藏", false)
		}
		// 切入贴边模式后启动防误收检查，光标不在窗口内时自动收起
		w.scheduleEdgeCollapseCheck()

	case config.WindowModePinTop:
		w.desktopTempFront = false
		w.ui.edgeCollapsed = false
		w.ui.edgeStripHovered = false
		w.edgeAnimP = 1.0
		w.clearWindowRegion()
		w.syncEditVisibility(true)
		clamped := ClampFloatingRect(work, wr.Left, wr.Top, ew, eh)
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, HWND_TOPMOST,
			uintptr(clamped.Left), uintptr(clamped.Top), uintptr(clamped.Width()), uintptr(clamped.Height()),
			SWP_NOACTIVATE|SWP_FRAMECHANGED,
		)
		w.applyOpacity()
		if fromUser {
			w.showToast("已切换：悬浮置顶", false)
		}

	case config.WindowModeDesktopPin:
		w.ui.edgeCollapsed = false
		w.ui.edgeStripHovered = false
		w.edgeAnimP = 1.0
		w.clearWindowRegion()
		w.syncEditVisibility(true)
		clamped := ClampFloatingRect(work, wr.Left, wr.Top, ew, eh)
		insertAfter := HWND_BOTTOM
		if w.desktopTempFront {
			insertAfter = HWND_NOTOPMOST
		}
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, insertAfter,
			uintptr(clamped.Left), uintptr(clamped.Top), uintptr(clamped.Width()), uintptr(clamped.Height()),
			SWP_NOACTIVATE|SWP_FRAMECHANGED,
		)
		w.applyOpacity()
		if fromUser {
			w.showToast("已切换：贴桌面背景", false)
		}
	}

	w.invalidate()
}

// switchMode 持久化并立即应用目标窗口模式。
func (w *StickyWindow) switchMode(next string, fromUser bool) {
	if !w.snap.ReadOnlyRepair {
		snap, err := w.ctrl.UpdateUIState(func(st *core.UIState) {
			st.WindowMode = next
		})
		w.snap = snap
		if err != nil && fromUser {
			w.showToast("保存模式失败："+err.Error(), true)
		}
	} else {
		w.snap.UIState.WindowMode = next
	}
	w.applyWindowMode(next, fromUser)
}

func (w *StickyWindow) stopEdgeTimers() {
	if w.hwnd != 0 {
		_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHideID)
		_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeAnimID)
		_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHoverExpandID)
	}
	w.edgeHoverExpandActive = false
	w.edgeAnimActive = false
	w.endHighResTimer()
}

func (w *StickyWindow) isCursorInWindow() bool {
	if w.hwnd == 0 {
		return false
	}
	var pt POINT
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ok == 0 {
		return false
	}
	var wr RECT
	_, _, _ = procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
	if wr.Width() <= 0 || wr.Height() <= 0 {
		return false
	}

	if w.effectiveMode() == config.WindowModeEdgeHide {
		stripLocal := w.stripClientRect(wr.Width(), wr.Height())
		stripScreen := RECT{
			Left:   wr.Left + stripLocal.Left,
			Top:    wr.Top + stripLocal.Top,
			Right:  wr.Left + stripLocal.Right,
			Bottom: wr.Top + stripLocal.Bottom,
		}
		if w.edgeAnimActive {
			if stripScreen.Contains(pt.X, pt.Y) {
				return true
			}
			panelWork, _ := ComputeEdgeSlideGeometry(wr.Width(), wr.Height(), w.effectiveEdgeSide(), w.edgeAnimP)
			panelScreen := RECT{
				Left:   wr.Left + panelWork.Left,
				Top:    wr.Top + panelWork.Top,
				Right:  wr.Left + panelWork.Right,
				Bottom: wr.Top + panelWork.Bottom,
			}
			return panelScreen.Contains(pt.X, pt.Y)
		}
		if w.ui.edgeCollapsed {
			return stripScreen.Contains(pt.X, pt.Y)
		}
	}
	return wr.Contains(pt.X, pt.Y)
}

func (w *StickyWindow) currentEdgeGuardState() EdgeGuardState {
	focusHwnd, _, _ := procGetFocus.Call()
	editFocused := w.ui.inputFocused ||
		w.ui.tplInputFocused ||
		(w.editHwnd != 0 && focusHwnd == w.editHwnd) ||
		(w.tplEditHwnd != 0 && focusHwnd == w.tplEditHwnd)
	return EdgeGuardState{
		CursorInside:    w.isCursorInWindow(),
		InputFocused:    editFocused,
		IMEComposing:    w.imeComposing,
		MenuOpen:        w.menuOpen,
		Dragging:        w.dragging,
		PulseHoldActive: !w.pulseHoldUntil.IsZero() && time.Now().Before(w.pulseHoldUntil),
	}
}

func (w *StickyWindow) scheduleEdgeCollapseCheck() {
	if w.hwnd == 0 || w.effectiveMode() != config.WindowModeEdgeHide || w.ui.edgeCollapsed {
		return
	}
	_, _, _ = procSetTimer.Call(w.hwnd, timerEdgeHideID, uintptr(w.autoHideDelayMS()), 0)
}

func (w *StickyWindow) onEdgeHideTimer() {
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHideID)
	if w.effectiveMode() != config.WindowModeEdgeHide || w.ui.edgeCollapsed {
		return
	}
	if !ShouldCollapseEdge(w.currentEdgeGuardState()) {
		return
	}
	w.startEdgeAnimation(true)
}

// expandFromEdge 立即或平滑展开贴边收起的窗口。
func (w *StickyWindow) expandFromEdge(animate bool) {
	if w.hwnd == 0 || w.effectiveMode() != config.WindowModeEdgeHide {
		return
	}
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHideID)
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHoverExpandID)
	w.edgeHoverExpandActive = false
	if !w.ui.edgeCollapsed && !w.edgeAnimActive {
		return
	}
	if !animate {
		w.finishEdgeTransition(false, false)
		return
	}
	if !w.shouldAnimateEdge() {
		w.finishEdgeTransition(false, true)
		return
	}
	// 幂等保护：已在向展开方向播放动画时不再重启，避免压缩剩余缓动时长
	if w.edgeAnimActive && !w.edgeAnimTargetCollapsed {
		return
	}
	w.startEdgeAnimation(false)
}

func (w *StickyWindow) captureAnimSnapshot() {
	if w.hwnd == 0 || w.theme == nil {
		return
	}
	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}
	hdc, _, _ := procGetDC.Call(w.hwnd)
	if hdc == 0 {
		return
	}
	defer procReleaseDC.Call(w.hwnd, hdc)

	if w.animSnap == nil {
		w.animSnap = &BackBuffer{}
	}
	snapDC := w.animSnap.Ensure(hdc, rc.Width(), rc.Height())
	if snapDC == 0 {
		return
	}

	// 使用浅拷贝副本以展开态渲染离屏快照，不污染正式 w.ui.edgeCollapsed
	snapUI := *w.ui
	snapUI.edgeCollapsed = false
	snapUI.edgeStripHovered = false
	snapUI.hoverIdx = -1
	res := renderView(snapDC, w.theme, w.snap, &snapUI, rc)
	if snapUI.scrollY > res.maxScrollY {
		snapUI.scrollY = res.maxScrollY
		w.ui.scrollY = res.maxScrollY
		renderView(snapDC, w.theme, w.snap, &snapUI, rc)
	}
}

func (w *StickyWindow) startEdgeAnimation(targetCollapsed bool) {
	if w.hwnd == 0 {
		return
	}
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHoverExpandID)
	w.edgeHoverExpandActive = false

	if !w.shouldAnimateEdge() {
		w.finishEdgeTransition(targetCollapsed, !targetCollapsed)
		return
	}

	var startP float64
	if w.edgeAnimActive {
		startP = w.edgeAnimP
	} else if w.ui.edgeCollapsed {
		startP = 0.0
	} else {
		startP = 1.0
	}

	targetP := 1.0
	if targetCollapsed {
		targetP = 0.0
	}

	if !w.edgeAnimActive && math.Abs(targetP-startP) <= 1e-6 {
		return
	}

	w.syncEditVisibility(false)

	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	needSnap := !w.edgeAnimActive ||
		w.animSnap == nil ||
		w.animSnap.memDC == 0 ||
		w.animSnap.width != rc.Width() ||
		w.animSnap.height != rc.Height()
	if needSnap {
		w.captureAnimSnapshot()
	}

	if !targetCollapsed {
		w.ui.edgeStripHovered = false
	}

	w.edgeAnimStartP = startP
	w.edgeAnimP = startP
	w.edgeAnimTargetP = targetP
	w.edgeAnimTargetCollapsed = targetCollapsed
	w.edgeAnimStartAt = time.Now()
	w.edgeAnimActive = true

	w.beginHighResTimer()
	timerID, _, _ := procSetTimer.Call(w.hwnd, timerEdgeAnimID, edgeAnimIntervalMS, 0)
	if timerID == 0 {
		// SetTimer 失败时安全回退至瞬时切换，确保释放 timeBeginPeriod(1) 并恢复正确 Region 与 EDIT 状态
		w.finishEdgeTransition(targetCollapsed, !targetCollapsed)
	}
}

func (w *StickyWindow) onEdgeAnimTimer() {
	if !w.edgeAnimActive || w.hwnd == 0 {
		if w.hwnd != 0 {
			_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeAnimID)
		}
		w.endHighResTimer()
		return
	}

	fullDur := edgeExpandDurationMS
	if w.edgeAnimTargetCollapsed {
		fullDur = edgeCollapseDurationMS
	}
	elapsedMS := float64(time.Since(w.edgeAnimStartAt)) / float64(time.Millisecond)
	curP, done := ComputeEdgeAnimStep(w.edgeAnimStartP, w.edgeAnimTargetP, elapsedMS, fullDur)
	w.edgeAnimP = curP

	if done {
		w.finishEdgeTransition(w.edgeAnimTargetCollapsed, !w.edgeAnimTargetCollapsed)
		return
	}

	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}
	stripRc := w.stripClientRect(rc.Width(), rc.Height())
	panelWork, _ := ComputeEdgeSlideGeometry(rc.Width(), rc.Height(), w.effectiveEdgeSide(), curP)
	w.applyAnimRegion(stripRc, workRectToRECT(panelWork))
	_, _, _ = procInvalidateRect.Call(w.hwnd, 0, 0)
	_, _, _ = procUpdateWindow.Call(w.hwnd)
}

func (w *StickyWindow) finishEdgeTransition(collapsed bool, scheduleCollapseIfOutside bool) {
	if w.hwnd == 0 {
		return
	}
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeAnimID)
	_, _, _ = procKillTimer.Call(w.hwnd, timerEdgeHoverExpandID)
	w.edgeHoverExpandActive = false
	w.edgeAnimActive = false
	w.endHighResTimer()
	w.ui.edgeStripHovered = false

	if collapsed {
		w.edgeAnimP = 0.0
		w.ui.edgeCollapsed = true
		w.suppressNextLButtonUp = false
		w.applyCollapsedRegion()
		w.syncEditVisibility(false)
	} else {
		w.edgeAnimP = 1.0
		w.ui.edgeCollapsed = false
		w.clearWindowRegion()
		w.syncEditVisibility(true)
	}
	_, _, _ = procInvalidateRect.Call(w.hwnd, 0, 0)
	_, _, _ = procUpdateWindow.Call(w.hwnd)

	// 仅对用户短条交互触发的展开在完成瞬间检查鼠标是否已移出，避免程序主动唤出（托盘/单实例/浮窗）400ms 自动缩回
	if !collapsed && scheduleCollapseIfOutside && w.effectiveMode() == config.WindowModeEdgeHide && !w.isCursorInWindow() {
		w.scheduleEdgeCollapseCheck()
	}
}

// realignEdgeWindow 在 DPI 变更、分辨率变更或任务栏工作区变化时对齐窗口位置并同步 Region。
func (w *StickyWindow) realignEdgeWindow() {
	if w.hwnd == 0 {
		return
	}
	if w.edgeAnimActive {
		w.finishEdgeTransition(w.edgeAnimTargetCollapsed, !w.edgeAnimTargetCollapsed)
	}

	var wr RECT
	_, _, _ = procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
	work := w.currentWorkRect()
	ew, eh := w.expandedSizePx()

	if w.effectiveMode() == config.WindowModeEdgeHide {
		stripW, stripH, offsetY := w.edgeStripMetricsPx()
		exp, _ := ComputeEdgeRects(work, w.effectiveEdgeSide(), ew, eh, stripW, stripH, offsetY, wr.Top)
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, HWND_TOPMOST,
			uintptr(exp.Left), uintptr(exp.Top), uintptr(exp.Width()), uintptr(exp.Height()),
			SWP_NOACTIVATE,
		)
		if w.ui.edgeCollapsed {
			w.applyCollapsedRegion()
			w.syncEditVisibility(false)
		} else {
			w.clearWindowRegion()
			w.syncEditVisibility(true)
		}
	} else {
		clamped := ClampFloatingRect(work, wr.Left, wr.Top, ew, eh)
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, 0,
			uintptr(clamped.Left), uintptr(clamped.Top), uintptr(clamped.Width()), uintptr(clamped.Height()),
			SWP_NOZORDER|SWP_NOACTIVATE,
		)
	}
	w.lastEditRect = RECT{}
	w.lastTplEditRect = RECT{}
	w.invalidate()
}

func (w *StickyWindow) syncEditVisibility(show bool) {
	if w.editHwnd != 0 {
		if show {
			_, _, _ = procShowWindow.Call(w.editHwnd, SW_SHOW)
		} else {
			_, _, _ = procShowWindow.Call(w.editHwnd, SW_HIDE)
		}
	}
	if !show {
		w.hideTemplateEdit()
	} else {
		w.lastTplEditRect = RECT{}
	}
}

// showAndFocusWindow 响应托盘点击、单实例唤醒或强提醒浮窗「展开贴纸处理」：
// 若隐藏则恢复显示；贴边态立即展开；贴桌面态临时置前以便交互，失焦后自动沉底。
func (w *StickyWindow) showAndFocusWindow(activate bool) {
	if w.hwnd == 0 {
		return
	}
	mode := w.effectiveMode()
	if mode == config.WindowModeDesktopPin {
		w.desktopTempFront = true
		flags := uintptr(SWP_NOMOVE | SWP_NOSIZE | SWP_SHOWWINDOW)
		if !activate {
			flags |= SWP_NOACTIVATE
		}
		// 对处于 HWND_BOTTOM 的非置顶窗口单独传 HWND_NOTOPMOST 不会改变 Z 序；
		// 先短暂切至 HWND_TOPMOST 再切回 HWND_NOTOPMOST 可可靠抬升到普通窗口最前层。
		_, _, _ = procSetWindowPos.Call(w.hwnd, HWND_TOPMOST, 0, 0, 0, 0, flags)
		_, _, _ = procSetWindowPos.Call(w.hwnd, HWND_NOTOPMOST, 0, 0, 0, 0, flags)
	} else {
		sw := uintptr(SW_SHOWNOACTIVATE)
		if activate {
			sw = SW_SHOW
		}
		_, _, _ = procShowWindow.Call(w.hwnd, sw)
	}

	if mode == config.WindowModeEdgeHide {
		w.expandFromEdge(false)
	}
	if activate {
		_, _, _ = procSetForegroundWindow.Call(w.hwnd)
	}
	w.invalidate()
}

func (w *StickyWindow) hideToTray() {
	if w.hwnd == 0 {
		return
	}
	w.suppressNextLButtonUp = false
	if w.edgeAnimActive {
		w.finishEdgeTransition(w.edgeAnimTargetCollapsed, false)
	}
	w.stopEdgeTimers()
	_, _, _ = procShowWindow.Call(w.hwnd, SW_HIDE)
}

func (w *StickyWindow) isVisible() bool {
	if w.hwnd == 0 {
		return false
	}
	ret, _, _ := procIsWindowVisible.Call(w.hwnd)
	return ret != 0
}

// onWindowActivate 在失焦时复位松键抑制标志，并在贴桌面背景模式下自动恢复 HWND_BOTTOM 沉底。
func (w *StickyWindow) onWindowActivate(wp uintptr) {
	if loword(wp) == WA_INACTIVE {
		w.suppressNextLButtonUp = false
		if w.effectiveMode() == config.WindowModeDesktopPin {
			w.desktopTempFront = false
			_, _, _ = procSetWindowPos.Call(
				w.hwnd, HWND_BOTTOM,
				0, 0, 0, 0,
				SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE,
			)
		}
	}
}

// playReminderSound 遵循默认静音原则：仅当 settings.sound_enabled == true 时发声。
func (w *StickyWindow) playReminderSound() {
	if !w.snap.Settings.SoundEnabled {
		return
	}
	soundFile := strings.TrimSpace(w.snap.Settings.SoundFile)
	if soundFile != "" {
		ok, _, _ := procPlaySoundW.Call(
			uintptr(unsafe.Pointer(utf16Ptr(soundFile))),
			0,
			SND_FILENAME|SND_ASYNC|SND_NODEFAULT,
		)
		if ok != 0 {
			return
		}
	}
	_, _, _ = procMessageBeep.Call(MB_OK)
}
