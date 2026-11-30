//go:build windows

package winapp

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Warm Paper Utility 全量 Win32 COLORREF (0x00BBGGRR) 常量表，严格对照 docs/UI_DESIGN.md。
const (
	// 中性表面（Surfaces）
	ColBgWindow      uint32 = 0x00F0F5F7 // #F7F5F0
	ColBgHeader      uint32 = 0x00E6ECEF // #EFECE6
	ColBgCard        uint32 = 0x00FFFFFF // #FFFFFF
	ColBgCardHover   uint32 = 0x00F5F9FB // #FBF9F5
	ColBgCardPressed uint32 = 0x00E6EEF2 // #F2EEE6
	ColBgSubtle      uint32 = 0x00EBF1F4 // #F4F1EB
	ColBgInput       uint32 = 0x00FFFFFF // #FFFFFF
	ColBgDesktopPin  uint32 = 0x00EEF3F5 // #F5F3EE

	// 文字层级（Ink / Typography）
	ColTextPrimary   uint32 = 0x002B241E // #1E242B
	ColTextSecondary uint32 = 0x00685C52 // #525C68
	ColTextMuted     uint32 = 0x007A7066 // #66707A
	ColTextDisabled  uint32 = 0x009E958C // #8C959E
	ColTextInverse   uint32 = 0x00FFFFFF // #FFFFFF

	// 边框、分割线与滚动条（Borders & Chrome）
	ColBorderWindow     uint32 = 0x00BCC8CF // #CFC8BC
	ColBorderCard       uint32 = 0x00D6DFE4 // #E4DFD6
	ColBorderCardHover  uint32 = 0x00B8C4CB // #CBC4B8
	ColBorderDivider    uint32 = 0x00DCE5EA // #EAE5DC
	ColBorderDesktopPin uint32 = 0x00D2DBDF // #DFDBD2
	ColScrollTrack      uint32 = 0x00F0F5F7 // #F7F5F0
	ColScrollThumb      uint32 = 0x00C0CCD2 // #D2CCC0
	ColScrollThumbHover uint32 = 0x00A0AEB5 // #B5AEA0

	// 语义强调色、脉冲高亮与贴边窄条（Semantic & Special）
	ColAccentPrimary       uint32 = 0x007D5C35 // #355C7D
	ColAccentPrimaryHover  uint32 = 0x00644929 // #294964
	ColAccentPrimarySoft   uint32 = 0x00F6F1EB // #EBF1F6
	ColAccentPrimaryBorder uint32 = 0x00D7C4AE // #AEC4D7

	ColDangerText   uint32 = 0x002938B9 // #B93829
	ColDangerSolid  uint32 = 0x003040C9 // #C94030
	ColDangerSoft   uint32 = 0x00EFF1FD // #FDF1EF
	ColDangerBorder uint32 = 0x00B7BDE9 // #E9BDB7

	ColWarnText   uint32 = 0x000A5B8F // #8F5B0A
	ColWarnSolid  uint32 = 0x00177FC4 // #C47F17
	ColWarnSoft   uint32 = 0x00E9F6FD // #FDF6E9
	ColWarnBorder uint32 = 0x00A2CFE8 // #E8CFA2

	ColSuccessText   uint32 = 0x00476B24 // #246B47
	ColSuccessSolid  uint32 = 0x005A852F // #2F855A
	ColSuccessSoft   uint32 = 0x00F1F7ED // #EDF7F1
	ColSuccessBorder uint32 = 0x00C9DFB8 // #B8DFC9

	ColPulseBorderInfo   uint32 = 0x007D5C35 // #355C7D
	ColPulseBgInfo       uint32 = 0x00F7EFE6 // #E6EFF7
	ColPulseBorderUrgent uint32 = 0x003040C9 // #C94030
	ColPulseBgUrgent     uint32 = 0x00E8EBFD // #FDEBE8

	ColEdgeStripBg         uint32 = 0x00DAE3E8 // #E8E3DA
	ColEdgeStripHover      uint32 = 0x007D5C35 // #355C7D
	ColEdgeStripBorder     uint32 = 0x00B4C1C9 // #C9C1B4
	ColEdgeTabBg           uint32 = 0x00F0F5F7 // #F7F5F0
	ColEdgeTabUrgentBg     uint32 = 0x003040C9 // #C94030
	ColEdgeSlotRed         uint32 = ColDangerText // 0x002938B9 / #B93829
	ColEdgeSlotYellow      uint32 = 0x001BA2E0    // #E0A21B
	ColEdgeSlotGreen       uint32 = 0x00669A3E    // #3E9A66
	ColEdgeSlotFrame       uint32 = 0x003B434A    // #4A433B
	ColEdgeSlotOverflowDot uint32 = ColBgWindow   // 0x00F0F5F7 / #F7F5F0

	ColToastBg uint32 = 0x003F352C // #2C353F
)

// 96 DPI 逻辑几何常量
const (
	DefaultWindowWidth  = 348
	DefaultWindowHeight = 620
	MinWindowWidth      = 300
	MaxWindowWidth      = 440
	MinWindowHeight     = 420
	MaxWindowHeight     = 920

	HeaderHeightLogical     = 56
	PinSubbarHeightLogical  = 28
	DeskSubbarHeightLogical = 24
	BannerHeightLogical     = 28
	FooterHeightLogical     = 46
	ScrollStepLogical       = 48
	ResizeGripLogical       = 5
)

// Scale 将 96 DPI 逻辑像素换算为当前显示器物理像素（四舍五入，正值保底为 1）。
func Scale(logical int, dpi uint32) int {
	if logical == 0 {
		return 0
	}
	if dpi == 0 {
		dpi = 96
	}
	v := (logical*int(dpi) + 48) / 96
	if v == 0 && logical > 0 {
		return 1
	}
	if v == 0 && logical < 0 {
		return -1
	}
	return v
}

// BorderWidth 按 UI_DESIGN.md 线宽约束返回细边框物理像素宽度：100%~150% 为 1px，200% 为 2px。
func BorderWidth(dpi uint32) int {
	if dpi >= 192 {
		return 2
	}
	return 1
}

// InitDPIAwareness 初始化 Per-Monitor DPI Aware v2，老版本 Windows 10 自动回退至 SetProcessDPIAware。
func InitDPIAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		ret, _, _ := procSetProcessDpiAwarenessContext.Call(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
		if ret != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

type penKey struct {
	color     uint32
	width     int32
	geometric bool
}

// GDITheme 缓存当前 DPI 下的全部字体、画刷与画笔句柄，防止 WM_PAINT 频繁创建与句柄泄漏。
type GDITheme struct {
	DPI uint32

	FontHeaderMonth uintptr
	FontPopupTitle  uintptr
	FontCardTitle   uintptr
	FontBody        uintptr
	FontBodyStrike  uintptr
	FontSection     uintptr
	FontCaption     uintptr
	FontBadgeNum    uintptr

	brushes map[uint32]uintptr
	pens    map[penKey]uintptr
}

// NewGDITheme 按指定 DPI 创建并初始化整套 GDI 资源缓存。
func NewGDITheme(dpi uint32) *GDITheme {
	if dpi < 96 {
		dpi = 96
	}
	t := &GDITheme{
		DPI:     dpi,
		brushes: make(map[uint32]uintptr, 32),
		pens:    make(map[penKey]uintptr, 32),
	}
	t.createFonts()
	return t
}

// Rebuild 在 DPI 变更时安全销毁旧资源并按新 DPI 重建缓存。
func (t *GDITheme) Rebuild(dpi uint32) {
	if dpi < 96 {
		dpi = 96
	}
	if t.DPI == dpi && t.FontBody != 0 {
		return
	}
	t.Destroy()
	t.DPI = dpi
	t.brushes = make(map[uint32]uintptr, 32)
	t.pens = make(map[penKey]uintptr, 32)
	t.createFonts()
}

// Destroy 彻底释放所有缓存的字体、画刷与画笔句柄。
func (t *GDITheme) Destroy() {
	if t == nil {
		return
	}
	deleteObj := func(h *uintptr) {
		if *h != 0 {
			_, _, _ = procDeleteObject.Call(*h)
			*h = 0
		}
	}
	deleteObj(&t.FontHeaderMonth)
	deleteObj(&t.FontPopupTitle)
	deleteObj(&t.FontCardTitle)
	deleteObj(&t.FontBody)
	deleteObj(&t.FontBodyStrike)
	deleteObj(&t.FontSection)
	deleteObj(&t.FontCaption)
	deleteObj(&t.FontBadgeNum)

	for k, h := range t.brushes {
		if h != 0 {
			_, _, _ = procDeleteObject.Call(h)
		}
		delete(t.brushes, k)
	}
	for k, h := range t.pens {
		if h != 0 {
			_, _, _ = procDeleteObject.Call(h)
		}
		delete(t.pens, k)
	}
}

func (t *GDITheme) createFonts() {
	t.FontHeaderMonth = createUIFont(15, FW_BOLD, false, t.DPI)
	t.FontPopupTitle = createUIFont(14, FW_BOLD, false, t.DPI)
	t.FontCardTitle = createUIFont(13, FW_SEMIBOLD, false, t.DPI)
	t.FontBody = createUIFont(12, FW_NORMAL, false, t.DPI)
	t.FontBodyStrike = createUIFont(12, FW_NORMAL, true, t.DPI)
	t.FontSection = createUIFont(11, FW_BOLD, false, t.DPI)
	t.FontCaption = createUIFont(11, FW_NORMAL, false, t.DPI)
	t.FontBadgeNum = createUIFont(10, FW_BOLD, false, t.DPI)
}

func createUIFont(logicalPx int, weight int32, strike bool, dpi uint32) uintptr {
	var lf LOGFONTW
	lf.LfHeight = -int32(Scale(logicalPx, dpi))
	lf.LfWeight = weight
	if strike {
		lf.LfStrikeOut = 1
	}
	lf.LfCharSet = DEFAULT_CHARSET
	lf.LfOutPrecision = OUT_DEFAULT_PRECIS
	lf.LfClipPrecision = CLIP_DEFAULT_PRECIS
	lf.LfQuality = CLEARTYPE_QUALITY
	lf.LfPitchAndFamily = DEFAULT_PITCH | FF_DONTCARE

	face, _ := windows.UTF16FromString("Microsoft YaHei UI")
	copy(lf.LfFaceName[:], face)

	h, _, _ := procCreateFontIndirectW.Call(uintptr(unsafe.Pointer(&lf)))
	return h
}

// Brush 返回并缓存指定 COLORREF 的实心画刷。
func (t *GDITheme) Brush(col uint32) uintptr {
	if h, ok := t.brushes[col]; ok && h != 0 {
		return h
	}
	h, _, _ := procCreateSolidBrush.Call(uintptr(col))
	if h != 0 {
		t.brushes[col] = h
	}
	return h
}

// Pen 返回并缓存指定颜色与宽度的实线画笔。
func (t *GDITheme) Pen(col uint32, width int) uintptr {
	if width <= 0 {
		width = 1
	}
	key := penKey{color: col, width: int32(width)}
	if h, ok := t.pens[key]; ok && h != 0 {
		return h
	}
	h, _, _ := procCreatePen.Call(PS_SOLID, uintptr(width), uintptr(col))
	if h != 0 {
		t.pens[key] = h
	}
	return h
}

// GeometricPen 返回带圆润端帽和拐角的几何画笔，用于清晰绘制 12×12/14×14 图标。
func (t *GDITheme) GeometricPen(col uint32, width int) uintptr {
	if width <= 0 {
		width = 1
	}
	key := penKey{color: col, width: int32(width), geometric: true}
	if h, ok := t.pens[key]; ok && h != 0 {
		return h
	}
	lb := LOGBRUSH{
		LbStyle: BS_SOLID,
		LbColor: col,
	}
	style := uintptr(PS_GEOMETRIC | PS_SOLID | PS_ENDCAP_ROUND | PS_JOIN_ROUND)
	h, _, _ := procExtCreatePen.Call(style, uintptr(width), uintptr(unsafe.Pointer(&lb)), 0, 0)
	if h == 0 {
		h, _, _ = procCreatePen.Call(PS_SOLID, uintptr(width), uintptr(col))
	}
	if h != 0 {
		t.pens[key] = h
	}
	return h
}
