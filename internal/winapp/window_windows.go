//go:build windows

package winapp

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"workpin/internal/config"
	"workpin/internal/core"
)

const (
	stickyWindowClassName = "WorkPinStickyWindowClass"
	editControlID         = 1001
	tplEditControlID      = 1002

	timerToastID           = 1
	timerEdgeHideID        = 2
	timerEdgeAnimID        = 3
	timerConfigPollID      = 4
	timerReminderTickID    = 5
	timerPulseEndID        = 6
	timerEdgeHoverExpandID = 7

	toastDuration        = 2500 * time.Millisecond
	configPollIntervalMS = 2000
	reminderIntervalMS   = 30000
)

var (
	regMu             sync.Mutex
	windowRegistry    = make(map[uintptr]*StickyWindow)
	editRegistry      = make(map[uintptr]*StickyWindow)
	registeredClasses = make(map[string]bool)
	callbackOnce      sync.Once
	stickyProcPtr     uintptr
	editSubclassPtr   uintptr
)

// StickyWindow 封装 WorkPin 原生 Win32 贴纸主窗口、托盘、三态模式与提醒守护消息循环。
type StickyWindow struct {
	ctrl                *Controller
	guard               *SingleInstanceGuard
	autoStartLaunch     bool
	autoStartOverridden bool
	hwnd                    uintptr
	editHwnd                uintptr
	origEditProc            uintptr
	tplEditHwnd             uintptr
	origTplEditProc         uintptr
	dpi                     uint32
	theme                   *GDITheme
	backBuf                 *BackBuffer
	animSnap                *BackBuffer
	tray                    *TrayIcon
	popup                   *ReminderPopupWindow
	ui                      *uiRuntimeState
	snap                    ViewSnapshot
	layout                  layoutResult
	lastEditRect            RECT
	lastTplEditRect         RECT
	tplEditVisible          bool
	focusTplEditOnNextPaint bool
	trackingLeave       bool
	imeComposing        bool
	menuOpen            bool
	dragging            bool
	quitting            bool
	desktopTempFront    bool

	expandedWidthPx         int32
	expandedHeightPx        int32
	edgeAnimActive          bool
	edgeAnimP               float64
	edgeAnimStartP          float64
	edgeAnimTargetP         float64
	edgeAnimTargetCollapsed bool
	edgeAnimStartAt         time.Time
	edgeHoverExpandActive   bool
	suppressNextLButtonUp   bool
	timerPeriodActive       bool

	pulseHoldUntil time.Time
}

// NewStickyWindow 创建一个新的贴纸主窗口实例。
func NewStickyWindow() *StickyWindow {
	return &StickyWindow{
		backBuf:  &BackBuffer{},
		animSnap: &BackBuffer{},
		ui:       newUIRuntimeState(),
	}
}

// Run 兼容旧签名启动贴纸主窗口 Win32 消息循环。
func (w *StickyWindow) Run(ctrl *Controller) error {
	return w.RunWithOptions(ctrl, nil, false)
}

// RunWithOptions 绑定当前 OS 线程并启动贴纸主窗口消息循环（含单实例唤醒、托盘、三态与提醒守护）。
func (w *StickyWindow) RunWithOptions(ctrl *Controller, guard *SingleInstanceGuard, autoStartLaunch bool) error {
	if ctrl == nil {
		return errors.New("controller 不能为空")
	}
	if w.backBuf == nil {
		w.backBuf = &BackBuffer{}
	}
	if w.animSnap == nil {
		w.animSnap = &BackBuffer{}
	}
	if w.ui == nil {
		w.ui = newUIRuntimeState()
	}
	w.ctrl = ctrl
	w.guard = guard
	w.autoStartLaunch = autoStartLaunch
	w.snap = ctrl.Snapshot()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	InitDPIAwareness()

	className := stickyWindowClassName
	if guard != nil {
		className = guard.WindowClass()
	}
	if err := ensureWindowClass(className); err != nil {
		return err
	}

	w.dpi = getWindowDPI(0)
	w.theme = NewGDITheme(w.dpi)

	work := getMonitorWorkArea(0)
	x, y, width, height := w.initialWindowGeometry(work)
	w.expandedWidthPx = width
	w.expandedHeightPx = height

	exStyle := uintptr(WS_EX_TOOLWINDOW)
	mode := w.effectiveMode()
	switch mode {
	case config.WindowModePinTop:
		exStyle |= WS_EX_TOPMOST | WS_EX_LAYERED
	case config.WindowModeEdgeHide:
		exStyle |= WS_EX_TOPMOST
	}
	style := uintptr(WS_POPUP | WS_CLIPCHILDREN | WS_CLIPSIBLINGS)

	hwnd, _, lastErr := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr("WorkPin"))),
		style,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		0, 0, getModuleHandle(), 0,
	)
	if hwnd == 0 {
		w.theme.Destroy()
		return fmt.Errorf("CreateWindowExW 失败: %w", lastErr)
	}

	w.hwnd = hwnd
	registerWindow(hwnd, w)

	// 按窗口所在显示器真实 DPI 校准字体、画刷与尺寸
	if actualDPI := getWindowDPI(hwnd); actualDPI != w.dpi {
		w.dpi = actualDPI
		w.theme.Rebuild(w.dpi)
		_, _, nw, nh := w.initialWindowGeometry(getMonitorWorkArea(hwnd))
		w.expandedWidthPx = nw
		w.expandedHeightPx = nh
	}

	w.createEditControl()
	w.createTemplateEditControl()
	w.popup = NewReminderPopupWindow(w)

	// 初始化系统托盘图标
	w.tray = NewTrayIcon(hwnd)
	w.tray.Add(w.pendingTodayCount())

	// 首次启动按 config.settings.auto_start 尽力同步 HKCU 自启
	if exePath, err := os.Executable(); err == nil {
		_ = SyncInitialAutoStart(w.snap.Settings.AutoStart, w.autoStartOverridden, exePath)
	}

	// 应用窗口模式并显示
	w.applyWindowMode(mode, false)
	if w.autoStartLaunch && mode == config.WindowModeEdgeHide {
		// 开机自启且为贴边模式时：窗口保持展开态几何，通过 SetWindowRgn 静默裁切为收起短条
		w.stopEdgeTimers()
		w.ui.edgeCollapsed = true
		w.ui.edgeStripHovered = false
		w.edgeAnimP = 0.0
		w.syncEditVisibility(false)
		w.applyCollapsedRegion()
		_, _, _ = procShowWindow.Call(hwnd, SW_SHOWNOACTIVATE)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, SW_SHOW)
	}
	_, _, _ = procUpdateWindow.Call(hwnd)
	w.invalidate()

	// 启动轻量后台定时器：2 秒配置轮询 + 30 秒提醒守护
	_, _, _ = procSetTimer.Call(hwnd, timerConfigPollID, configPollIntervalMS, 0)
	_, _, _ = procSetTimer.Call(hwnd, timerReminderTickID, reminderIntervalMS, 0)

	// 程序启动完成时若开启 startup_missed_reminder 则汇总补提醒
	if w.snap.Settings.StartupMissedReminder {
		batchID := "startup:" + time.Now().Format("20060102-150405")
		w.runMissedReminders(batchID)
	}

	var msg MSG
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}

func ensureWindowClass(className string) error {
	callbackOnce.Do(func() {
		stickyProcPtr = windows.NewCallback(stickyWndProc)
		editSubclassPtr = windows.NewCallback(editSubclassProc)
	})

	regMu.Lock()
	defer regMu.Unlock()
	if registeredClasses[className] {
		return nil
	}
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         0,
		LpfnWndProc:   stickyProcPtr,
		HInstance:     getModuleHandle(),
		HCursor:       loadCursor(IDC_ARROW),
		LpszClassName: utf16Ptr(className),
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW(%s) 失败: %w", className, err)
	}
	registeredClasses[className] = true
	return nil
}

func registerWindow(hwnd uintptr, w *StickyWindow) {
	regMu.Lock()
	windowRegistry[hwnd] = w
	regMu.Unlock()
}

func unregisterWindow(hwnd uintptr) {
	regMu.Lock()
	delete(windowRegistry, hwnd)
	regMu.Unlock()
}

func lookupWindow(hwnd uintptr) *StickyWindow {
	regMu.Lock()
	w := windowRegistry[hwnd]
	regMu.Unlock()
	return w
}

func registerEdit(hwnd uintptr, w *StickyWindow) {
	regMu.Lock()
	editRegistry[hwnd] = w
	regMu.Unlock()
}

func unregisterEdit(hwnd uintptr) {
	regMu.Lock()
	delete(editRegistry, hwnd)
	regMu.Unlock()
}

func lookupEdit(hwnd uintptr) *StickyWindow {
	regMu.Lock()
	w := editRegistry[hwnd]
	regMu.Unlock()
	return w
}

func (w *StickyWindow) effectiveMode() string {
	if w.snap.UIState.WindowMode != "" {
		return w.snap.UIState.WindowMode
	}
	if w.snap.Settings.WindowMode != "" {
		return w.snap.Settings.WindowMode
	}
	return config.WindowModeEdgeHide
}

func (w *StickyWindow) pendingTodayCount() int {
	if w.snap.MonthView == nil {
		return 0
	}
	cnt := 0
	for _, it := range w.snap.MonthView.TodayFocus {
		if it.Status != core.StatusDone {
			cnt++
		}
	}
	return cnt
}

func (w *StickyWindow) updateTrayTooltip() {
	if w.tray != nil {
		w.tray.UpdateTooltip(w.pendingTodayCount())
	}
}

func (w *StickyWindow) initialWindowGeometry(work RECT) (x, y, width, height int32) {
	width = int32(Scale(DefaultWindowWidth, w.dpi))
	height = int32(Scale(DefaultWindowHeight, w.dpi))
	if w.snap.UIState.Height > 0 {
		minH := int32(Scale(MinWindowHeight, w.dpi))
		maxH := int32(Scale(MaxWindowHeight, w.dpi))
		h := int32(w.snap.UIState.Height)
		if h < minH {
			h = minH
		}
		if h > maxH {
			h = maxH
		}
		height = h
	}
	workRect := WorkRect{Left: work.Left, Top: work.Top, Right: work.Right, Bottom: work.Bottom}
	if maxH := workRect.Height() - int32(Scale(24, w.dpi)); maxH > 0 && height > maxH {
		height = maxH
	}

	margin := int32(Scale(16, w.dpi))
	x = workRect.Right - width - margin
	y = workRect.Top + (workRect.Height()-height)/2

	if w.snap.UIState.X != 0 || w.snap.UIState.Y != 0 {
		sx := int32(w.snap.UIState.X)
		sy := int32(w.snap.UIState.Y)
		savedWork := getMonitorWorkAreaForRect(RECT{Left: sx, Top: sy, Right: sx + width, Bottom: sy + height})
		clamped := ClampFloatingRect(savedWork, sx, sy, width, height)
		return clamped.Left, clamped.Top, clamped.Width(), clamped.Height()
	}
	clamped := ClampFloatingRect(workRect, x, y, width, height)
	return clamped.Left, clamped.Top, clamped.Width(), clamped.Height()
}

func (w *StickyWindow) createEditControl() {
	editHwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("EDIT"))),
		0,
		WS_CHILD|WS_VISIBLE|ES_LEFT|ES_AUTOHSCROLL,
		0, 0, 100, 20,
		w.hwnd,
		editControlID,
		getModuleHandle(),
		0,
	)
	if editHwnd == 0 {
		return
	}
	w.editHwnd = editHwnd
	registerEdit(editHwnd, w)

	_, _, _ = procSendMessageW.Call(editHwnd, WM_SETFONT, w.theme.FontBody, 1)
	cue := utf16Ptr("输入临时待办，回车添加...")
	_, _, _ = procSendMessageW.Call(editHwnd, EM_SETCUEBANNER, 0, uintptr(unsafe.Pointer(cue)))
	_, _, _ = procSendMessageW.Call(editHwnd, EM_SETMARGINS, EC_LEFTMARGIN|EC_RIGHTMARGIN, 0)

	orig, _, _ := procSetWindowLongPtrW.Call(editHwnd, GWLP_WNDPROC, editSubclassPtr)
	w.origEditProc = orig
}

func (w *StickyWindow) createTemplateEditControl() {
	editHwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("EDIT"))),
		0,
		WS_CHILD|ES_LEFT|ES_AUTOHSCROLL,
		0, 0, 100, 20,
		w.hwnd,
		tplEditControlID,
		getModuleHandle(),
		0,
	)
	if editHwnd == 0 {
		return
	}
	w.tplEditHwnd = editHwnd
	w.tplEditVisible = false
	registerEdit(editHwnd, w)

	_, _, _ = procSendMessageW.Call(editHwnd, WM_SETFONT, w.theme.FontBody, 1)
	cue := utf16Ptr("输入备注或批次号（可选），回车新建...")
	_, _, _ = procSendMessageW.Call(editHwnd, EM_SETCUEBANNER, 0, uintptr(unsafe.Pointer(cue)))
	_, _, _ = procSendMessageW.Call(editHwnd, EM_SETMARGINS, EC_LEFTMARGIN|EC_RIGHTMARGIN, 0)

	orig, _, _ := procSetWindowLongPtrW.Call(editHwnd, GWLP_WNDPROC, editSubclassPtr)
	w.origTplEditProc = orig
}

func (w *StickyWindow) hideTemplateEdit() {
	if w.tplEditHwnd == 0 {
		return
	}
	focusHwnd, _, _ := procGetFocus.Call()
	if focusHwnd == w.tplEditHwnd {
		_, _, _ = procSetFocus.Call(w.hwnd)
		w.ui.tplInputFocused = false
		w.imeComposing = false
	}
	if w.tplEditVisible {
		_, _, _ = procShowWindow.Call(w.tplEditHwnd, SW_HIDE)
		w.tplEditVisible = false
	}
	w.focusTplEditOnNextPaint = false
}

func (w *StickyWindow) syncTemplateEditPosition(rc RECT, viewport RECT) {
	if w.tplEditHwnd == 0 {
		return
	}
	secCollapsed := w.ui != nil && w.ui.collapsedSec["in_progress"]
	shouldShow := ShouldShowTemplateEdit(
		w.ui != nil && w.ui.templateOpen,
		secCollapsed,
		w.ui != nil && w.ui.edgeCollapsed,
		w.edgeAnimActive,
		WorkRect{Left: rc.Left, Top: rc.Top, Right: rc.Right, Bottom: rc.Bottom},
		WorkRect{Left: viewport.Left, Top: viewport.Top, Right: viewport.Right, Bottom: viewport.Bottom},
	)
	if !shouldShow {
		w.hideTemplateEdit()
		return
	}

	if rc != w.lastTplEditRect {
		w.lastTplEditRect = rc
		_, _, _ = procMoveWindow.Call(
			w.tplEditHwnd,
			uintptr(rc.Left),
			uintptr(rc.Top),
			uintptr(max32(1, rc.Width())),
			uintptr(max32(1, rc.Height())),
			1,
		)
	}
	if !w.tplEditVisible {
		_, _, _ = procShowWindow.Call(w.tplEditHwnd, SW_SHOW)
		w.tplEditVisible = true
	}
	if w.focusTplEditOnNextPaint {
		w.focusTplEditOnNextPaint = false
		_, _, _ = procSetFocus.Call(w.tplEditHwnd)
	}
}

func (w *StickyWindow) syncEditPosition(rc RECT) {
	if w.editHwnd == 0 {
		return
	}
	if w.ui.edgeCollapsed || rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}
	if rc == w.lastEditRect {
		return
	}
	w.lastEditRect = rc
	_, _, _ = procMoveWindow.Call(
		w.editHwnd,
		uintptr(rc.Left),
		uintptr(rc.Top),
		uintptr(max32(1, rc.Width())),
		uintptr(max32(1, rc.Height())),
		1,
	)
}

func (w *StickyWindow) invalidate() {
	w.updateTrayTooltip()
	if w.edgeAnimActive {
		return
	}
	if w.hwnd != 0 {
		_, _, _ = procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

func (w *StickyWindow) showToast(text string, isErr bool) {
	w.ui.toastText = text
	w.ui.toastIsError = isErr
	w.ui.toastUntil = time.Now().Add(toastDuration)
	if w.hwnd != 0 {
		_, _, _ = procSetTimer.Call(w.hwnd, timerToastID, uintptr(toastDuration/time.Millisecond), 0)
	}
	w.invalidate()
}

func (w *StickyWindow) submitManualTodo() {
	if w.editHwnd == 0 {
		return
	}
	raw := strings.TrimSpace(getWindowText(w.editHwnd))
	if raw == "" {
		return
	}
	_, snap, err := w.ctrl.AddManualTodo(raw, nil)
	w.snap = snap
	if err != nil {
		w.showToast("添加失败："+err.Error(), true)
		return
	}
	setWindowText(w.editHwnd, "")
	w.ui.collapsedSec["todos"] = false
	w.showToast("已添加临时待办", false)
}

func (w *StickyWindow) resolveSelectedTemplate() (core.TemplateView, bool) {
	if w.snap.MonthView == nil || len(w.snap.MonthView.Templates) == 0 {
		return core.TemplateView{}, false
	}
	templates := w.snap.MonthView.Templates
	if w.ui != nil && w.ui.tplSelectedTaskID != "" {
		for _, tpl := range templates {
			if tpl.TaskID == w.ui.tplSelectedTaskID {
				return tpl, true
			}
		}
	}
	if w.ui != nil {
		w.ui.tplSelectedTaskID = templates[0].TaskID
	}
	return templates[0], true
}

func (w *StickyWindow) submitManualInstance() {
	tpl, ok := w.resolveSelectedTemplate()
	if !ok {
		w.showToast("暂无可用随来随办模板", true)
		return
	}
	note := ""
	if w.tplEditHwnd != 0 {
		note = strings.TrimSpace(getWindowText(w.tplEditHwnd))
	}
	createdKey, snap, err := w.ctrl.CreateManualInstance(tpl.TaskID, note)
	w.snap = snap
	if err != nil {
		w.showToast("新建实例失败："+err.Error(), true)
		return
	}
	if w.tplEditHwnd != 0 {
		setWindowText(w.tplEditHwnd, "")
	}
	w.ui.templateOpen = false
	w.hideTemplateEdit()
	w.ui.expandedTasks[taskStateKey(snap.MonthKey, createdKey)] = true
	w.showToast("已新建："+core.FormatTaskDisplayTitle(tpl.Title, note), false)
}

func (w *StickyWindow) hitTest(x, y int32) int {
	for i := len(w.layout.hits) - 1; i >= 0; i-- {
		if w.layout.hits[i].rect.Contains(x, y) {
			return i
		}
	}
	return -1
}

func (w *StickyWindow) handleClick(x, y int32) {
	idx := w.hitTest(x, y)
	if idx < 0 {
		return
	}
	item := w.layout.hits[idx]

	switch item.kind {
	case hitEdgeTabExpand:
		w.expandFromEdge(true)

	case hitCloseBtn:
		w.hideToTray()

	case hitReloadConfig:
		w.reloadConfigInteractive()

	case hitModeCycle:
		cur := w.effectiveMode()
		next := config.WindowModePinTop
		switch cur {
		case config.WindowModeEdgeHide:
			next = config.WindowModePinTop
		case config.WindowModePinTop:
			next = config.WindowModeDesktopPin
		default:
			next = config.WindowModeEdgeHide
		}
		w.switchMode(next, true)

	case hitOpacity75:
		w.ui.opacityOverride = 0.75
		w.applyOpacity()
		w.invalidate()
	case hitOpacity85:
		w.ui.opacityOverride = 0.85
		w.applyOpacity()
		w.invalidate()
	case hitOpacity95:
		w.ui.opacityOverride = 0.95
		w.applyOpacity()
		w.invalidate()
	case hitOpacity100:
		w.ui.opacityOverride = 1.00
		w.applyOpacity()
		w.invalidate()
	case hitPinLockToggle:
		w.ui.pinLocked = !w.ui.pinLocked
		if w.ui.pinLocked {
			w.showToast("已锁定窗口位置（防误拖）", false)
		} else {
			w.showToast("已解除位置锁定", false)
		}

	case hitPrevUnfinishedToggle:
		w.ui.prevExpanded = !w.ui.prevExpanded
		w.invalidate()

	case hitPrevTransfer:
		_, exists, snap, err := w.ctrl.TransferPrevUnfinished(item.monthKey, item.instanceKey, item.title)
		w.snap = snap
		if err != nil {
			w.showToast("转入失败："+err.Error(), true)
		} else if exists {
			w.showToast("该项已在临时待办中", false)
		} else {
			w.ui.collapsedSec["todos"] = false
			w.showToast("已转入本月临时待办", false)
		}

	case hitSectionToggle:
		w.ui.collapsedSec[item.label] = !w.ui.collapsedSec[item.label]
		w.invalidate()

	case hitTemplateDrawerToggle:
		w.ui.templateOpen = !w.ui.templateOpen
		if w.ui.templateOpen {
			_, _ = w.resolveSelectedTemplate()
			w.focusTplEditOnNextPaint = true
		} else {
			w.hideTemplateEdit()
		}
		w.invalidate()

	case hitTemplateSelect:
		w.ui.tplSelectedTaskID = item.taskID
		w.invalidate()

	case hitTemplateCreate:
		if item.taskID != "" {
			w.ui.tplSelectedTaskID = item.taskID
		}
		w.submitManualInstance()

	case hitTaskToggleExpand:
		k := taskStateKey(item.monthKey, item.instanceKey)
		w.ui.expandedTasks[k] = !w.ui.expandedTasks[k]
		w.invalidate()

	case hitTaskDone:
		snap, err := w.ctrl.ToggleTaskDone(item.monthKey, item.instanceKey)
		w.snap = snap
		if err != nil {
			w.showToast("操作失败："+err.Error(), true)
		} else {
			if w.popup != nil && isTaskDoneInSnapshot(snap, item.monthKey, item.instanceKey) {
				w.popup.DismissInstance(item.monthKey, item.instanceKey)
			}
			w.invalidate()
		}

	case hitStepToggle:
		snap, err := w.ctrl.ToggleStep(item.monthKey, item.instanceKey, item.stepID)
		w.snap = snap
		if err != nil {
			w.showToast("更新步骤失败："+err.Error(), true)
		} else {
			if w.popup != nil && isTaskDoneInSnapshot(snap, item.monthKey, item.instanceKey) {
				w.popup.DismissInstance(item.monthKey, item.instanceKey)
			}
			w.invalidate()
		}

	case hitPathCopy:
		if CopyTextToClipboard(w.hwnd, item.path) {
			w.showToast("已复制路径："+item.path, false)
		} else {
			w.showToast("复制路径到剪贴板失败", true)
		}

	case hitPathOpen:
		opened, notExist := OpenPathInExplorer(item.path)
		if opened {
			w.showToast("已打开目录", false)
		} else if notExist {
			if CopyTextToClipboard(w.hwnd, item.path) {
				w.showToast("路径不存在，已复制到剪贴板", true)
			} else {
				w.showToast("路径不存在："+item.path, true)
			}
		} else {
			if CopyTextToClipboard(w.hwnd, item.path) {
				w.showToast("打开目录失败，已复制路径", true)
			} else {
				w.showToast("打开目录失败", true)
			}
		}

	case hitTaskSnooze1h:
		snap, err := w.ctrl.Snooze(item.monthKey, item.instanceKey, time.Hour)
		w.snap = snap
		if err != nil {
			w.showToast("推迟失败："+err.Error(), true)
		} else {
			w.showToast("已推迟提醒 1 小时", false)
		}

	case hitTaskSnooze2h:
		snap, err := w.ctrl.Snooze(item.monthKey, item.instanceKey, 2*time.Hour)
		w.snap = snap
		if err != nil {
			w.showToast("推迟失败："+err.Error(), true)
		} else {
			w.showToast("已推迟提醒 2 小时", false)
		}

	case hitTaskMuteToday:
		snap, err := w.ctrl.MuteToday(item.monthKey, item.instanceKey)
		w.snap = snap
		if err != nil {
			w.showToast("操作失败："+err.Error(), true)
		} else {
			w.showToast("今日不再提示该任务", false)
		}

	case hitManualSetDueDate:
		snap, err := w.ctrl.SetManualInstanceDueDate(item.monthKey, item.instanceKey, item.label)
		w.snap = snap
		if err != nil {
			w.showToast("设置提醒失败："+err.Error(), true)
		} else {
			if w.popup != nil {
				w.popup.DismissInstance(item.monthKey, item.instanceKey)
			}
			if strings.TrimSpace(item.label) == "" {
				w.showToast("已清除预约提醒", false)
			} else {
				w.showToast("已设提醒："+item.label+"（到期将自动提醒）", false)
			}
		}

	case hitManualToggleWaiting:
		snap, err := w.ctrl.ToggleManualInstanceWaiting(item.monthKey, item.instanceKey)
		w.snap = snap
		if err != nil {
			w.showToast("切换等待状态失败："+err.Error(), true)
		} else if isTaskWaitingInSnapshot(snap, item.monthKey, item.instanceKey) {
			if w.popup != nil {
				w.popup.DismissInstance(item.monthKey, item.instanceKey)
			}
			w.showToast("已设为等待中（不占胶囊提醒）", false)
		} else {
			w.showToast("已恢复办理", false)
		}

	case hitManualDelete:
		snap, err := w.ctrl.DeleteManualInstance(item.monthKey, item.instanceKey)
		w.snap = snap
		if err != nil {
			w.showToast("删除失败："+err.Error(), true)
		} else {
			if w.popup != nil {
				w.popup.DismissInstance(item.monthKey, item.instanceKey)
			}
			delete(w.ui.expandedTasks, taskStateKey(item.monthKey, item.instanceKey))
			w.showToast("已删除："+item.title, false)
		}

	case hitTodoToggle:
		snap, err := w.ctrl.ToggleManualTodo(item.todoID)
		w.snap = snap
		if err != nil {
			w.showToast("更新待办失败："+err.Error(), true)
		} else {
			if w.popup != nil && isTodoDoneInSnapshot(snap, item.todoID) {
				w.popup.DismissTodo(item.todoID)
			}
			w.invalidate()
		}

	case hitTodoWaiting:
		snap, err := w.ctrl.ToggleManualTodoWaiting(item.todoID)
		w.snap = snap
		if err != nil {
			w.showToast("切换等待状态失败："+err.Error(), true)
		} else if isTodoWaitingInSnapshot(snap, item.todoID) {
			if w.popup != nil {
				w.popup.DismissTodo(item.todoID)
			}
			w.showToast("已设为等待中（不占胶囊提醒）", false)
		} else {
			w.showToast("已恢复待办", false)
		}

	case hitTodoPin:
		snap, err := w.ctrl.PinManualTodo(item.todoID)
		w.snap = snap
		if err != nil {
			w.showToast("置顶失败："+err.Error(), true)
		} else {
			w.showToast("已置顶该待办", false)
		}

	case hitTodoDelete:
		snap, err := w.ctrl.DeleteManualTodo(item.todoID)
		w.snap = snap
		if err != nil {
			w.showToast("删除失败："+err.Error(), true)
		} else {
			if w.popup != nil {
				w.popup.DismissTodo(item.todoID)
			}
			w.showToast("已删除临时待办", false)
		}

	case hitInputSubmit:
		w.submitManualTodo()
	}
}

func (w *StickyWindow) reloadConfigInteractive() {
	prevMode := w.effectiveMode()
	prevSide := w.effectiveEdgeSide()
	reloaded, snap, err := w.ctrl.ReloadConfigNow()
	w.snap = snap
	if err != nil {
		w.applyOpacity()
		w.showToast("配置重载失败："+err.Error(), true)
		return
	}
	if reloaded {
		if w.effectiveMode() != prevMode || w.effectiveEdgeSide() != prevSide {
			w.applyWindowMode(w.effectiveMode(), false)
		}
		w.applyOpacity()
		w.updateTrayTooltip()
		w.invalidate()
		w.showToast("配置已热重载", false)
	} else {
		w.applyOpacity()
		w.showToast("配置无变化", false)
	}
}

// handleTrayMessage 响应系统托盘左键单击（切换显隐）与右键菜单。
func (w *StickyWindow) handleTrayMessage(lp uintptr) {
	event := uint32(loword(lp))
	switch event {
	case WM_LBUTTONUP:
		if w.isVisible() && !w.ui.edgeCollapsed {
			if w.effectiveMode() == config.WindowModeDesktopPin {
				fg, _, _ := procGetForegroundWindow.Call()
				if fg != w.hwnd {
					w.showAndFocusWindow(true)
					return
				}
			}
			w.hideToTray()
		} else {
			w.showAndFocusWindow(true)
		}

	case WM_RBUTTONUP:
		w.menuOpen = true
		autoStart, _ := IsAutoStartEnabled()
		cmd := w.tray.ShowContextMenu(w.isVisible(), w.effectiveMode(), autoStart)
		w.menuOpen = false
		w.handleTrayCommand(cmd, autoStart)
		if w.effectiveMode() == config.WindowModeEdgeHide && !w.ui.edgeCollapsed {
			w.scheduleEdgeCollapseCheck()
		}
	}
}

func (w *StickyWindow) handleTrayCommand(cmd uint32, curAutoStart bool) {
	switch cmd {
	case trayCmdToggleVisible:
		if w.isVisible() {
			w.hideToTray()
		} else {
			w.showAndFocusWindow(true)
		}
	case trayCmdModeEdgeHide:
		w.showAndFocusWindow(false)
		w.switchMode(config.WindowModeEdgeHide, true)
	case trayCmdModePinTop:
		w.showAndFocusWindow(false)
		w.switchMode(config.WindowModePinTop, true)
	case trayCmdModeDesktop:
		w.showAndFocusWindow(false)
		w.switchMode(config.WindowModeDesktopPin, true)
	case trayCmdReloadConfig:
		w.reloadConfigInteractive()
	case trayCmdOpenDataDir:
		if !OpenDataDirInExplorer(w.ctrl.DataDir()) {
			w.showToast("打开数据目录失败", true)
		}
	case trayCmdToggleAutoRun:
		w.autoStartOverridden = true
		target := !curAutoStart
		exePath, _ := os.Executable()
		if err := SetAutoStart(target, exePath); err != nil {
			w.showAndFocusWindow(false)
			w.showToast("自启设置失败："+err.Error(), true)
		} else if target {
			w.showToast("已开启开机自启", false)
		} else {
			w.showToast("已关闭开机自启", false)
		}
	case trayCmdExit:
		w.quitting = true
		_, _, _ = procDestroyWindow.Call(w.hwnd)
	}
}

// handleConfigPollTimer 每 2 秒轮询配置文件热重载。
func (w *StickyWindow) handleConfigPollTimer() {
	prevMode := w.effectiveMode()
	prevSide := w.effectiveEdgeSide()
	prevCfgErr := w.snap.ConfigError
	reloaded, notifyErr, snap := w.ctrl.PollConfig()
	if !reloaded && notifyErr == nil && snap.ConfigError == prevCfgErr {
		return
	}
	w.snap = snap
	if reloaded {
		if w.effectiveMode() != prevMode || w.effectiveEdgeSide() != prevSide {
			w.applyWindowMode(w.effectiveMode(), false)
		}
		w.applyOpacity()
		w.updateTrayTooltip()
		w.invalidate()
		w.showToast("配置已热重载", false)
		return
	}
	if notifyErr != nil {
		w.showToast("配置校验失败，已保留原配置", true)
		return
	}
	if prevCfgErr != "" && snap.ConfigError == "" {
		w.showToast("配置错误已解除", false)
		return
	}
	w.invalidate()
}

// handleReminderTickTimer 每 30 秒检查跨零点切月/切日与到点提醒。
func (w *StickyWindow) handleReminderTickTimer() {
	prevMonth := w.snap.MonthKey
	prevDate := w.snap.Now.Format("2006-01-02")
	due, snap, err := w.ctrl.CheckRemindersTick()
	if err != nil {
		return
	}
	w.snap = snap
	if snap.MonthKey != prevMonth || snap.Now.Format("2006-01-02") != prevDate || len(due) > 0 {
		w.updateTrayTooltip()
		w.invalidate()
	}
	if len(due) > 0 {
		w.presentReminders(due, false)
	}
}

func (w *StickyWindow) runMissedReminders(batchID string) {
	prevMonth := w.snap.MonthKey
	prevDate := w.snap.Now.Format("2006-01-02")
	missed, snap, err := w.ctrl.CheckMissedReminders(batchID)
	w.snap = snap
	if err != nil || len(missed) == 0 {
		if snap.MonthKey != prevMonth || snap.Now.Format("2006-01-02") != prevDate {
			w.updateTrayTooltip()
			w.invalidate()
		}
		return
	}
	w.presentReminders(missed, true)
}

// presentReminders 处理到点提醒与漏提醒汇总：
// 自动展示/展开主贴纸并保持 6 秒脉冲高亮防自动收起，按需播放音效，并针对强提醒或漏提醒汇总弹出非模态浮窗。
func (w *StickyWindow) presentReminders(items []core.ReminderItem, isMissedSummary bool) {
	if len(items) == 0 {
		return
	}

	until := time.Now().Add(pulseHoldDuration)
	w.pulseHoldUntil = until
	for _, it := range items {
		k := taskStateKey(it.MonthKey, it.InstanceKey)
		w.ui.pulseKeys[k] = until
	}
	_, _, _ = procSetTimer.Call(w.hwnd, timerPulseEndID, uintptr(pulseHoldDuration/time.Millisecond), 0)

	// 若主窗口隐藏在托盘、处于贴边收起态或正在播放贴边动画，立即强制展开展示但不抢占用户前台焦点
	if !w.isVisible() || w.ui.edgeCollapsed || w.edgeAnimActive {
		w.showAndFocusWindow(false)
	}

	w.playReminderSound()
	w.invalidate()

	// 决定是否弹出独立非模态强提醒浮窗
	if isMissedSummary {
		if w.popup != nil {
			w.popup.Show(items, len(items) > 1)
		}
		return
	}

	var strong []core.ReminderItem
	for _, it := range items {
		if it.StrongRemind {
			strong = append(strong, it)
		}
	}
	if len(strong) > 0 && w.popup != nil {
		w.popup.Show(strong, len(strong) > 1)
	}
}

// handlePopupAction 响应独立非模态强提醒浮窗按钮操作，落盘并立即刷新主贴纸视图。
func (w *StickyWindow) handlePopupAction(kind popupHitKind, items []core.ReminderItem) {
	switch kind {
	case popupHitDone:
		if len(items) > 0 {
			it := items[0]
			if it.Kind == core.ItemKindTodo {
				if snap, err := w.ctrl.ToggleManualTodo(it.TodoID); err == nil {
					w.snap = snap
					w.showToast("已完成："+it.Title, false)
				}
			} else {
				if snap, err := w.ctrl.ToggleTaskDone(it.MonthKey, it.InstanceKey); err == nil {
					w.snap = snap
					w.showToast("已完成："+it.Title, false)
				}
			}
		}

	case popupHitSnooze1h:
		if len(items) > 0 && items[0].Kind == core.ItemKindTask {
			if snap, err := w.ctrl.Snooze(items[0].MonthKey, items[0].InstanceKey, time.Hour); err == nil {
				w.snap = snap
				w.showToast("已推迟提醒 1 小时", false)
			}
		}

	case popupHitSnooze2h:
		if len(items) > 0 && items[0].Kind == core.ItemKindTask {
			if snap, err := w.ctrl.Snooze(items[0].MonthKey, items[0].InstanceKey, 2*time.Hour); err == nil {
				w.snap = snap
				w.showToast("已推迟提醒 2 小时", false)
			}
		}

	case popupHitMuteToday:
		if len(items) > 0 && items[0].Kind == core.ItemKindTask {
			if snap, err := w.ctrl.MuteToday(items[0].MonthKey, items[0].InstanceKey); err == nil {
				w.snap = snap
				w.showToast("今日不再提示该任务", false)
			}
		}

	case popupHitBatchSnooze1h:
		count := 0
		for _, it := range items {
			if it.Kind == core.ItemKindTask {
				if snap, err := w.ctrl.Snooze(it.MonthKey, it.InstanceKey, time.Hour); err == nil {
					w.snap = snap
					count++
				}
			}
		}
		if count > 0 {
			w.showToast(fmt.Sprintf("已批量推迟 %d 项任务 1 小时", count), false)
		}

	case popupHitExpandSticky:
		w.showAndFocusWindow(true)
	}
	w.invalidate()
}

func (w *StickyWindow) onPaint() {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer func() {
		_, _, _ = procEndPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
		runtime.KeepAlive(&ps)
	}()

	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}

	memDC := w.backBuf.Ensure(hdc, rc.Width(), rc.Height())
	if memDC == 0 {
		return
	}

	// 贴边动画期间走预渲染快照平移快速路径：不调用 renderView、不调用 syncEditPosition
	if w.edgeAnimActive {
		stripRc := w.stripClientRect(rc.Width(), rc.Height())
		leftSide := w.effectiveEdgeSide() == config.EdgeSideLeft
		drawCollapsedEdgeStrip(memDC, w.theme, w.snap, w.ui, stripRc, leftSide)

		panelWork, srcX := ComputeEdgeSlideGeometry(rc.Width(), rc.Height(), w.effectiveEdgeSide(), w.edgeAnimP)
		if panelWork.Width() > 0 && panelWork.Height() > 0 && w.animSnap != nil {
			w.animSnap.BlitSlice(memDC, panelWork.Left, panelWork.Top, panelWork.Width(), panelWork.Height(), srcX, 0)
		}
		w.backBuf.Present(hdc)
		return
	}

	res := renderView(memDC, w.theme, w.snap, w.ui, rc)
	if !w.ui.edgeCollapsed && w.ui.scrollY > res.maxScrollY {
		w.ui.scrollY = res.maxScrollY
		res = renderView(memDC, w.theme, w.snap, w.ui, rc)
	}
	w.layout = res
	w.ui.maxScrollY = res.maxScrollY

	w.backBuf.Present(hdc)
	w.syncEditPosition(res.inputBoxRect)
	w.syncTemplateEditPosition(res.tplInputBoxRect, res.bodyViewport)
}

func (w *StickyWindow) onNCHitTest(lp uintptr) uintptr {
	if w.ui.edgeCollapsed || w.edgeAnimActive {
		return HTCLIENT
	}
	// 悬浮置顶开启「锁定防误拖」时禁用移动与缩放
	if w.effectiveMode() == config.WindowModePinTop && w.ui.pinLocked {
		return HTCLIENT
	}

	pt := POINT{X: getXParam(lp), Y: getYParam(lp)}
	_, _, _ = procScreenToClient.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))

	var rc RECT
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))

	grip := int32(Scale(ResizeGripLogical, w.dpi))
	left := pt.X < rc.Left+grip
	right := pt.X >= rc.Right-grip
	top := pt.Y < rc.Top+grip
	bottom := pt.Y >= rc.Bottom-grip

	switch {
	case top && left:
		return HTTOPLEFT
	case top && right:
		return HTTOPRIGHT
	case bottom && left:
		return HTBOTTOMLEFT
	case bottom && right:
		return HTBOTTOMRIGHT
	case left:
		return HTLEFT
	case right:
		return HTRIGHT
	case top:
		return HTTOP
	case bottom:
		return HTBOTTOM
	}

	if w.layout.headerRect.Contains(pt.X, pt.Y) && w.hitTest(pt.X, pt.Y) < 0 {
		return HTCAPTION
	}
	return HTCLIENT
}

func (w *StickyWindow) onGetMinMaxInfo(lp uintptr) {
	if w.ui.edgeCollapsed || w.edgeAnimActive {
		return
	}
	mmi := (*MINMAXINFO)(uintptrToPtr(lp))
	mmi.PtMinTrackSize = POINT{
		X: int32(Scale(MinWindowWidth, w.dpi)),
		Y: int32(Scale(MinWindowHeight, w.dpi)),
	}
	mmi.PtMaxTrackSize = POINT{
		X: int32(Scale(MaxWindowWidth, w.dpi)),
		Y: int32(Scale(MaxWindowHeight, w.dpi)),
	}
}

func (w *StickyWindow) onDPIChanged(wp, lp uintptr) {
	if w.edgeAnimActive {
		w.finishEdgeTransition(w.edgeAnimTargetCollapsed, !w.edgeAnimTargetCollapsed)
	}
	newDPI := uint32(loword(wp))
	if newDPI < 96 {
		newDPI = 96
	}
	w.dpi = newDPI
	if w.editHwnd != 0 {
		_, _, _ = procSendMessageW.Call(w.editHwnd, WM_SETFONT, 0, 0)
	}
	if w.tplEditHwnd != 0 {
		_, _, _ = procSendMessageW.Call(w.tplEditHwnd, WM_SETFONT, 0, 0)
	}
	w.theme.Rebuild(w.dpi)
	if w.editHwnd != 0 {
		_, _, _ = procSendMessageW.Call(w.editHwnd, WM_SETFONT, w.theme.FontBody, 1)
	}
	if w.tplEditHwnd != 0 {
		_, _, _ = procSendMessageW.Call(w.tplEditHwnd, WM_SETFONT, w.theme.FontBody, 1)
	}
	suggested := (*RECT)(uintptrToPtr(lp))
	if suggested.Width() > 0 && suggested.Height() > 0 {
		w.expandedWidthPx = suggested.Width()
		w.expandedHeightPx = suggested.Height()
	}
	if w.effectiveMode() == config.WindowModeEdgeHide && !w.dragging {
		w.realignEdgeWindow()
		return
	}
	_, _, _ = procSetWindowPos.Call(
		w.hwnd,
		0,
		uintptr(suggested.Left),
		uintptr(suggested.Top),
		uintptr(suggested.Width()),
		uintptr(suggested.Height()),
		SWP_NOZORDER|SWP_NOACTIVATE,
	)
	w.lastEditRect = RECT{}
	w.lastTplEditRect = RECT{}
	w.invalidate()
}

func (w *StickyWindow) onExitSizeMove() {
	w.dragging = false
	var wr RECT
	_, _, _ = procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
	if !w.ui.edgeCollapsed && wr.Width() > 0 && wr.Height() > 0 {
		w.expandedWidthPx = wr.Width()
		w.expandedHeightPx = wr.Height()
	}

	work := getMonitorWorkAreaForRect(wr)
	newSide := w.effectiveEdgeSide()
	if w.effectiveMode() == config.WindowModeEdgeHide {
		// 拖动结束后根据窗口中心距离屏幕左右边缘就近吸附
		centerX := wr.Left + wr.Width()/2
		if centerX-work.Left < work.Right-centerX {
			newSide = config.EdgeSideLeft
		} else {
			newSide = config.EdgeSideRight
		}
		stripW, stripH, offsetY := w.edgeStripMetricsPx()
		exp, _ := ComputeEdgeRects(work, newSide, w.expandedWidthPx, w.expandedHeightPx, stripW, stripH, offsetY, wr.Top)
		_, _, _ = procSetWindowPos.Call(
			w.hwnd, HWND_TOPMOST,
			uintptr(exp.Left), uintptr(exp.Top), uintptr(exp.Width()), uintptr(exp.Height()),
			SWP_NOACTIVATE,
		)
		wr = RECT{Left: exp.Left, Top: exp.Top, Right: exp.Right, Bottom: exp.Bottom}
	} else {
		clamped := ClampFloatingRect(work, wr.Left, wr.Top, wr.Width(), wr.Height())
		if clamped.Left != wr.Left || clamped.Top != wr.Top {
			_, _, _ = procSetWindowPos.Call(
				w.hwnd, 0,
				uintptr(clamped.Left), uintptr(clamped.Top), uintptr(clamped.Width()), uintptr(clamped.Height()),
				SWP_NOZORDER|SWP_NOACTIVATE,
			)
		}
		wr = RECT{Left: clamped.Left, Top: clamped.Top, Right: clamped.Right, Bottom: clamped.Bottom}
	}

	if !w.snap.ReadOnlyRepair {
		snap, err := w.ctrl.UpdateUIState(func(st *core.UIState) {
			st.EdgeSide = newSide
			st.X = int(wr.Left)
			st.Y = int(wr.Top)
			st.Height = int(wr.Height())
		})
		if err == nil {
			w.snap = snap
		}
	}
	if w.effectiveMode() == config.WindowModeEdgeHide && w.ui.edgeCollapsed {
		w.applyCollapsedRegion()
	}
	w.invalidate()
}

func (w *StickyWindow) onDestroy() {
	w.stopEdgeTimers()
	_, _, _ = procKillTimer.Call(w.hwnd, timerToastID)
	_, _, _ = procKillTimer.Call(w.hwnd, timerConfigPollID)
	_, _, _ = procKillTimer.Call(w.hwnd, timerReminderTickID)
	_, _, _ = procKillTimer.Call(w.hwnd, timerPulseEndID)

	if w.popup != nil {
		w.popup.Destroy()
		w.popup = nil
	}
	if w.tray != nil {
		w.tray.Destroy()
		w.tray = nil
	}
	if w.editHwnd != 0 {
		unregisterEdit(w.editHwnd)
		w.editHwnd = 0
	}
	if w.tplEditHwnd != 0 {
		unregisterEdit(w.tplEditHwnd)
		w.tplEditHwnd = 0
	}
	unregisterWindow(w.hwnd)
	if w.animSnap != nil {
		w.animSnap.Destroy()
	}
	w.backBuf.Destroy()
	w.theme.Destroy()
	_, _, _ = procPostQuitMessage.Call(0)
}

func stickyWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	w := lookupWindow(hwnd)
	if w == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return ret
	}

	// 动态注册消息优先分发：Explorer 重启重建托盘 & 单实例唤醒
	if w.tray != nil && w.tray.TaskbarCreatedMsg() != 0 && msg == w.tray.TaskbarCreatedMsg() {
		w.tray.Readd(w.pendingTodayCount())
		return 0
	}
	if w.guard != nil && w.guard.WakeMsg() != 0 && msg == w.guard.WakeMsg() {
		w.showAndFocusWindow(true)
		return 0
	}

	switch msg {
	case WM_ERASEBKGND:
		return 1

	case WM_PAINT:
		w.onPaint()
		return 0

	case WM_SIZE:
		w.invalidate()
		return 0

	case WM_ACTIVATE:
		w.onWindowActivate(wp)
		return 0

	case WM_NCHITTEST:
		return w.onNCHitTest(lp)

	case WM_GETMINMAXINFO:
		w.onGetMinMaxInfo(lp)
		return 0

	case WM_DPICHANGED:
		w.onDPIChanged(wp, lp)
		return 0

	case WM_DISPLAYCHANGE:
		w.realignEdgeWindow()
		return 0

	case WM_SETTINGCHANGE:
		if wp == SPI_SETWORKAREA {
			w.realignEdgeWindow()
		}
		return 0

	case WM_ENTERSIZEMOVE:
		w.dragging = true
		_, _, _ = procKillTimer.Call(hwnd, timerEdgeHideID)
		return 0

	case WM_EXITSIZEMOVE:
		w.onExitSizeMove()
		return 0

	case WM_TRAYICON:
		w.handleTrayMessage(lp)
		return 0

	case WM_POWERBROADCAST:
		if wp == PBT_APMRESUMEAUTOMATIC || wp == PBT_APMRESUMESUSPEND {
			batchID := "resume:" + time.Now().Format("20060102-150405")
			w.runMissedReminders(batchID)
		}
		return 1

	case WM_TIMECHANGE:
		batchID := "timechange:" + time.Now().Format("20060102-150405")
		w.runMissedReminders(batchID)
		return 0

	case WM_MOUSEWHEEL:
		if w.ui.edgeCollapsed {
			return 0
		}
		delta := int16(hiword(wp))
		step := int32(Scale(ScrollStepLogical, w.dpi))
		if delta > 0 {
			w.ui.scrollY -= step
		} else if delta < 0 {
			w.ui.scrollY += step
		}
		if w.ui.scrollY < 0 {
			w.ui.scrollY = 0
		}
		if w.ui.scrollY > w.ui.maxScrollY {
			w.ui.scrollY = w.ui.maxScrollY
		}
		w.invalidate()
		return 0

	case WM_MOUSEMOVE:
		if !w.trackingLeave {
			tme := TRACKMOUSEEVENT{
				CbSize:    uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})),
				DwFlags:   TME_LEAVE,
				HwndTrack: hwnd,
			}
			_, _, _ = procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			w.trackingLeave = true
		}
		if w.effectiveMode() == config.WindowModeEdgeHide {
			_, _, _ = procKillTimer.Call(hwnd, timerEdgeHideID)
			// 收起动画中途鼠标重新移入，直接无缝反向展开（无需等待 150ms）
			if w.edgeAnimActive && w.edgeAnimTargetCollapsed {
				w.expandFromEdge(true)
				return 0
			}
			// 展开动画中忽略命中测试
			if w.edgeAnimActive {
				return 0
			}
			// 收起态：高亮短条朝桌面侧边框并启动 150ms 悬停防误触定时器
			if w.ui.edgeCollapsed {
				if !w.ui.edgeStripHovered {
					w.ui.edgeStripHovered = true
					w.invalidate()
				}
				if !w.edgeHoverExpandActive {
					_, _, _ = procSetTimer.Call(hwnd, timerEdgeHoverExpandID, edgeHoverExpandDelayMS, 0)
					w.edgeHoverExpandActive = true
				}
				return 0
			}
		}
		idx := w.hitTest(getXParam(lp), getYParam(lp))
		if idx != w.ui.hoverIdx {
			w.ui.hoverIdx = idx
			w.invalidate()
		}
		return 0

	case WM_MOUSELEAVE:
		w.trackingLeave = false
		if w.edgeHoverExpandActive {
			_, _, _ = procKillTimer.Call(hwnd, timerEdgeHoverExpandID)
			w.edgeHoverExpandActive = false
		}
		needRedraw := false
		if w.ui.edgeStripHovered {
			w.ui.edgeStripHovered = false
			needRedraw = true
		}
		if w.ui.hoverIdx != -1 {
			w.ui.hoverIdx = -1
			needRedraw = true
		}
		if needRedraw {
			w.invalidate()
		}
		if w.effectiveMode() == config.WindowModeEdgeHide && !w.ui.edgeCollapsed {
			w.scheduleEdgeCollapseCheck()
		}
		return 0

	case WM_SETCURSOR:
		if loword(lp) == HTCLIENT {
			if w.ui.hoverIdx >= 0 || w.ui.edgeCollapsed {
				_, _, _ = procSetCursor.Call(loadCursor(IDC_HAND))
			} else {
				_, _, _ = procSetCursor.Call(loadCursor(IDC_ARROW))
			}
			return 1
		}

	case WM_LBUTTONDOWN:
		w.suppressNextLButtonUp = false
		if w.effectiveMode() == config.WindowModeEdgeHide && (w.ui.edgeCollapsed || (w.edgeAnimActive && w.edgeAnimTargetCollapsed)) {
			w.suppressNextLButtonUp = true
			_, _, _ = procKillTimer.Call(hwnd, timerEdgeHoverExpandID)
			w.edgeHoverExpandActive = false
			w.expandFromEdge(true)
			return 0
		}
		return 0

	case WM_LBUTTONUP:
		if w.suppressNextLButtonUp {
			w.suppressNextLButtonUp = false
			return 0
		}
		if w.effectiveMode() == config.WindowModeEdgeHide {
			if w.ui.edgeCollapsed {
				_, _, _ = procKillTimer.Call(hwnd, timerEdgeHoverExpandID)
				w.edgeHoverExpandActive = false
				w.expandFromEdge(true)
				return 0
			}
			if w.edgeAnimActive {
				return 0
			}
		}
		w.handleClick(getXParam(lp), getYParam(lp))
		return 0

	case WM_CTLCOLOREDIT:
		hdc := wp
		_, _, _ = procSetTextColor.Call(hdc, uintptr(ColTextPrimary))
		_, _, _ = procSetBkColor.Call(hdc, uintptr(ColBgInput))
		return w.theme.Brush(ColBgInput)

	case WM_COMMAND:
		ctrlID := loword(wp)
		code := hiword(wp)
		if ctrlID == editControlID {
			if code == EN_SETFOCUS {
				w.ui.inputFocused = true
				_, _, _ = procKillTimer.Call(hwnd, timerEdgeHideID)
				w.invalidate()
			} else if code == EN_KILLFOCUS {
				w.ui.inputFocused = false
				w.invalidate()
				if w.effectiveMode() == config.WindowModeEdgeHide && !w.ui.edgeCollapsed {
					w.scheduleEdgeCollapseCheck()
				}
			}
		} else if ctrlID == tplEditControlID {
			if code == EN_SETFOCUS {
				w.ui.tplInputFocused = true
				_, _, _ = procKillTimer.Call(hwnd, timerEdgeHideID)
				w.invalidate()
			} else if code == EN_KILLFOCUS {
				w.ui.tplInputFocused = false
				w.invalidate()
				if w.effectiveMode() == config.WindowModeEdgeHide && !w.ui.edgeCollapsed {
					w.scheduleEdgeCollapseCheck()
				}
			}
		}
		return 0

	case WM_TIMER:
		switch wp {
		case timerToastID:
			_, _, _ = procKillTimer.Call(hwnd, timerToastID)
			w.ui.toastText = ""
			w.invalidate()
			return 0
		case timerEdgeHideID:
			w.onEdgeHideTimer()
			return 0
		case timerEdgeAnimID:
			w.onEdgeAnimTimer()
			return 0
		case timerEdgeHoverExpandID:
			_, _, _ = procKillTimer.Call(hwnd, timerEdgeHoverExpandID)
			w.edgeHoverExpandActive = false
			if w.effectiveMode() == config.WindowModeEdgeHide && w.ui.edgeCollapsed && !w.edgeAnimActive && w.isCursorInWindow() {
				w.expandFromEdge(true)
			}
			return 0
		case timerConfigPollID:
			w.handleConfigPollTimer()
			return 0
		case timerReminderTickID:
			w.handleReminderTickTimer()
			return 0
		case timerPulseEndID:
			_, _, _ = procKillTimer.Call(hwnd, timerPulseEndID)
			now := time.Now()
			for k, until := range w.ui.pulseKeys {
				if !now.Before(until) {
					delete(w.ui.pulseKeys, k)
				}
			}
			if !w.pulseHoldUntil.IsZero() && !now.Before(w.pulseHoldUntil) {
				w.pulseHoldUntil = time.Time{}
			}
			w.invalidate()
			if w.effectiveMode() == config.WindowModeEdgeHide && !w.ui.edgeCollapsed {
				w.scheduleEdgeCollapseCheck()
			}
			return 0
		}

	case WM_CLOSE:
		if !w.quitting {
			w.hideToTray()
			return 0
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case WM_DESTROY:
		w.onDestroy()
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return ret
}

func editSubclassProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	w := lookupEdit(hwnd)
	if w == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return ret
	}
	origProc := w.origEditProc
	isTplEdit := hwnd == w.tplEditHwnd
	if isTplEdit {
		origProc = w.origTplEditProc
	}
	if origProc == 0 {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return ret
	}

	switch msg {
	case WM_IME_STARTCOMPOSITION:
		w.imeComposing = true
	case WM_IME_ENDCOMPOSITION:
		w.imeComposing = false
	case WM_KILLFOCUS:
		// 仅当新焦点不在另一 EDIT 正在组字时复位（切出当前 EDIT 时原组字会话已结束）。
		w.imeComposing = false
	case WM_KEYDOWN:
		if wp == VK_RETURN && !w.imeComposing {
			if isTplEdit {
				w.submitManualInstance()
			} else {
				w.submitManualTodo()
			}
			return 0
		}
	case WM_CHAR:
		if wp == '\r' && !w.imeComposing {
			return 0
		}
	}

	ret, _, _ := procCallWindowProcW.Call(origProc, hwnd, uintptr(msg), wp, lp)
	return ret
}

func isTaskDoneInSnapshot(snap ViewSnapshot, monthKey, instanceKey string) bool {
	if snap.MonthView == nil {
		return false
	}
	for _, it := range snap.MonthView.Completed {
		if it.InstanceKey == instanceKey && (it.MonthKey == monthKey || it.SourceMonth == monthKey) {
			return true
		}
	}
	return false
}

func isTaskWaitingInSnapshot(snap ViewSnapshot, monthKey, instanceKey string) bool {
	if snap.MonthView == nil {
		return false
	}
	for _, it := range snap.MonthView.InProgress {
		if it.InstanceKey == instanceKey && (it.MonthKey == monthKey || it.SourceMonth == monthKey) {
			return it.Waiting
		}
	}
	return false
}

func isTodoWaitingInSnapshot(snap ViewSnapshot, todoID string) bool {
	if snap.MonthView == nil {
		return false
	}
	for _, td := range snap.MonthView.ManualTodos {
		if td.ID == todoID {
			return !td.Done && td.Waiting
		}
	}
	return false
}

func isTodoDoneInSnapshot(snap ViewSnapshot, todoID string) bool {
	if snap.MonthView == nil {
		return false
	}
	for _, td := range snap.MonthView.ManualTodos {
		if td.ID == todoID {
			return td.Done
		}
	}
	return false
}
