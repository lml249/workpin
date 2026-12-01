//go:build windows

package winapp

import (
	"fmt"
	"strings"
	"time"

	"workpin/internal/config"
	"workpin/internal/core"
)

type hitKind int

const (
	hitNone hitKind = iota
	hitModeCycle
	hitReloadConfig
	hitCloseBtn
	hitPrevUnfinishedToggle
	hitPrevTransfer
	hitSectionToggle
	hitTemplateDrawerToggle
	hitTemplateSelect
	hitTemplateCreate
	hitTaskToggleExpand
	hitTaskDone
	hitStepToggle
	hitPathCopy
	hitPathOpen
	hitTaskSnooze1h
	hitTaskSnooze2h
	hitTaskMuteToday
	hitManualSetDueDate
	hitManualToggleWaiting
	hitManualDelete
	hitTodoToggle
	hitTodoWaiting
	hitTodoPin
	hitTodoDelete
	hitInputSubmit
	hitOpacity75
	hitOpacity85
	hitOpacity95
	hitOpacity100
	hitPinLockToggle
	hitEdgeTabExpand
)

// hitItem 统一描述可交互元素的屏幕客户区坐标与绑定业务标识，绘制与命中严格复用同一坐标。
type hitItem struct {
	rect        RECT
	kind        hitKind
	monthKey    string
	instanceKey string
	stepID      string
	todoID      string
	taskID      string
	path        string
	label       string
	title       string
}

type uiRuntimeState struct {
	scrollY          int32
	maxScrollY       int32
	hoverIdx         int
	expandedTasks    map[string]bool
	collapsedSec     map[string]bool
	prevExpanded      bool
	templateOpen      bool
	tplSelectedTaskID string
	tplInputFocused   bool
	inputFocused      bool
	edgeCollapsed    bool
	edgeStripHovered bool
	pinLocked        bool
	opacityOverride  float64
	toastText        string
	toastIsError     bool
	toastUntil       time.Time
	pulseKeys        map[string]time.Time
}

func newUIRuntimeState() *uiRuntimeState {
	return &uiRuntimeState{
		hoverIdx:      -1,
		expandedTasks: make(map[string]bool),
		collapsedSec: map[string]bool{
			"completed": true,
			"waiting":   true,
			"upcoming":  true,
		},
		pulseKeys: make(map[string]time.Time),
	}
}

func taskStateKey(monthKey, instanceKey string) string {
	return monthKey + "|" + instanceKey
}

type layoutResult struct {
	hits            []hitItem
	headerRect      RECT
	bodyViewport    RECT
	inputBoxRect    RECT
	tplInputBoxRect RECT
	contentH        int32
	maxScrollY      int32
}

type viewRenderer struct {
	hdc             uintptr
	theme           *GDITheme
	dpi             uint32
	snap            ViewSnapshot
	ui              *uiRuntimeState
	client          RECT
	hits            []hitItem
	clipBox         RECT
	clipping        bool
	tplInputBoxRect RECT
}

func (r *viewRenderer) s(logical int) int32 {
	return int32(Scale(logical, r.dpi))
}

func (r *viewRenderer) addHit(item hitItem) int {
	if r.clipping {
		clipped, ok := intersectRect(item.rect, r.clipBox)
		if !ok {
			return -1
		}
		item.rect = clipped
	}
	idx := len(r.hits)
	r.hits = append(r.hits, item)
	return idx
}

func (r *viewRenderer) isHovered(idx int) bool {
	return idx >= 0 && r.ui != nil && r.ui.hoverIdx == idx
}

// renderView 在离屏 DC 上完成整帧布局与绘制，并返回严格同步的命中表与布局几何。
func renderView(hdc uintptr, theme *GDITheme, snap ViewSnapshot, ui *uiRuntimeState, clientRect RECT) layoutResult {
	r := &viewRenderer{
		hdc:    hdc,
		theme:  theme,
		dpi:    theme.DPI,
		snap:   snap,
		ui:     ui,
		client: clientRect,
		hits:   make([]hitItem, 0, 64),
	}

	if ui != nil && ui.edgeCollapsed {
		return r.renderCollapsedEdgeStrip()
	}

	bw := BorderWidth(r.dpi)
	mode := r.effectiveWindowMode()
	// 1. 窗口底色（贴桌面模式采用微暖低饱和底色）
	winBg := ColBgWindow
	winBorder := ColBorderWindow
	if mode == config.WindowModeDesktopPin {
		winBg = ColBgDesktopPin
		winBorder = ColBorderDesktopPin
	}
	FillRectColor(hdc, theme, clientRect, winBg)

	// 2. 顶部状态栏
	headerH := r.s(HeaderHeightLogical)
	headerRect := RECT{Left: clientRect.Left, Top: clientRect.Top, Right: clientRect.Right, Bottom: clientRect.Top + headerH}
	r.drawHeader(headerRect)

	curY := headerRect.Bottom

	// 2.5 悬浮置顶模式紧凑控制子条（透明度 75%/85%/95%/100% + 锁定防误拖）
	if mode == config.WindowModePinTop {
		curY = r.drawPinTopSubbar(curY)
	}

	// 3. 告警横幅区（缺失节假日表 / 配置重载错误 / 备份恢复提示 / 只读修复提示）
	curY = r.drawBanners(curY)

	// 4. 底部输入框区域预留
	footerH := r.s(FooterHeightLogical)
	footerRect := RECT{
		Left:   clientRect.Left,
		Top:    max32(curY, clientRect.Bottom-footerH),
		Right:  clientRect.Right,
		Bottom: clientRect.Bottom,
	}

	// 5. 可滚动主体区域
	bodyViewport := RECT{
		Left:   clientRect.Left + int32(bw),
		Top:    curY,
		Right:  clientRect.Right - int32(bw),
		Bottom: footerRect.Top,
	}
	contentH, maxScrollY := r.drawBody(bodyViewport)

	// 6. 底部输入框容器与提交按钮
	inputBoxRect := r.drawFooter(footerRect)

	// 7. 页内 Toast 浮动提示条（位于底部输入框上方）
	r.drawToast(footerRect.Top)

	// 8. 窗口外边框
	DrawRectBorder(hdc, theme, clientRect, winBorder, bw)

	return layoutResult{
		hits:            r.hits,
		headerRect:      headerRect,
		bodyViewport:    bodyViewport,
		inputBoxRect:    inputBoxRect,
		tplInputBoxRect: r.tplInputBoxRect,
		contentH:        contentH,
		maxScrollY:      maxScrollY,
	}
}

// edgeStripCounts 统计贴边短条所需的今日待处理数与本月进行中数（均排除已完成）。
// 红格包含 TodayFocus 未完成项与未完成临时待办 ManualTodos（按 TodoID 去重），黄格包含 InProgress 未完成项；
// 不计入 PrevMonthUnfinished、Upcoming、WaitingDeps、Completed。
func edgeStripCounts(snap ViewSnapshot) (todayPending, inProgress int) {
	return CountEdgeStripTasks(snap.MonthView)
}

// drawCollapsedEdgeStrip 在指定客户区矩形内绘制 4 格无文字彩色切片短条（全直角，贴屏侧无边框，悬停高亮朝桌面侧边框）。
func drawCollapsedEdgeStrip(hdc uintptr, theme *GDITheme, snap ViewSnapshot, ui *uiRuntimeState, stripRc RECT, leftSide bool) {
	if stripRc.Width() <= 0 || stripRc.Height() <= 0 || theme == nil {
		return
	}
	dpi := theme.DPI
	bw := int32(BorderWidth(dpi))
	hovered := ui != nil && ui.edgeStripHovered
	outerBW := bw
	if hovered {
		hoverBW := max32(2, int32(Scale(2, dpi)))
		if hoverBW > outerBW {
			outerBW = hoverBW
		}
	}

	// 先以边框/缝隙底色铺满短条矩形，天然形成上、下、朝桌面侧边框及 3 条格间缝隙
	FillRectColor(hdc, theme, stripRc, ColEdgeSlotFrame)

	// 横向：贴屏一侧不留边框、色块直抵屏幕边缘；朝桌面一侧保留边框宽度
	var slotLeft, slotRight int32
	if leftSide {
		slotLeft = stripRc.Left
		slotRight = stripRc.Right - outerBW
	} else {
		slotLeft = stripRc.Left + outerBW
		slotRight = stripRc.Right
	}
	if slotRight <= slotLeft {
		slotLeft = stripRc.Left
		slotRight = stripRc.Right
	}

	// 纵向：固定 4 格 + 3 条 2px 缝隙，余数补给最底一格确保满高严丝合缝
	gap := int32(Scale(2, dpi))
	topY := stripRc.Top + bw
	botY := stripRc.Bottom - bw
	avail := (botY - topY) - 3*gap
	if avail < 4 {
		gap = 0
		topY = stripRc.Top
		botY = stripRc.Bottom
		avail = botY - topY
	}
	if avail <= 0 {
		return
	}

	baseH := avail / 4
	rem := avail % 4

	todayPending, inProgress := edgeStripCounts(snap)
	st := ComputeEdgeStripSlots(todayPending, inProgress)

	curY := topY
	for i := 0; i < 4; i++ {
		h := baseH
		if i == 3 {
			h += rem
		}
		if h <= 0 {
			continue
		}
		cellRc := RECT{Left: slotLeft, Top: curY, Right: slotRight, Bottom: curY + h}
		var col uint32
		switch st.Slots[i] {
		case EdgeSlotRed:
			col = ColEdgeSlotRed
		case EdgeSlotYellow:
			col = ColEdgeSlotYellow
		default:
			col = ColEdgeSlotGreen
		}
		FillRectColor(hdc, theme, cellRc, col)

		// 溢出时在第 4 格（最底格）居中绘制直径约 4px 的暖白实心圆点
		if i == 3 && st.Overflow {
			cx := (cellRc.Left + cellRc.Right) / 2
			cy := (cellRc.Top + cellRc.Bottom) / 2
			rad := max32(1, int32(Scale(2, dpi)))
			maxRadW := (cellRc.Width() - 2) / 2
			maxRadH := (cellRc.Height() - 2) / 2
			if maxRadW >= 1 && rad > maxRadW {
				rad = maxRadW
			}
			if maxRadH >= 1 && rad > maxRadH {
				rad = maxRadH
			}
			DrawCircleDot(hdc, theme, cx, cy, rad, ColEdgeSlotOverflowDot)
		}
		curY += h + gap
	}

	// 悬停在短条上时，朝桌面一侧边框加粗并高亮为石板蓝
	if hovered {
		var hoverRc RECT
		if leftSide {
			hoverRc = RECT{
				Left:   max32(stripRc.Left, stripRc.Right-outerBW),
				Top:    stripRc.Top,
				Right:  stripRc.Right,
				Bottom: stripRc.Bottom,
			}
		} else {
			hoverRc = RECT{
				Left:   stripRc.Left,
				Top:    stripRc.Top,
				Right:  min32(stripRc.Right, stripRc.Left+outerBW),
				Bottom: stripRc.Bottom,
			}
		}
		FillRectColor(hdc, theme, hoverRc, ColEdgeStripHover)
	}
}

// renderCollapsedEdgeStrip 绘制贴边自动隐藏收起态的 4 格无文字彩色切片短条。
func (r *viewRenderer) renderCollapsedEdgeStrip() layoutResult {
	side := config.EdgeSideRight
	if r.snap.UIState.EdgeSide == config.EdgeSideLeft ||
		(r.snap.UIState.EdgeSide == "" && r.snap.Settings.EdgeSide == config.EdgeSideLeft) {
		side = config.EdgeSideLeft
	}
	leftSide := side == config.EdgeSideLeft

	stripRc := workRectToRECT(ComputeEdgeStripClientRect(
		r.client.Width(),
		r.client.Height(),
		side,
		r.s(edgeStripLogicalW),
		r.s(edgeStripLogicalH),
		r.s(HeaderHeightLogical),
	))
	drawCollapsedEdgeStrip(r.hdc, r.theme, r.snap, r.ui, stripRc, leftSide)
	r.addHit(hitItem{rect: stripRc, kind: hitEdgeTabExpand})

	return layoutResult{
		hits: r.hits,
	}
}

func (r *viewRenderer) drawPinTopSubbar(y int32) int32 {
	h := r.s(PinSubbarHeightLogical)
	rc := RECT{Left: r.client.Left, Top: y, Right: r.client.Right, Bottom: y + h}
	FillRectColor(r.hdc, r.theme, rc, ColBgSubtle)
	DrawLine(r.hdc, r.theme, rc.Left, rc.Bottom-1, rc.Right, rc.Bottom-1, ColBorderDivider, BorderWidth(r.dpi))

	padX := r.s(12)
	curX := rc.Left + padX
	lblW := r.s(44)
	lblRc := RECT{Left: curX, Top: rc.Top, Right: curX + lblW, Bottom: rc.Bottom}
	DrawTextInRect(r.hdc, "透明度", lblRc, r.theme.FontCaption, ColTextMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	curX += lblW + r.s(4)

	curOp := r.snap.Settings.Opacity
	if r.ui != nil && r.ui.opacityOverride > 0 {
		curOp = r.ui.opacityOverride
	}
	if curOp <= 0 {
		curOp = 0.95
	}

	presets := []struct {
		label string
		val   float64
		kind  hitKind
	}{
		{"75%", 0.75, hitOpacity75},
		{"85%", 0.85, hitOpacity85},
		{"95%", 0.95, hitOpacity95},
		{"100%", 1.00, hitOpacity100},
	}
	pillH := r.s(20)
	pillY := rc.Top + (h-pillH)/2
	bw := BorderWidth(r.dpi)
	for _, p := range presets {
		pw := r.s(36)
		pRc := RECT{Left: curX, Top: pillY, Right: curX + pw, Bottom: pillY + pillH}
		idx := r.addHit(hitItem{rect: pRc, kind: p.kind})
		active := curOp >= p.val-0.03 && curOp <= p.val+0.03
		bg := ColBgCard
		border := ColBorderCard
		txt := ColTextSecondary
		if active {
			bg = ColAccentPrimarySoft
			border = ColAccentPrimaryBorder
			txt = ColAccentPrimary
		} else if r.isHovered(idx) {
			bg = ColBgCardHover
			border = ColBorderCardHover
		}
		DrawRoundRect(r.hdc, r.theme, pRc, r.s(4), bg, true, border, bw)
		DrawTextInRect(r.hdc, p.label, pRc, r.theme.FontBadgeNum, txt, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		curX += pw + r.s(4)
	}

	// 右侧：锁定防误拖开关
	lockW := r.s(64)
	lockRc := RECT{Left: rc.Right - padX - lockW, Top: pillY, Right: rc.Right - padX, Bottom: pillY + pillH}
	lockIdx := r.addHit(hitItem{rect: lockRc, kind: hitPinLockToggle})
	locked := r.ui != nil && r.ui.pinLocked
	lBg := ColBgCard
	lBorder := ColBorderCard
	lTxt := ColTextSecondary
	lLabel := "未锁定"
	if locked {
		lBg = ColWarnSoft
		lBorder = ColWarnBorder
		lTxt = ColWarnText
		lLabel = "已锁定"
	} else if r.isHovered(lockIdx) {
		lBg = ColBgCardHover
		lBorder = ColBorderCardHover
	}
	DrawRoundRect(r.hdc, r.theme, lockRc, r.s(4), lBg, true, lBorder, bw)
	DrawTextInRect(r.hdc, lLabel, lockRc, r.theme.FontBadgeNum, lTxt, DT_CENTER|DT_VCENTER|DT_SINGLELINE)

	return rc.Bottom
}

func (r *viewRenderer) drawHeader(rc RECT) {
	FillRectColor(r.hdc, r.theme, rc, ColBgHeader)
	DrawLine(r.hdc, r.theme, rc.Left, rc.Bottom-1, rc.Right, rc.Bottom-1, ColBorderDivider, BorderWidth(r.dpi))

	padX := r.s(12)
	btnSize := r.s(26)
	gap := r.s(6)
	btnY := rc.Top + (rc.Height()-btnSize)/2

	// 最右侧：关闭/收起按钮
	closeRect := RECT{Left: rc.Right - padX - btnSize, Top: btnY, Right: rc.Right - padX, Bottom: btnY + btnSize}
	closeIdx := r.addHit(hitItem{rect: closeRect, kind: hitCloseBtn})
	r.drawIconButton(closeRect, r.isHovered(closeIdx), false)
	DrawIconClose(r.hdc, r.theme, closeRect.Left+(btnSize-r.s(12))/2, closeRect.Top+(btnSize-r.s(12))/2, ColTextSecondary, r.dpi)

	// 重载配置按钮
	reloadRect := RECT{Left: closeRect.Left - gap - btnSize, Top: btnY, Right: closeRect.Left - gap, Bottom: btnY + btnSize}
	reloadIdx := r.addHit(hitItem{rect: reloadRect, kind: hitReloadConfig})
	r.drawIconButton(reloadRect, r.isHovered(reloadIdx), false)
	DrawIconReload(r.hdc, r.theme, reloadRect.Left+(btnSize-r.s(12))/2, reloadRect.Top+(btnSize-r.s(12))/2, ColTextSecondary, r.dpi)

	// 模式切换胶囊按钮（贴边 / 置顶 / 贴桌面）
	mode := r.effectiveWindowMode()
	modeLabel := "贴边"
	switch mode {
	case config.WindowModePinTop:
		modeLabel = "置顶"
	case config.WindowModeDesktopPin:
		modeLabel = "贴桌面"
	}
	modeW := MeasureTextWidth(r.hdc, modeLabel, r.theme.FontCaption) + r.s(26)
	modeRect := RECT{Left: reloadRect.Left - gap - modeW, Top: btnY, Right: reloadRect.Left - gap, Bottom: btnY + btnSize}
	modeIdx := r.addHit(hitItem{rect: modeRect, kind: hitModeCycle})
	isPinned := mode == config.WindowModePinTop
	r.drawIconButton(modeRect, r.isHovered(modeIdx), isPinned)

	iconX := modeRect.Left + r.s(6)
	iconY := modeRect.Top + (btnSize-r.s(12))/2
	iconCol := ColTextSecondary
	if isPinned {
		iconCol = ColAccentPrimary
	}
	switch mode {
	case config.WindowModePinTop:
		DrawIconPinTop(r.hdc, r.theme, iconX, iconY, true, iconCol, r.dpi)
	case config.WindowModeDesktopPin:
		DrawIconDesktopPin(r.hdc, r.theme, iconX, iconY, iconCol, r.dpi)
	default:
		leftSide := r.snap.UIState.EdgeSide == config.EdgeSideLeft || (r.snap.UIState.EdgeSide == "" && r.snap.Settings.EdgeSide == config.EdgeSideLeft)
		DrawIconEdgeHide(r.hdc, r.theme, iconX, iconY, leftSide, iconCol, r.dpi)
	}
	modeTextRc := RECT{Left: iconX + r.s(15), Top: modeRect.Top, Right: modeRect.Right - r.s(4), Bottom: modeRect.Bottom}
	DrawTextInRect(r.hdc, modeLabel, modeTextRc, r.theme.FontCaption, iconCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE)

	// 左侧标题与副标题（当前日期 + 本月第 N 工作日）
	leftMax := modeRect.Left - r.s(8)
	now := r.snap.Now
	if now.IsZero() {
		now = time.Now()
	}
	titleText := fmt.Sprintf("%d年%d月", now.Year(), int(now.Month()))
	titleRc := RECT{Left: rc.Left + padX, Top: rc.Top + r.s(8), Right: leftMax, Bottom: rc.Top + r.s(30)}
	DrawTextInRect(r.hdc, titleText, titleRc, r.theme.FontHeaderMonth, ColTextPrimary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

	dayTag := "休息日"
	if r.snap.IsTodayWorkday && r.snap.WorkdayIndex > 0 {
		dayTag = fmt.Sprintf("第%d工作日", r.snap.WorkdayIndex)
	}
	subText := fmt.Sprintf("%02d-%02d %s · %s", int(now.Month()), now.Day(), weekdayCN(now.Weekday()), dayTag)
	subRc := RECT{Left: rc.Left + padX, Top: rc.Top + r.s(30), Right: leftMax, Bottom: rc.Bottom - r.s(6)}
	DrawTextInRect(r.hdc, subText, subRc, r.theme.FontCaption, ColTextSecondary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func (r *viewRenderer) effectiveWindowMode() string {
	if r.snap.UIState.WindowMode != "" {
		return r.snap.UIState.WindowMode
	}
	if r.snap.Settings.WindowMode != "" {
		return r.snap.Settings.WindowMode
	}
	return config.WindowModeEdgeHide
}

func (r *viewRenderer) drawIconButton(rc RECT, hovered bool, active bool) {
	fill := ColBgHeader
	border := ColBgHeader
	hasBorder := false
	if active {
		fill = ColAccentPrimarySoft
		border = ColAccentPrimaryBorder
		hasBorder = true
	}
	if hovered {
		fill = ColBgCardHover
		border = ColBorderCardHover
		hasBorder = true
	}
	DrawRoundRect(r.hdc, r.theme, rc, r.s(4), fill, hasBorder, border, BorderWidth(r.dpi))
}

func (r *viewRenderer) drawBanners(startY int32) int32 {
	type banner struct {
		text      string
		bgCol     uint32
		borderCol uint32
		textCol   uint32
	}
	var banners []banner
	if r.snap.ReadOnlyRepair {
		msg := "只读修复模式：主数据文件损坏且无可用备份，请先备份修复 data.json"
		if r.snap.RecoveryNotice != "" {
			msg = "只读修复：" + r.snap.RecoveryNotice
		}
		banners = append(banners, banner{text: msg, bgCol: ColDangerSoft, borderCol: ColDangerBorder, textCol: ColDangerText})
	} else if r.snap.RecoveryNotice != "" {
		banners = append(banners, banner{text: r.snap.RecoveryNotice, bgCol: ColWarnSoft, borderCol: ColWarnBorder, textCol: ColWarnText})
	}
	if r.snap.ConfigError != "" {
		banners = append(banners, banner{text: "配置重载失败：" + r.snap.ConfigError, bgCol: ColDangerSoft, borderCol: ColDangerBorder, textCol: ColDangerText})
	}
	if r.snap.MonthView != nil {
		if len(r.snap.MonthView.MissingHolidayYears) > 0 {
			years := make([]string, 0, len(r.snap.MonthView.MissingHolidayYears))
			for _, y := range r.snap.MonthView.MissingHolidayYears {
				years = append(years, fmt.Sprintf("%d", y))
			}
			banners = append(banners, banner{
				text:      fmt.Sprintf("未配置 %s 年节假日表，当前按周一至周五兜底", strings.Join(years, "/")),
				bgCol:     ColWarnSoft,
				borderCol: ColWarnBorder,
				textCol:   ColWarnText,
			})
		} else if len(r.snap.MonthView.Warnings) > 0 {
			banners = append(banners, banner{
				text:      r.snap.MonthView.Warnings[0],
				bgCol:     ColWarnSoft,
				borderCol: ColWarnBorder,
				textCol:   ColWarnText,
			})
		}
	}

	y := startY
	h := r.s(BannerHeightLogical)
	bw := BorderWidth(r.dpi)
	for _, b := range banners {
		rc := RECT{Left: r.client.Left + int32(bw), Top: y, Right: r.client.Right - int32(bw), Bottom: y + h}
		FillRectColor(r.hdc, r.theme, rc, b.bgCol)
		DrawLine(r.hdc, r.theme, rc.Left, rc.Bottom-1, rc.Right, rc.Bottom-1, b.borderCol, bw)
		textRc := RECT{Left: rc.Left + r.s(10), Top: rc.Top, Right: rc.Right - r.s(10), Bottom: rc.Bottom}
		DrawTextInRect(r.hdc, b.text, textRc, r.theme.FontCaption, b.textCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		y += h
	}
	return y
}

func (r *viewRenderer) drawBody(viewport RECT) (int32, int32) {
	if viewport.Height() <= 0 || viewport.Width() <= 0 {
		return 0, 0
	}

	saved, _, _ := procSaveDC.Call(r.hdc)
	_, _, _ = procIntersectClipRect.Call(
		r.hdc,
		uintptr(viewport.Left), uintptr(viewport.Top),
		uintptr(viewport.Right), uintptr(viewport.Bottom),
	)
	r.clipBox = viewport
	r.clipping = true

	scrollY := int32(0)
	if r.ui != nil && r.ui.scrollY > 0 {
		scrollY = r.ui.scrollY
	}

	padX := r.s(10)
	scrollBarReserve := r.s(8)
	left := viewport.Left + padX
	right := viewport.Right - padX - scrollBarReserve
	if right < left+r.s(100) {
		right = viewport.Right - padX
	}

	startY := viewport.Top + r.s(8) - scrollY
	y := startY

	mv := r.snap.MonthView
	if mv == nil {
		emptyRc := RECT{Left: left, Top: y + r.s(20), Right: right, Bottom: y + r.s(44)}
		DrawTextInRect(r.hdc, "暂无任务数据", emptyRc, r.theme.FontBody, ColTextMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		y += r.s(60)
	} else {
		// 0. 上月未清零提示条与折叠列表
		if len(mv.PrevMonthUnfinished) > 0 {
			y = r.drawPrevUnfinishedBlock(left, right, y, mv.PrevMonthUnfinished)
			y += r.s(8)
		}

		// 1. 今日重点 / 逾期提醒
		y = r.drawSectionHeader(left, right, y, "today", "今日重点 / 逾期提醒", len(mv.TodayFocus), ColDangerText)
		if !r.isSectionCollapsed("today") {
			if len(mv.TodayFocus) == 0 {
				y = r.drawEmptyHint(left, right, y, "今日暂无到期或逾期项")
			} else {
				for _, item := range mv.TodayFocus {
					y = r.drawTaskCard(left, right, y, item, true)
					y += r.s(6)
				}
			}
		}
		y += r.s(6)

		activeInProgress, waitingTasks, activeTodos, waitingTodos := PartitionWaitingItems(mv)

		// 2. 本月周期进行中（顶部带「+ 随来随办」模板快捷展开条）
		y = r.drawSectionHeader(left, right, y, "in_progress", "本月周期进行中", len(activeInProgress), ColAccentPrimary)
		if !r.isSectionCollapsed("in_progress") {
			if len(mv.Templates) > 0 {
				y = r.drawTemplateDrawer(left, right, y, mv.Templates)
				y += r.s(6)
			}
			if len(activeInProgress) == 0 {
				y = r.drawEmptyHint(left, right, y, "本月暂无进行中的周期任务")
			} else {
				for _, item := range activeInProgress {
					y = r.drawTaskCard(left, right, y, item, false)
					y += r.s(6)
				}
			}
		}
		y += r.s(6)

		// 3. 临时待办
		y = r.drawSectionHeader(left, right, y, "todos", "临时待办", len(activeTodos), ColTextPrimary)
		if !r.isSectionCollapsed("todos") {
			if len(activeTodos) == 0 {
				y = r.drawEmptyHint(left, right, y, "在下方输入框输入内容并回车添加")
			} else {
				for _, td := range activeTodos {
					y = r.drawManualTodoRow(left, right, y, td)
					y += r.s(5)
				}
			}
		}
		y += r.s(6)

		// 3.5 等待中（手动标为等待中，或已预约未来提醒日的随来随办；不占胶囊红/黄格）
		waitingTotal := len(waitingTasks) + len(waitingTodos)
		y = r.drawSectionHeader(left, right, y, "deferred_waiting", "等待中", waitingTotal, ColWarnText)
		if !r.isSectionCollapsed("deferred_waiting") {
			if waitingTotal == 0 {
				y = r.drawEmptyHint(left, right, y, "暂无等待中的事项（点击「等」或预约未来提醒日将归入此处）")
			} else {
				for _, item := range waitingTasks {
					y = r.drawTaskCard(left, right, y, item, false)
					y += r.s(6)
				}
				for _, td := range waitingTodos {
					y = r.drawManualTodoRow(left, right, y, td)
					y += r.s(5)
				}
			}
		}
		y += r.s(6)

		// 4. 折叠区：本月已完成 / 待前置完成 / 未到期预告
		y = r.drawSectionHeader(left, right, y, "completed", "本月已完成", len(mv.Completed), ColSuccessText)
		if !r.isSectionCollapsed("completed") {
			if len(mv.Completed) == 0 {
				y = r.drawEmptyHint(left, right, y, "本月尚无已完成周期任务")
			} else {
				for _, item := range mv.Completed {
					y = r.drawTaskCard(left, right, y, item, false)
					y += r.s(5)
				}
			}
		}
		y += r.s(4)

		y = r.drawSectionHeader(left, right, y, "waiting", "待前置完成", len(mv.WaitingDeps), ColWarnText)
		if !r.isSectionCollapsed("waiting") {
			if len(mv.WaitingDeps) == 0 {
				y = r.drawEmptyHint(left, right, y, "暂无等待前置的任务")
			} else {
				for _, item := range mv.WaitingDeps {
					y = r.drawTaskCard(left, right, y, item, false)
					y += r.s(5)
				}
			}
		}
		y += r.s(4)

		y = r.drawSectionHeader(left, right, y, "upcoming", "未到期预告", len(mv.Upcoming), ColTextMuted)
		if !r.isSectionCollapsed("upcoming") {
			if len(mv.Upcoming) == 0 {
				y = r.drawEmptyHint(left, right, y, "本月无更多未到期任务")
			} else {
				for _, item := range mv.Upcoming {
					y = r.drawTaskCard(left, right, y, item, false)
					y += r.s(5)
				}
			}
		}
	}

	y += r.s(12)
	contentH := y - startY
	maxScrollY := contentH - viewport.Height()
	if maxScrollY < 0 {
		maxScrollY = 0
	}

	// 自绘右侧细滚动条
	if maxScrollY > 0 {
		r.drawScrollbar(viewport, contentH, scrollY, maxScrollY)
	}

	r.clipping = false
	_, _, _ = procRestoreDC.Call(r.hdc, saved)
	return contentH, maxScrollY
}

func (r *viewRenderer) isSectionCollapsed(secKey string) bool {
	if r.ui == nil {
		return false
	}
	return r.ui.collapsedSec[secKey]
}

func (r *viewRenderer) drawScrollbar(viewport RECT, contentH, scrollY, maxScrollY int32) {
	barW := r.s(4)
	margin := r.s(3)
	trackH := viewport.Height() - margin*2
	if trackH <= 10 {
		return
	}
	thumbH := int32(int64(trackH) * int64(viewport.Height()) / int64(contentH))
	minThumb := r.s(24)
	if thumbH < minThumb {
		thumbH = minThumb
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	avail := trackH - thumbH
	thumbY := viewport.Top + margin
	if maxScrollY > 0 && avail > 0 {
		clamped := scrollY
		if clamped > maxScrollY {
			clamped = maxScrollY
		}
		thumbY += int32(int64(avail) * int64(clamped) / int64(maxScrollY))
	}
	rc := RECT{
		Left:   viewport.Right - margin - barW,
		Top:    thumbY,
		Right:  viewport.Right - margin,
		Bottom: thumbY + thumbH,
	}
	DrawRoundRect(r.hdc, r.theme, rc, barW/2, ColScrollThumb, false, 0, 0)
}

func (r *viewRenderer) drawPrevUnfinishedBlock(left, right, y int32, items []core.PrevUnfinishedItem) int32 {
	barH := r.s(28)
	barRc := RECT{Left: left, Top: y, Right: right, Bottom: y + barH}
	idx := r.addHit(hitItem{rect: barRc, kind: hitPrevUnfinishedToggle})
	bg := ColWarnSoft
	if r.isHovered(idx) {
		bg = ColBgCardHover
	}
	DrawRoundRect(r.hdc, r.theme, barRc, r.s(6), bg, true, ColWarnBorder, BorderWidth(r.dpi))

	expanded := r.ui != nil && r.ui.prevExpanded
	DrawIconChevron(r.hdc, r.theme, barRc.Left+r.s(8), barRc.Top+(barH-r.s(12))/2, expanded, ColWarnText, r.dpi)
	label := fmt.Sprintf("上月未清零 %d 项（点击展开转入本月）", len(items))
	textRc := RECT{Left: barRc.Left + r.s(24), Top: barRc.Top, Right: barRc.Right - r.s(8), Bottom: barRc.Bottom}
	DrawTextInRect(r.hdc, label, textRc, r.theme.FontCaption, ColWarnText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	y = barRc.Bottom

	if !expanded {
		return y
	}

	y += r.s(4)
	rowH := r.s(30)
	btnW := r.s(62)
	btnH := r.s(22)
	for _, it := range items {
		rowRc := RECT{Left: left, Top: y, Right: right, Bottom: y + rowH}
		DrawRoundRect(r.hdc, r.theme, rowRc, r.s(5), ColBgCard, true, ColWarnBorder, BorderWidth(r.dpi))

		btnRc := RECT{
			Left:   rowRc.Right - r.s(6) - btnW,
			Top:    rowRc.Top + (rowH-btnH)/2,
			Right:  rowRc.Right - r.s(6),
			Bottom: rowRc.Top + (rowH+btnH)/2,
		}
		displayTitle := core.FormatTaskDisplayTitle(it.Title, it.Note)
		bIdx := r.addHit(hitItem{
			rect:        btnRc,
			kind:        hitPrevTransfer,
			monthKey:    it.FromMonth,
			instanceKey: it.FromKey,
			title:       displayTitle,
		})
		bFill := ColAccentPrimarySoft
		if r.isHovered(bIdx) {
			bFill = ColAccentPrimary
		}
		bTextCol := ColAccentPrimary
		if r.isHovered(bIdx) {
			bTextCol = ColTextInverse
		}
		DrawRoundRect(r.hdc, r.theme, btnRc, r.s(4), bFill, true, ColAccentPrimaryBorder, BorderWidth(r.dpi))
		DrawTextInRect(r.hdc, "转入本月", btnRc, r.theme.FontCaption, bTextCol, DT_CENTER|DT_VCENTER|DT_SINGLELINE)

		title := displayTitle
		if it.OverdueReason != "" {
			title = title + " · " + it.OverdueReason
		} else if it.IsOverdue {
			title = title + " · 已逾期"
		}
		tRc := RECT{Left: rowRc.Left + r.s(8), Top: rowRc.Top, Right: btnRc.Left - r.s(6), Bottom: rowRc.Bottom}
		DrawTextInRect(r.hdc, title, tRc, r.theme.FontBody, ColTextPrimary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		y = rowRc.Bottom + r.s(4)
	}
	return y
}

func (r *viewRenderer) drawSectionHeader(left, right, y int32, secKey, title string, count int, accentCol uint32) int32 {
	h := r.s(24)
	rc := RECT{Left: left, Top: y, Right: right, Bottom: y + h}
	idx := r.addHit(hitItem{rect: rc, kind: hitSectionToggle, label: secKey})
	if r.isHovered(idx) {
		DrawRoundRect(r.hdc, r.theme, rc, r.s(4), ColBgSubtle, false, 0, 0)
	}

	expanded := !r.isSectionCollapsed(secKey)
	DrawIconChevron(r.hdc, r.theme, rc.Left+r.s(2), rc.Top+(h-r.s(12))/2, expanded, ColTextMuted, r.dpi)

	titleRc := RECT{Left: rc.Left + r.s(18), Top: rc.Top, Right: rc.Right - r.s(36), Bottom: rc.Bottom}
	DrawTextInRect(r.hdc, title, titleRc, r.theme.FontSection, accentCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

	badge := fmt.Sprintf("%d", count)
	bw := max32(r.s(20), MeasureTextWidth(r.hdc, badge, r.theme.FontBadgeNum)+r.s(10))
	bh := r.s(16)
	bRc := RECT{Left: rc.Right - bw - r.s(2), Top: rc.Top + (h-bh)/2, Right: rc.Right - r.s(2), Bottom: rc.Top + (h+bh)/2}
	DrawRoundRect(r.hdc, r.theme, bRc, bh/2, ColBgSubtle, false, 0, 0)
	DrawTextInRect(r.hdc, badge, bRc, r.theme.FontBadgeNum, ColTextSecondary, DT_CENTER|DT_VCENTER|DT_SINGLELINE)

	return rc.Bottom + r.s(4)
}

func (r *viewRenderer) drawEmptyHint(left, right, y int32, msg string) int32 {
	h := r.s(22)
	rc := RECT{Left: left + r.s(8), Top: y, Right: right - r.s(8), Bottom: y + h}
	DrawTextInRect(r.hdc, msg, rc, r.theme.FontCaption, ColTextDisabled, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	return rc.Bottom + r.s(2)
}

func (r *viewRenderer) drawTemplateDrawer(left, right, y int32, templates []core.TemplateView) int32 {
	barH := r.s(26)
	barRc := RECT{Left: left, Top: y, Right: right, Bottom: y + barH}
	idx := r.addHit(hitItem{rect: barRc, kind: hitTemplateDrawerToggle})
	bg := ColAccentPrimarySoft
	if r.isHovered(idx) {
		bg = ColBgCardHover
	}
	DrawRoundRect(r.hdc, r.theme, barRc, r.s(5), bg, true, ColAccentPrimaryBorder, BorderWidth(r.dpi))
	DrawIconPlus(r.hdc, r.theme, barRc.Left+r.s(8), barRc.Top+(barH-r.s(12))/2, ColAccentPrimary, r.dpi)
	txt := fmt.Sprintf("随来随办模板（%d）", len(templates))
	tRc := RECT{Left: barRc.Left + r.s(24), Top: barRc.Top, Right: barRc.Right - r.s(20), Bottom: barRc.Bottom}
	DrawTextInRect(r.hdc, txt, tRc, r.theme.FontCaption, ColAccentPrimary, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	open := r.ui != nil && r.ui.templateOpen
	DrawIconChevron(r.hdc, r.theme, barRc.Right-r.s(16), barRc.Top+(barH-r.s(12))/2, open, ColAccentPrimary, r.dpi)

	y = barRc.Bottom
	if !open {
		return y
	}

	// 1) 模板选择芯片行（自动解析有效选中模板，配置重载导致原 ID 不存在时回落第 1 个）
	selectedID := ""
	selectedTitle := ""
	if r.ui != nil {
		selectedID = r.ui.tplSelectedTaskID
	}
	foundSelected := false
	for _, tpl := range templates {
		if tpl.TaskID == selectedID {
			selectedTitle = tpl.Title
			foundSelected = true
			break
		}
	}
	if !foundSelected && len(templates) > 0 {
		selectedID = templates[0].TaskID
		selectedTitle = templates[0].Title
	}

	y += r.s(5)
	chipH := r.s(22)
	gap := r.s(5)
	curX := left
	for _, tpl := range templates {
		lbl := tpl.Title
		w := MeasureTextWidth(r.hdc, lbl, r.theme.FontCaption) + r.s(14)
		maxW := right - left
		if w > maxW {
			w = maxW
		}
		if curX+w > right && curX > left {
			curX = left
			y += chipH + r.s(4)
		}
		cRc := RECT{Left: curX, Top: y, Right: curX + w, Bottom: y + chipH}
		cIdx := r.addHit(hitItem{rect: cRc, kind: hitTemplateSelect, taskID: tpl.TaskID, title: tpl.Title})
		selected := tpl.TaskID == selectedID
		cBg := ColBgCard
		cBorder := ColAccentPrimaryBorder
		cTxt := ColAccentPrimary
		if selected {
			cBg = ColAccentPrimary
			cBorder = ColAccentPrimary
			cTxt = ColTextInverse
			if r.isHovered(cIdx) {
				cBg = ColAccentPrimaryHover
				cBorder = ColAccentPrimaryHover
			}
		} else if r.isHovered(cIdx) {
			cBg = ColAccentPrimarySoft
		}
		DrawRoundRect(r.hdc, r.theme, cRc, r.s(4), cBg, true, cBorder, BorderWidth(r.dpi))
		DrawTextInRect(r.hdc, lbl, cRc, r.theme.FontCaption, cTxt, DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		curX += w + gap
	}
	y += chipH + r.s(5)

	// 2) 备注/批次内联输入行：左侧圆角底框（承载原生 EDIT 控件）+ 右侧 [+ 新建] 按钮
	rowH := r.s(28)
	btnW := r.s(54)
	btnGap := r.s(6)
	boxRc := RECT{Left: left, Top: y, Right: right - btnW - btnGap, Bottom: y + rowH}
	borderCol := ColBorderCard
	if r.ui != nil && r.ui.tplInputFocused {
		borderCol = ColAccentPrimary
	}
	DrawRoundRect(r.hdc, r.theme, boxRc, r.s(5), ColBgInput, true, borderCol, BorderWidth(r.dpi))

	editH := r.s(18)
	editTop := boxRc.Top + (boxRc.Height()-editH)/2
	r.tplInputBoxRect = RECT{
		Left:   boxRc.Left + r.s(6),
		Top:    editTop,
		Right:  boxRc.Right - r.s(6),
		Bottom: editTop + editH,
	}

	createRc := RECT{Left: boxRc.Right + btnGap, Top: y, Right: right, Bottom: y + rowH}
	createIdx := r.addHit(hitItem{
		rect:   createRc,
		kind:   hitTemplateCreate,
		taskID: selectedID,
		title:  selectedTitle,
	})
	createBg := ColAccentPrimary
	if r.isHovered(createIdx) {
		createBg = ColAccentPrimaryHover
	}
	DrawRoundRect(r.hdc, r.theme, createRc, r.s(5), createBg, false, 0, 0)
	DrawTextInRect(r.hdc, "+ 新建", createRc, r.theme.FontCaption, ColTextInverse, DT_CENTER|DT_VCENTER|DT_SINGLELINE)

	return y + rowH
}

func (r *viewRenderer) drawTaskCard(left, right, y int32, item core.TaskItemView, inTodayFocus bool) int32 {
	// 若 TodayFocus 中包含的是到期临时待办，委托临时待办行渲染
	if item.Kind == core.ItemKindTodo {
		td := core.ManualTodoView{
			ID:         item.TodoID,
			Title:      item.Title,
			Done:       item.Status == core.StatusDone,
			Waiting:    item.Waiting,
			IsDueToday: item.IsDueToday,
			IsOverdue:  item.IsOverdue,
		}
		return r.drawManualTodoRow(left, right, y, td)
	}

	key := taskStateKey(item.MonthKey, item.InstanceKey)
	expanded := r.ui != nil && r.ui.expandedTasks[key]
	isDone := item.Status == core.StatusDone
	isPulsing := r.isTaskPulsing(key)
	isManual := item.ScheduleType == config.ScheduleTypeManualRecurring
	displayTitle := core.FormatTaskDisplayTitle(item.Title, item.Note)

	// 先计算卡片总高度（两遍测量太重，此处用精确累加）
	pad := r.s(8)
	headerH := r.s(36)
	bodyH := int32(0)
	innerW := (right - left) - pad*2 - r.s(4)

	var hintH int32
	if expanded {
		if strings.TrimSpace(item.Hint) != "" {
			hintH = max32(r.s(20), MeasureWrappedTextHeight(r.hdc, item.Hint, r.theme.FontCaption, innerW-r.s(12))+r.s(10))
			bodyH += hintH + r.s(6)
		}
		if len(item.Steps) > 0 {
			bodyH += r.s(18) // 进度条行
			bodyH += int32(len(item.Steps)) * r.s(22)
			bodyH += r.s(4)
		}
		if len(item.Paths) > 0 {
			bodyH += int32(len(item.Paths)) * r.s(26)
			bodyH += r.s(4)
		}
		bodyH += r.s(28) // 底部微按钮操作行 1
		if isManual && !isDone {
			bodyH += r.s(26) // 随来随办预约提醒快捷操作行 2
		}
	}

	totalH := headerH
	if expanded {
		totalH += bodyH + r.s(4)
	}

	cardRc := RECT{Left: left, Top: y, Right: right, Bottom: y + totalH}
	bg := ColBgCard
	border := ColBorderCard
	if isPulsing {
		if item.IsOverdue || item.StrongRemind {
			bg = ColPulseBgUrgent
			border = ColPulseBorderUrgent
		} else {
			bg = ColPulseBgInfo
			border = ColPulseBorderInfo
		}
	}
	DrawRoundRect(r.hdc, r.theme, cardRc, r.s(6), bg, true, border, BorderWidth(r.dpi))

	// 左侧语义装饰条（红边条：逾期/今日重点；琥珀条：等待中/待前置；蓝边条：进行中；绿边条：已完成）
	stripeCol := ColAccentPrimary
	if isDone {
		stripeCol = ColSuccessSolid
	} else if item.Waiting {
		stripeCol = ColWarnSolid
	} else if item.IsOverdue || inTodayFocus {
		stripeCol = ColDangerSolid
	} else if item.WaitingReason != "" {
		stripeCol = ColWarnSolid
	}
	stripeRc := RECT{Left: cardRc.Left + r.s(1), Top: cardRc.Top + r.s(4), Right: cardRc.Left + r.s(4), Bottom: cardRc.Bottom - r.s(4)}
	FillRectColor(r.hdc, r.theme, stripeRc, stripeCol)

	// 顶部主行：复选框 + 标题/元信息 + 展开箭头
	cbSize := r.s(14)
	cbRc := RECT{
		Left:   cardRc.Left + r.s(10),
		Top:    cardRc.Top + (headerH-cbSize)/2,
		Right:  cardRc.Left + r.s(10) + cbSize,
		Bottom: cardRc.Top + (headerH+cbSize)/2,
	}
	cbHitRc := RECT{Left: cbRc.Left - r.s(4), Top: cardRc.Top + r.s(4), Right: cbRc.Right + r.s(4), Bottom: cardRc.Top + headerH - r.s(4)}
	r.addHit(hitItem{rect: cbHitRc, kind: hitTaskDone, monthKey: item.MonthKey, instanceKey: item.InstanceKey, title: displayTitle})
	fillCol := ColAccentPrimary
	if isDone {
		fillCol = ColSuccessSolid
	}
	DrawIconCheckbox(r.hdc, r.theme, cbRc.Left, cbRc.Top, isDone, fillCol, r.dpi)

	// 点击卡片头部右侧区域展开/收起
	expandRc := RECT{Left: cbHitRc.Right + r.s(2), Top: cardRc.Top, Right: cardRc.Right, Bottom: cardRc.Top + headerH}
	r.addHit(hitItem{rect: expandRc, kind: hitTaskToggleExpand, monthKey: item.MonthKey, instanceKey: item.InstanceKey})

	DrawIconChevron(r.hdc, r.theme, cardRc.Right-r.s(18), cardRc.Top+(headerH-r.s(12))/2, expanded, ColTextMuted, r.dpi)

	titleFont := r.theme.FontCardTitle
	titleCol := ColTextPrimary
	if isDone {
		titleFont = r.theme.FontBodyStrike
		titleCol = ColTextDisabled
	}
	titleRc := RECT{Left: cbRc.Right + r.s(8), Top: cardRc.Top + r.s(4), Right: cardRc.Right - r.s(22), Bottom: cardRc.Top + r.s(21)}
	DrawTextInRect(r.hdc, displayTitle, titleRc, titleFont, titleCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

	// 副标题元信息（逾期/日期/步骤进度/等待原因）
	meta, metaCol := formatTaskMeta(item)
	metaRc := RECT{Left: cbRc.Right + r.s(8), Top: cardRc.Top + r.s(20), Right: cardRc.Right - r.s(22), Bottom: cardRc.Top + headerH - r.s(2)}
	DrawTextInRect(r.hdc, meta, metaRc, r.theme.FontCaption, metaCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

	if !expanded {
		return cardRc.Bottom
	}

	// --- 展开详情区 ---
	curY := cardRc.Top + headerH + r.s(2)
	innerL := cardRc.Left + r.s(10)
	innerR := cardRc.Right - r.s(8)
	DrawLine(r.hdc, r.theme, innerL, curY-r.s(2), innerR, curY-r.s(2), ColBorderDivider, BorderWidth(r.dpi))

	// 1) hint 操作备忘条
	if hintH > 0 {
		hRc := RECT{Left: innerL, Top: curY, Right: innerR, Bottom: curY + hintH}
		DrawRoundRect(r.hdc, r.theme, hRc, r.s(4), ColBgSubtle, false, 0, 0)
		htRc := RECT{Left: hRc.Left + r.s(6), Top: hRc.Top + r.s(4), Right: hRc.Right - r.s(6), Bottom: hRc.Bottom - r.s(4)}
		DrawTextInRect(r.hdc, item.Hint, htRc, r.theme.FontCaption, ColTextSecondary, DT_LEFT|DT_WORDBREAK|DT_EDITCONTROL)
		curY = hRc.Bottom + r.s(6)
	}

	// 2) SOP 进度条与可逐项点击复选框
	if len(item.Steps) > 0 {
		doneCnt := 0
		for _, st := range item.Steps {
			if st.Done {
				doneCnt++
			}
		}
		progLabel := fmt.Sprintf("SOP 进度 %d/%d", doneCnt, len(item.Steps))
		lblRc := RECT{Left: innerL, Top: curY, Right: innerL + r.s(86), Bottom: curY + r.s(14)}
		DrawTextInRect(r.hdc, progLabel, lblRc, r.theme.FontCaption, ColTextSecondary, DT_LEFT|DT_VCENTER|DT_SINGLELINE)

		barTrack := RECT{Left: lblRc.Right + r.s(6), Top: curY + r.s(5), Right: innerR, Bottom: curY + r.s(10)}
		DrawRoundRect(r.hdc, r.theme, barTrack, r.s(2), ColBgSubtle, false, 0, 0)
		if doneCnt > 0 {
			fillW := int32(int64(barTrack.Width()) * int64(doneCnt) / int64(len(item.Steps)))
			if fillW < r.s(4) {
				fillW = r.s(4)
			}
			barFill := RECT{Left: barTrack.Left, Top: barTrack.Top, Right: barTrack.Left + fillW, Bottom: barTrack.Bottom}
			barCol := ColAccentPrimary
			if doneCnt == len(item.Steps) {
				barCol = ColSuccessSolid
			}
			DrawRoundRect(r.hdc, r.theme, barFill, r.s(2), barCol, false, 0, 0)
		}
		curY += r.s(18)

		stepRowH := r.s(22)
		for _, st := range item.Steps {
			stRc := RECT{Left: innerL, Top: curY, Right: innerR, Bottom: curY + stepRowH}
			stIdx := r.addHit(hitItem{
				rect:        stRc,
				kind:        hitStepToggle,
				monthKey:    item.MonthKey,
				instanceKey: item.InstanceKey,
				stepID:      st.ID,
			})
			if r.isHovered(stIdx) {
				DrawRoundRect(r.hdc, r.theme, stRc, r.s(3), ColBgCardHover, false, 0, 0)
			}
			DrawIconCheckbox(r.hdc, r.theme, stRc.Left+r.s(2), stRc.Top+(stepRowH-r.s(14))/2, st.Done, ColSuccessSolid, r.dpi)
			stFont := r.theme.FontBody
			stCol := ColTextPrimary
			if st.Done {
				stFont = r.theme.FontBodyStrike
				stCol = ColTextDisabled
			}
			stTxt := st.Text
			if !st.Required {
				stTxt += "（可选）"
			}
			stTxtRc := RECT{Left: stRc.Left + r.s(20), Top: stRc.Top, Right: stRc.Right - r.s(4), Bottom: stRc.Bottom}
			DrawTextInRect(r.hdc, stTxt, stTxtRc, stFont, stCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
			curY += stepRowH
		}
		curY += r.s(4)
	}

	// 3) paths 快捷芯片（「复制」「打开目录」双动作）
	if len(item.Paths) > 0 {
		pRowH := r.s(24)
		btnOpenW := r.s(54)
		btnCopyW := r.s(38)
		for _, p := range item.Paths {
			pRc := RECT{Left: innerL, Top: curY, Right: innerR, Bottom: curY + pRowH}
			DrawRoundRect(r.hdc, r.theme, pRc, r.s(4), ColBgSubtle, false, 0, 0)

			openRc := RECT{Left: pRc.Right - r.s(3) - btnOpenW, Top: pRc.Top + r.s(2), Right: pRc.Right - r.s(3), Bottom: pRc.Bottom - r.s(2)}
			openIdx := r.addHit(hitItem{rect: openRc, kind: hitPathOpen, path: p.Path, label: p.Label})
			r.drawMiniButton(openRc, "打开目录", r.isHovered(openIdx), false)

			copyRc := RECT{Left: openRc.Left - r.s(4) - btnCopyW, Top: pRc.Top + r.s(2), Right: openRc.Left - r.s(4), Bottom: pRc.Bottom - r.s(2)}
			copyIdx := r.addHit(hitItem{rect: copyRc, kind: hitPathCopy, path: p.Path, label: p.Label})
			r.drawMiniButton(copyRc, "复制", r.isHovered(copyIdx), false)

			lbl := p.Label
			if lbl == "" {
				lbl = p.Path
			}
			lblRc := RECT{Left: pRc.Left + r.s(6), Top: pRc.Top, Right: copyRc.Left - r.s(6), Bottom: pRc.Bottom}
			DrawTextInRect(r.hdc, lbl, lblRc, r.theme.FontCaption, ColTextSecondary, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
			curY += pRowH + r.s(2)
		}
		curY += r.s(4)
	}

	// 4) 底部微按钮区
	btnH := r.s(22)
	btnGap := r.s(5)
	doneLbl := "完成"
	if isDone {
		doneLbl = "撤销完成"
	}

	type cardAction struct {
		label   string
		kind    hitKind
		primary bool
		warn    bool
		arg     string
	}

	if !isManual {
		bx := innerL
		actions := []cardAction{
			{label: doneLbl, kind: hitTaskDone, primary: !isDone},
			{label: "推迟 1h", kind: hitTaskSnooze1h},
			{label: "推迟 2h", kind: hitTaskSnooze2h},
			{label: "今日不再提示", kind: hitTaskMuteToday},
		}
		for _, act := range actions {
			w := MeasureTextWidth(r.hdc, act.label, r.theme.FontCaption) + r.s(12)
			if bx+w > innerR {
				break
			}
			aRc := RECT{Left: bx, Top: curY, Right: bx + w, Bottom: curY + btnH}
			aIdx := r.addHit(hitItem{
				rect:        aRc,
				kind:        act.kind,
				monthKey:    item.MonthKey,
				instanceKey: item.InstanceKey,
				title:       displayTitle,
			})
			r.drawMiniButton(aRc, act.label, r.isHovered(aIdx), act.primary)
			bx += w + btnGap
		}
	} else {
		// 随来随办操作行 1：完成/撤销完成 + 等待中 + （到期/逾期时：推迟 1h / 今日静默）+ 删除
		row1 := []cardAction{
			{label: doneLbl, kind: hitTaskDone, primary: !isDone},
		}
		if !isDone {
			waitLbl := "等待中"
			if item.Waiting {
				waitLbl = "✓ 等待中"
			}
			row1 = append(row1, cardAction{
				label: waitLbl,
				kind:  hitManualToggleWaiting,
				warn:  item.Waiting,
			})
		}
		if !isDone && (item.IsDueToday || item.IsOverdue) {
			row1 = append(row1,
				cardAction{label: "推迟 1h", kind: hitTaskSnooze1h},
				cardAction{label: "今日静默", kind: hitTaskMuteToday},
			)
		}
		row1 = append(row1, cardAction{label: "删除", kind: hitManualDelete})

		bx := innerL
		for _, act := range row1 {
			w := MeasureTextWidth(r.hdc, act.label, r.theme.FontCaption) + r.s(12)
			if bx+w > innerR {
				break
			}
			aRc := RECT{Left: bx, Top: curY, Right: bx + w, Bottom: curY + btnH}
			aIdx := r.addHit(hitItem{
				rect:        aRc,
				kind:        act.kind,
				monthKey:    item.MonthKey,
				instanceKey: item.InstanceKey,
				title:       displayTitle,
			})
			if act.warn {
				r.drawWarnMiniButton(aRc, act.label, r.isHovered(aIdx))
			} else {
				r.drawMiniButton(aRc, act.label, r.isHovered(aIdx), act.primary)
			}
			bx += w + btnGap
		}

		// 随来随办操作行 2（仅未完成）：本月20日提醒 / 次月20日提醒 / 清除提醒
		if !isDone {
			curY += r.s(26)
			now := r.snap.Now
			if now.IsZero() {
				now = time.Now()
			}
			today := core.DateFromTime(now)
			thisMonth, nextMonth := core.ManualFollowUpDates(today, 20)

			var row2 []cardAction
			if thisMonth != nil {
				lbl := "本月20日提醒"
				active := item.ScheduledDate != nil && item.ScheduledDate.Equal(*thisMonth)
				if active {
					lbl = "✓ 本月20日"
				}
				row2 = append(row2, cardAction{
					label:   lbl,
					kind:    hitManualSetDueDate,
					primary: active,
					arg:     thisMonth.String(),
				})
			}
			nextLbl := "次月20日提醒"
			nextActive := item.ScheduledDate != nil && item.ScheduledDate.Equal(nextMonth)
			if nextActive {
				nextLbl = "✓ 次月20日"
			}
			row2 = append(row2, cardAction{
				label:   nextLbl,
				kind:    hitManualSetDueDate,
				primary: nextActive,
				arg:     nextMonth.String(),
			})
			if item.ScheduledDate != nil {
				row2 = append(row2, cardAction{
					label: "清除提醒",
					kind:  hitManualSetDueDate,
					arg:   "",
				})
			}

			bx2 := innerL
			for _, act := range row2 {
				w := MeasureTextWidth(r.hdc, act.label, r.theme.FontCaption) + r.s(12)
				if bx2+w > innerR {
					break
				}
				aRc := RECT{Left: bx2, Top: curY, Right: bx2 + w, Bottom: curY + btnH}
				aIdx := r.addHit(hitItem{
					rect:        aRc,
					kind:        act.kind,
					monthKey:    item.MonthKey,
					instanceKey: item.InstanceKey,
					label:       act.arg,
					title:       displayTitle,
				})
				r.drawMiniButton(aRc, act.label, r.isHovered(aIdx), act.primary)
				bx2 += w + btnGap
			}
		}
	}

	return cardRc.Bottom
}

func (r *viewRenderer) drawMiniButton(rc RECT, label string, hovered bool, primary bool) {
	fill := ColBgCard
	border := ColBorderCard
	txtCol := ColTextSecondary
	if primary {
		fill = ColAccentPrimary
		border = ColAccentPrimary
		txtCol = ColTextInverse
		if hovered {
			fill = ColAccentPrimaryHover
			border = ColAccentPrimaryHover
		}
	} else if hovered {
		fill = ColAccentPrimarySoft
		border = ColAccentPrimaryBorder
		txtCol = ColAccentPrimary
	}
	DrawRoundRect(r.hdc, r.theme, rc, r.s(4), fill, true, border, BorderWidth(r.dpi))
	DrawTextInRect(r.hdc, label, rc, r.theme.FontCaption, txtCol, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
}

func (r *viewRenderer) drawWarnMiniButton(rc RECT, label string, hovered bool) {
	fill := ColWarnSoft
	border := ColWarnBorder
	txtCol := ColWarnText
	if hovered {
		fill = ColBgCardHover
	}
	DrawRoundRect(r.hdc, r.theme, rc, r.s(4), fill, true, border, BorderWidth(r.dpi))
	DrawTextInRect(r.hdc, label, rc, r.theme.FontCaption, txtCol, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
}

func (r *viewRenderer) drawManualTodoRow(left, right, y int32, td core.ManualTodoView) int32 {
	hasMeta := (td.DueDate != nil && *td.DueDate != "") || (td.FromMonth != nil && *td.FromMonth != "") || (td.Waiting && !td.Done)
	rowH := r.s(30)
	if hasMeta {
		rowH = r.s(38)
	}
	rc := RECT{Left: left, Top: y, Right: right, Bottom: y + rowH}
	DrawRoundRect(r.hdc, r.theme, rc, r.s(5), ColBgCard, true, ColBorderCard, BorderWidth(r.dpi))

	if !td.Done && td.Waiting {
		stripe := RECT{Left: rc.Left + r.s(1), Top: rc.Top + r.s(4), Right: rc.Left + r.s(4), Bottom: rc.Bottom - r.s(4)}
		FillRectColor(r.hdc, r.theme, stripe, ColWarnSolid)
	} else if td.IsOverdue && !td.Done {
		stripe := RECT{Left: rc.Left + r.s(1), Top: rc.Top + r.s(4), Right: rc.Left + r.s(4), Bottom: rc.Bottom - r.s(4)}
		FillRectColor(r.hdc, r.theme, stripe, ColDangerSolid)
	}

	// 复选框
	cbSize := r.s(14)
	cbRc := RECT{Left: rc.Left + r.s(10), Top: rc.Top + (rowH-cbSize)/2, Right: rc.Left + r.s(10) + cbSize, Bottom: rc.Top + (rowH+cbSize)/2}
	cbHit := RECT{Left: cbRc.Left - r.s(4), Top: rc.Top, Right: cbRc.Right + r.s(4), Bottom: rc.Bottom}
	r.addHit(hitItem{rect: cbHit, kind: hitTodoToggle, todoID: td.ID, title: td.Title})
	DrawIconCheckbox(r.hdc, r.theme, cbRc.Left, cbRc.Top, td.Done, ColSuccessSolid, r.dpi)

	// 右侧操作按钮：删除、置顶、（未完成时）等待中「等」
	actSize := r.s(22)
	delRc := RECT{Left: rc.Right - r.s(6) - actSize, Top: rc.Top + (rowH-actSize)/2, Right: rc.Right - r.s(6), Bottom: rc.Top + (rowH+actSize)/2}
	delIdx := r.addHit(hitItem{rect: delRc, kind: hitTodoDelete, todoID: td.ID, title: td.Title})
	if r.isHovered(delIdx) {
		DrawRoundRect(r.hdc, r.theme, delRc, r.s(4), ColDangerSoft, false, 0, 0)
	}
	DrawIconClose(r.hdc, r.theme, delRc.Left+(actSize-r.s(12))/2, delRc.Top+(actSize-r.s(12))/2, ColTextMuted, r.dpi)

	pinRc := RECT{Left: delRc.Left - r.s(3) - actSize, Top: delRc.Top, Right: delRc.Left - r.s(3), Bottom: delRc.Bottom}
	pinIdx := r.addHit(hitItem{rect: pinRc, kind: hitTodoPin, todoID: td.ID, title: td.Title})
	if r.isHovered(pinIdx) {
		DrawRoundRect(r.hdc, r.theme, pinRc, r.s(4), ColAccentPrimarySoft, false, 0, 0)
	}
	DrawIconPinTop(r.hdc, r.theme, pinRc.Left+(actSize-r.s(12))/2, pinRc.Top+(actSize-r.s(12))/2, false, ColTextMuted, r.dpi)

	rightEdge := pinRc.Left - r.s(6)
	if !td.Done {
		waitRc := RECT{Left: pinRc.Left - r.s(3) - actSize, Top: pinRc.Top, Right: pinRc.Left - r.s(3), Bottom: pinRc.Bottom}
		waitIdx := r.addHit(hitItem{rect: waitRc, kind: hitTodoWaiting, todoID: td.ID, title: td.Title})
		waitTxtCol := ColTextMuted
		if td.Waiting {
			DrawRoundRect(r.hdc, r.theme, waitRc, r.s(4), ColWarnSoft, true, ColWarnBorder, BorderWidth(r.dpi))
			waitTxtCol = ColWarnText
		} else if r.isHovered(waitIdx) {
			DrawRoundRect(r.hdc, r.theme, waitRc, r.s(4), ColWarnSoft, false, 0, 0)
			waitTxtCol = ColWarnText
		}
		DrawTextInRect(r.hdc, "等", waitRc, r.theme.FontCaption, waitTxtCol, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		rightEdge = waitRc.Left - r.s(6)
	}

	// 文本区域
	txtFont := r.theme.FontBody
	txtCol := ColTextPrimary
	if td.Done {
		txtFont = r.theme.FontBodyStrike
		txtCol = ColTextDisabled
	} else if td.Waiting {
		txtCol = ColTextSecondary
	}
	if !hasMeta {
		tRc := RECT{Left: cbRc.Right + r.s(8), Top: rc.Top, Right: rightEdge, Bottom: rc.Bottom}
		DrawTextInRect(r.hdc, td.Title, tRc, txtFont, txtCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	} else {
		tRc := RECT{Left: cbRc.Right + r.s(8), Top: rc.Top + r.s(4), Right: rightEdge, Bottom: rc.Top + r.s(20)}
		DrawTextInRect(r.hdc, td.Title, tRc, txtFont, txtCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)

		var badges []string
		if !td.Done && td.Waiting {
			badges = append(badges, "等待中")
		}
		if td.FromMonth != nil && *td.FromMonth != "" {
			badges = append(badges, "转自 "+*td.FromMonth)
		}
		if td.DueDate != nil && *td.DueDate != "" {
			badges = append(badges, "截止 "+*td.DueDate)
		}
		bCol := ColTextMuted
		if !td.Done && td.Waiting {
			bCol = ColWarnText
		} else if td.IsOverdue && !td.Done {
			bCol = ColDangerText
		} else if td.IsDueToday && !td.Done {
			bCol = ColWarnText
		}
		mRc := RECT{Left: cbRc.Right + r.s(8), Top: rc.Top + r.s(20), Right: rightEdge, Bottom: rc.Bottom - r.s(2)}
		DrawTextInRect(r.hdc, strings.Join(badges, " · "), mRc, r.theme.FontCaption, bCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}

	return rc.Bottom
}

func (r *viewRenderer) drawFooter(rc RECT) RECT {
	FillRectColor(r.hdc, r.theme, rc, ColBgHeader)
	DrawLine(r.hdc, r.theme, rc.Left, rc.Top, rc.Right, rc.Top, ColBorderDivider, BorderWidth(r.dpi))

	padX := r.s(10)
	padY := r.s(8)
	boxRc := RECT{Left: rc.Left + padX, Top: rc.Top + padY, Right: rc.Right - padX, Bottom: rc.Bottom - padY}

	borderCol := ColBorderCard
	if r.ui != nil && r.ui.inputFocused {
		borderCol = ColAccentPrimary
	}
	DrawRoundRect(r.hdc, r.theme, boxRc, r.s(6), ColBgInput, true, borderCol, BorderWidth(r.dpi))

	btnW := r.s(28)
	btnRc := RECT{Left: boxRc.Right - btnW - r.s(2), Top: boxRc.Top + r.s(2), Right: boxRc.Right - r.s(2), Bottom: boxRc.Bottom - r.s(2)}
	btnIdx := r.addHit(hitItem{rect: btnRc, kind: hitInputSubmit})
	btnBg := ColAccentPrimary
	if r.isHovered(btnIdx) {
		btnBg = ColAccentPrimaryHover
	}
	DrawRoundRect(r.hdc, r.theme, btnRc, r.s(4), btnBg, false, 0, 0)
	DrawIconPlus(r.hdc, r.theme, btnRc.Left+(btnRc.Width()-r.s(12))/2, btnRc.Top+(btnRc.Height()-r.s(12))/2, ColTextInverse, r.dpi)

	// 原生 EDIT 子控件的内部定位矩形
	editH := r.s(18)
	editTop := boxRc.Top + (boxRc.Height()-editH)/2
	return RECT{
		Left:   boxRc.Left + r.s(8),
		Top:    editTop,
		Right:  btnRc.Left - r.s(6),
		Bottom: editTop + editH,
	}
}

func (r *viewRenderer) drawToast(footerTop int32) {
	if r.ui == nil || r.ui.toastText == "" {
		return
	}
	if !r.ui.toastUntil.IsZero() && time.Now().After(r.ui.toastUntil) {
		return
	}
	padX := r.s(14)
	h := r.s(28)
	margin := r.s(8)
	rc := RECT{
		Left:   r.client.Left + padX,
		Top:    footerTop - margin - h,
		Right:  r.client.Right - padX,
		Bottom: footerTop - margin,
	}
	bg := ColToastBg
	if r.ui.toastIsError {
		bg = ColDangerSolid
	}
	DrawRoundRect(r.hdc, r.theme, rc, r.s(6), bg, false, 0, 0)
	tRc := RECT{Left: rc.Left + r.s(10), Top: rc.Top, Right: rc.Right - r.s(10), Bottom: rc.Bottom}
	DrawTextInRect(r.hdc, r.ui.toastText, tRc, r.theme.FontCaption, ColTextInverse, DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func (r *viewRenderer) isTaskPulsing(key string) bool {
	if r.ui == nil || len(r.ui.pulseKeys) == 0 {
		return false
	}
	until, ok := r.ui.pulseKeys[key]
	if !ok {
		return false
	}
	return time.Now().Before(until)
}

func formatTaskMeta(item core.TaskItemView) (string, uint32) {
	text, tone := FormatTaskMeta(item)
	switch tone {
	case TaskMetaToneDisabled:
		return text, ColTextDisabled
	case TaskMetaToneAccent:
		return text, ColAccentPrimary
	case TaskMetaToneSuccess:
		return text, ColSuccessText
	case TaskMetaToneWarn:
		return text, ColWarnText
	case TaskMetaToneDanger:
		return text, ColDangerText
	default:
		return text, ColTextMuted
	}
}

func weekdayCN(w time.Weekday) string {
	switch w {
	case time.Sunday:
		return "周日"
	case time.Monday:
		return "周一"
	case time.Tuesday:
		return "周二"
	case time.Wednesday:
		return "周三"
	case time.Thursday:
		return "周四"
	case time.Friday:
		return "周五"
	case time.Saturday:
		return "周六"
	default:
		return ""
	}
}
