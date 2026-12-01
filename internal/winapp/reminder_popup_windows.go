//go:build windows

package winapp

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"workpin/internal/core"
)

const (
	reminderPopupClassName = "WorkPinReminderPopupClass"
	popupLogicalWidth      = 340
)

type popupHitKind int

const (
	popupHitNone popupHitKind = iota
	popupHitDone
	popupHitSnooze1h
	popupHitSnooze2h
	popupHitMuteToday
	popupHitExpandSticky
	popupHitBatchSnooze1h
	popupHitClose
)

type popupHitItem struct {
	rect RECT
	kind popupHitKind
}

var (
	popupRegOnce sync.Once
	popupRegErr  error
	popupProcPtr uintptr
	popupMu      sync.Mutex
	popupMap     = make(map[uintptr]*ReminderPopupWindow)
)

// ReminderPopupWindow 实现独立非模态强提醒浮窗：
// 采用 WS_EX_NOACTIVATE | WS_EX_TOPMOST | WS_EX_TOOLWINDOW 与 SW_SHOWNOACTIVATE，绝不抢占用户焦点。
type ReminderPopupWindow struct {
	owner     *StickyWindow
	hwnd      uintptr
	dpi       uint32
	theme     *GDITheme
	backBuf   *BackBuffer
	items     []core.ReminderItem
	isSummary bool
	hits      []popupHitItem
	hoverIdx  int
}

// NewReminderPopupWindow 创建绑定到主窗口的非模态强提醒浮窗管理器。
func NewReminderPopupWindow(owner *StickyWindow) *ReminderPopupWindow {
	return &ReminderPopupWindow{
		owner:    owner,
		backBuf:  &BackBuffer{},
		hoverIdx: -1,
	}
}

func ensurePopupWindowClass() error {
	popupRegOnce.Do(func() {
		popupProcPtr = windows.NewCallback(reminderPopupWndProc)
		wc := WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
			Style:         CS_HREDRAW | CS_VREDRAW,
			LpfnWndProc:   popupProcPtr,
			HInstance:     getModuleHandle(),
			HCursor:       loadCursor(IDC_ARROW),
			LpszClassName: utf16Ptr(reminderPopupClassName),
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			popupRegErr = fmt.Errorf("注册强提醒浮窗类失败: %w", err)
		}
	})
	return popupRegErr
}

// Show 展示单条强提醒或多条漏提醒汇总卡片（绝不抢占当前前台窗口焦点）。
func (p *ReminderPopupWindow) Show(items []core.ReminderItem, isSummary bool) {
	if p == nil || len(items) == 0 {
		return
	}
	if err := ensurePopupWindowClass(); err != nil {
		return
	}

	p.items = cloneReminderItems(items)
	p.isSummary = isSummary || len(items) > 1
	p.hoverIdx = -1

	if p.hwnd == 0 {
		p.dpi = 96
		if p.owner != nil && p.owner.dpi >= 96 {
			p.dpi = p.owner.dpi
		}
		p.theme = NewGDITheme(p.dpi)
		exStyle := uintptr(WS_EX_NOACTIVATE | WS_EX_TOPMOST | WS_EX_TOOLWINDOW)
		style := uintptr(WS_POPUP | WS_CLIPSIBLINGS)
		hwnd, _, _ := procCreateWindowExW.Call(
			exStyle,
			uintptr(unsafe.Pointer(utf16Ptr(reminderPopupClassName))),
			uintptr(unsafe.Pointer(utf16Ptr("WorkPin 提醒"))),
			style,
			0, 0, uintptr(Scale(popupLogicalWidth, p.dpi)), uintptr(Scale(168, p.dpi)),
			0, 0, getModuleHandle(), 0,
		)
		if hwnd == 0 {
			p.theme.Destroy()
			p.theme = nil
			return
		}
		p.hwnd = hwnd
		popupMu.Lock()
		popupMap[hwnd] = p
		popupMu.Unlock()
	}

	if actualDPI := getWindowDPI(p.hwnd); actualDPI >= 96 && actualDPI != p.dpi {
		p.dpi = actualDPI
		p.theme.Rebuild(p.dpi)
	}

	width := int32(Scale(popupLogicalWidth, p.dpi))
	height := p.computeHeightPx()

	work := WorkRect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
	if p.owner != nil {
		work = p.owner.currentWorkRect()
	}
	margin := int32(Scale(16, p.dpi))
	x := work.Right - width - margin
	y := work.Bottom - height - margin
	clamped := ClampFloatingRect(work, x, y, width, height)

	_, _, _ = procSetWindowPos.Call(
		p.hwnd,
		HWND_TOPMOST,
		uintptr(clamped.Left), uintptr(clamped.Top),
		uintptr(clamped.Width()), uintptr(clamped.Height()),
		SWP_NOACTIVATE,
	)
	_, _, _ = procShowWindow.Call(p.hwnd, SW_SHOWNOACTIVATE)
	_, _, _ = procInvalidateRect.Call(p.hwnd, 0, 0)
}

// Hide 隐藏提醒浮窗。
func (p *ReminderPopupWindow) Hide() {
	if p == nil || p.hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(p.hwnd, SW_HIDE)
}

// DismissInstance 从当前提醒浮窗移除已删除、已完成或已改期的任务实例，防止旧浮窗继续操作失效条目。
func (p *ReminderPopupWindow) DismissInstance(monthKey, instanceKey string) {
	if p == nil || len(p.items) == 0 || instanceKey == "" {
		return
	}
	filtered := make([]core.ReminderItem, 0, len(p.items))
	removed := false
	for _, it := range p.items {
		if it.Kind == core.ItemKindTask &&
			it.InstanceKey == instanceKey &&
			(it.MonthKey == monthKey || it.SourceMonth == monthKey) {
			removed = true
			continue
		}
		filtered = append(filtered, it)
	}
	if !removed {
		return
	}
	if len(filtered) == 0 {
		p.items = nil
		p.isSummary = false
		p.hoverIdx = -1
		p.Hide()
		return
	}
	p.items = filtered
	p.isSummary = len(filtered) > 1
	p.hoverIdx = -1
	if p.hwnd == 0 {
		return
	}
	visible, _, _ := procIsWindowVisible.Call(p.hwnd)
	if visible == 0 {
		return
	}
	width := int32(Scale(popupLogicalWidth, p.dpi))
	height := p.computeHeightPx()
	work := WorkRect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
	if p.owner != nil {
		work = p.owner.currentWorkRect()
	}
	margin := int32(Scale(16, p.dpi))
	x := work.Right - width - margin
	y := work.Bottom - height - margin
	clamped := ClampFloatingRect(work, x, y, width, height)
	_, _, _ = procSetWindowPos.Call(
		p.hwnd,
		HWND_TOPMOST,
		uintptr(clamped.Left), uintptr(clamped.Top),
		uintptr(clamped.Width()), uintptr(clamped.Height()),
		SWP_NOACTIVATE,
	)
	_, _, _ = procInvalidateRect.Call(p.hwnd, 0, 0)
}

// DismissTodo 从当前提醒浮窗移除已完成、已删除或已设为等待中的临时待办条目。
func (p *ReminderPopupWindow) DismissTodo(todoID string) {
	if p == nil || len(p.items) == 0 || todoID == "" {
		return
	}
	filtered := make([]core.ReminderItem, 0, len(p.items))
	removed := false
	for _, it := range p.items {
		if it.Kind == core.ItemKindTodo && it.TodoID == todoID {
			removed = true
			continue
		}
		filtered = append(filtered, it)
	}
	if !removed {
		return
	}
	if len(filtered) == 0 {
		p.items = nil
		p.isSummary = false
		p.hoverIdx = -1
		p.Hide()
		return
	}
	p.items = filtered
	p.isSummary = len(filtered) > 1
	p.hoverIdx = -1
	if p.hwnd == 0 {
		return
	}
	visible, _, _ := procIsWindowVisible.Call(p.hwnd)
	if visible == 0 {
		return
	}
	width := int32(Scale(popupLogicalWidth, p.dpi))
	height := p.computeHeightPx()
	work := WorkRect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
	if p.owner != nil {
		work = p.owner.currentWorkRect()
	}
	margin := int32(Scale(16, p.dpi))
	x := work.Right - width - margin
	y := work.Bottom - height - margin
	clamped := ClampFloatingRect(work, x, y, width, height)
	_, _, _ = procSetWindowPos.Call(
		p.hwnd,
		HWND_TOPMOST,
		uintptr(clamped.Left), uintptr(clamped.Top),
		uintptr(clamped.Width()), uintptr(clamped.Height()),
		SWP_NOACTIVATE,
	)
	_, _, _ = procInvalidateRect.Call(p.hwnd, 0, 0)
}

// Destroy 销毁浮窗并释放全部 GDI 资源。
func (p *ReminderPopupWindow) Destroy() {
	if p == nil {
		return
	}
	if p.hwnd != 0 {
		hwnd := p.hwnd
		p.hwnd = 0
		popupMu.Lock()
		delete(popupMap, hwnd)
		popupMu.Unlock()
		_, _, _ = procDestroyWindow.Call(hwnd)
	}
	if p.backBuf != nil {
		p.backBuf.Destroy()
	}
	if p.theme != nil {
		p.theme.Destroy()
		p.theme = nil
	}
}

func (p *ReminderPopupWindow) s(logical int) int32 {
	return int32(Scale(logical, p.dpi))
}

func (p *ReminderPopupWindow) computeHeightPx() int32 {
	if !p.isSummary {
		return p.s(166)
	}
	shown := len(p.items)
	if shown > 4 {
		shown = 4
	}
	return p.s(112 + shown*22)
}

func (p *ReminderPopupWindow) onPaint() {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(p.hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer func() {
		_, _, _ = procEndPaint.Call(p.hwnd, uintptr(unsafe.Pointer(&ps)))
		runtime.KeepAlive(&ps)
	}()

	var rc RECT
	_, _, _ = procGetClientRect.Call(p.hwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return
	}

	memDC := p.backBuf.Ensure(hdc, rc.Width(), rc.Height())
	if memDC == 0 {
		return
	}

	p.hits = p.hits[:0]
	bw := BorderWidth(p.dpi)

	// Warm Paper 卡片底色 + 朱红/群青顶边强调
	FillRectColor(memDC, p.theme, rc, ColBgWindow)
	accentCol := ColAccentPrimary
	for _, it := range p.items {
		if it.IsOverdue || it.StrongRemind {
			accentCol = ColDangerSolid
			break
		}
	}
	topBar := RECT{Left: rc.Left, Top: rc.Top, Right: rc.Right, Bottom: rc.Top + p.s(4)}
	FillRectColor(memDC, p.theme, topBar, accentCol)

	pad := p.s(14)
	// 右上角关闭按钮
	closeSz := p.s(22)
	closeRc := RECT{Left: rc.Right - pad - closeSz, Top: rc.Top + p.s(12), Right: rc.Right - pad, Bottom: rc.Top + p.s(12) + closeSz}
	closeIdx := p.addHit(closeRc, popupHitClose)
	if p.hoverIdx == closeIdx {
		DrawRoundRect(memDC, p.theme, closeRc, p.s(4), ColBgSubtle, false, 0, 0)
	}
	DrawIconClose(memDC, p.theme, closeRc.Left+(closeSz-p.s(12))/2, closeRc.Top+(closeSz-p.s(12))/2, ColTextSecondary, p.dpi)

	headerText := "WorkPin 强提醒"
	if p.isSummary {
		headerText = fmt.Sprintf("漏提醒汇总 · 共 %d 项待处理", len(p.items))
	} else if len(p.items) > 0 && p.items[0].IsOverdue {
		headerText = "逾期任务提醒"
	}
	headRc := RECT{Left: rc.Left + pad, Top: rc.Top + p.s(12), Right: closeRc.Left - p.s(6), Bottom: rc.Top + p.s(34)}
	DrawTextInRect(memDC, headerText, headRc, p.theme.FontPopupTitle, accentCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

	curY := rc.Top + p.s(40)
	if !p.isSummary && len(p.items) > 0 {
		it := p.items[0]
		titleRc := RECT{Left: rc.Left + pad, Top: curY, Right: rc.Right - pad, Bottom: curY + p.s(24)}
		DrawTextInRect(memDC, it.Title, titleRc, p.theme.FontCardTitle, ColTextPrimary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

		meta := "已到提醒时间"
		if it.IsOverdue {
			meta = "已逾期 · 建议尽快处理"
		} else if it.IsSnoozeDue {
			meta = "推迟提醒已到期"
		}
		if it.ScheduledDate != nil {
			meta += " · 计划日 " + it.ScheduledDate.String()
		}
		metaRc := RECT{Left: rc.Left + pad, Top: curY + p.s(24), Right: rc.Right - pad, Bottom: curY + p.s(44)}
		DrawTextInRect(memDC, meta, metaRc, p.theme.FontCaption, ColTextSecondary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

		// 底部两排按钮（标记完成 / 推迟 1 小时 / 推迟 2 小时 / 今日不再提示）
		btnH := p.s(26)
		gap := p.s(6)
		btnY1 := rc.Bottom - pad - btnH*2 - gap
		btnY2 := rc.Bottom - pad - btnH
		halfW := (rc.Width() - pad*2 - gap) / 2

		rDone := RECT{Left: rc.Left + pad, Top: btnY1, Right: rc.Left + pad + halfW, Bottom: btnY1 + btnH}
		rS1 := RECT{Left: rDone.Right + gap, Top: btnY1, Right: rc.Right - pad, Bottom: btnY1 + btnH}
		rS2 := RECT{Left: rc.Left + pad, Top: btnY2, Right: rc.Left + pad + halfW, Bottom: btnY2 + btnH}
		rMute := RECT{Left: rS2.Right + gap, Top: btnY2, Right: rc.Right - pad, Bottom: btnY2 + btnH}

		p.drawButton(memDC, rDone, "标记完成", popupHitDone, true)
		p.drawButton(memDC, rS1, "推迟 1 小时", popupHitSnooze1h, false)
		p.drawButton(memDC, rS2, "推迟 2 小时", popupHitSnooze2h, false)
		p.drawButton(memDC, rMute, "今日不再提示", popupHitMuteToday, false)
	} else {
		// 多条汇总态：列出最多 4 条摘要
		maxShow := 4
		if len(p.items) < maxShow {
			maxShow = len(p.items)
		}
		for i := 0; i < maxShow; i++ {
			it := p.items[i]
			dotCol := ColAccentPrimary
			prefix := "• "
			if it.IsOverdue {
				dotCol = ColDangerSolid
				prefix = "[逾期] "
			}
			lineRc := RECT{Left: rc.Left + pad, Top: curY, Right: rc.Right - pad, Bottom: curY + p.s(20)}
			DrawTextInRect(memDC, prefix+it.Title, lineRc, p.theme.FontBody, dotCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
			curY += p.s(22)
		}
		if len(p.items) > maxShow {
			moreRc := RECT{Left: rc.Left + pad, Top: curY, Right: rc.Right - pad, Bottom: curY + p.s(18)}
			DrawTextInRect(memDC, fmt.Sprintf("... 其余 %d 项请展开贴纸查看", len(p.items)-maxShow), moreRc, p.theme.FontCaption, ColTextMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
		}

		btnH := p.s(28)
		gap := p.s(6)
		btnY := rc.Bottom - pad - btnH
		w1 := p.s(112)
		w2 := p.s(112)
		rExpand := RECT{Left: rc.Left + pad, Top: btnY, Right: rc.Left + pad + w1, Bottom: btnY + btnH}
		rBatch := RECT{Left: rExpand.Right + gap, Top: btnY, Right: rExpand.Right + gap + w2, Bottom: btnY + btnH}
		rClose := RECT{Left: rBatch.Right + gap, Top: btnY, Right: rc.Right - pad, Bottom: btnY + btnH}

		p.drawButton(memDC, rExpand, "展开贴纸处理", popupHitExpandSticky, true)
		p.drawButton(memDC, rBatch, "批量推迟 1 小时", popupHitBatchSnooze1h, false)
		p.drawButton(memDC, rClose, "关闭", popupHitClose, false)
	}

	DrawRectBorder(memDC, p.theme, rc, accentCol, bw)
	p.backBuf.Present(hdc)
}

func (p *ReminderPopupWindow) addHit(rc RECT, kind popupHitKind) int {
	idx := len(p.hits)
	p.hits = append(p.hits, popupHitItem{rect: rc, kind: kind})
	return idx
}

func (p *ReminderPopupWindow) drawButton(hdc uintptr, rc RECT, label string, kind popupHitKind, primary bool) {
	idx := p.addHit(rc, kind)
	hovered := p.hoverIdx == idx
	bw := BorderWidth(p.dpi)

	bg := ColBgCard
	border := ColBorderCard
	textCol := ColTextPrimary
	if primary {
		bg = ColAccentPrimary
		if hovered {
			bg = ColAccentPrimaryHover
		}
		border = bg
		textCol = ColTextInverse
	} else if hovered {
		bg = ColBgCardHover
		border = ColBorderCardHover
	}
	DrawRoundRect(hdc, p.theme, rc, p.s(5), bg, true, border, bw)
	DrawTextInRect(hdc, label, rc, p.theme.FontCaption, textCol, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
}

func (p *ReminderPopupWindow) hitTest(x, y int32) int {
	for i := len(p.hits) - 1; i >= 0; i-- {
		if p.hits[i].rect.Contains(x, y) {
			return i
		}
	}
	return -1
}

func (p *ReminderPopupWindow) handleClick(x, y int32) {
	idx := p.hitTest(x, y)
	if idx < 0 {
		return
	}
	kind := p.hits[idx].kind
	if p.owner == nil {
		p.Hide()
		return
	}

	switch kind {
	case popupHitDone:
		if len(p.items) > 0 {
			p.owner.handlePopupAction(kind, p.items[0:1])
		}
		p.Hide()
	case popupHitSnooze1h, popupHitSnooze2h, popupHitMuteToday:
		if len(p.items) > 0 {
			p.owner.handlePopupAction(kind, p.items[0:1])
		}
		p.Hide()
	case popupHitExpandSticky:
		p.owner.handlePopupAction(kind, p.items)
		p.Hide()
	case popupHitBatchSnooze1h:
		p.owner.handlePopupAction(kind, p.items)
		p.Hide()
	case popupHitClose:
		p.Hide()
	}
}

func (p *ReminderPopupWindow) onDPIChanged(wp, lp uintptr) {
	newDPI := uint32(loword(wp))
	if newDPI < 96 {
		newDPI = 96
	}
	p.dpi = newDPI
	if p.theme != nil {
		p.theme.Rebuild(p.dpi)
	} else {
		p.theme = NewGDITheme(p.dpi)
	}
	if lp != 0 {
		suggested := (*RECT)(uintptrToPtr(lp))
		_, _, _ = procSetWindowPos.Call(
			p.hwnd,
			0,
			uintptr(suggested.Left),
			uintptr(suggested.Top),
			uintptr(suggested.Width()),
			uintptr(suggested.Height()),
			SWP_NOZORDER|SWP_NOACTIVATE,
		)
	}
	_, _, _ = procInvalidateRect.Call(p.hwnd, 0, 0)
}

func reminderPopupWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	popupMu.Lock()
	p := popupMap[hwnd]
	popupMu.Unlock()
	if p == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return ret
	}

	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		p.onPaint()
		return 0
	case WM_DPICHANGED:
		p.onDPIChanged(wp, lp)
		return 0
	case WM_MOUSEMOVE:
		idx := p.hitTest(getXParam(lp), getYParam(lp))
		if idx != p.hoverIdx {
			p.hoverIdx = idx
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case WM_SETCURSOR:
		if loword(lp) == HTCLIENT {
			if p.hoverIdx >= 0 {
				_, _, _ = procSetCursor.Call(loadCursor(IDC_HAND))
			} else {
				_, _, _ = procSetCursor.Call(loadCursor(IDC_ARROW))
			}
			return 1
		}
	case WM_LBUTTONUP:
		p.handleClick(getXParam(lp), getYParam(lp))
		return 0
	case WM_CLOSE:
		p.Hide()
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return ret
}
