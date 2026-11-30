//go:build windows

package winapp

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// 所有系统 DLL 强制通过 windows.NewLazySystemDLL 仅从 System32 加载，严禁使用裸 syscall.NewLazyDLL。
var (
	dllUser32   = windows.NewLazySystemDLL("user32.dll")
	dllGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	dllShell32  = windows.NewLazySystemDLL("shell32.dll")
	dllKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dllShcore   = windows.NewLazySystemDLL("shcore.dll")
	dllAdvapi32 = windows.NewLazySystemDLL("advapi32.dll")
	dllWinmm    = windows.NewLazySystemDLL("winmm.dll")
)

// user32.dll 过程句柄
var (
	procRegisterClassExW              = dllUser32.NewProc("RegisterClassExW")
	procCreateWindowExW               = dllUser32.NewProc("CreateWindowExW")
	procDestroyWindow                 = dllUser32.NewProc("DestroyWindow")
	procShowWindow                    = dllUser32.NewProc("ShowWindow")
	procUpdateWindow                  = dllUser32.NewProc("UpdateWindow")
	procMoveWindow                    = dllUser32.NewProc("MoveWindow")
	procSetWindowPos                  = dllUser32.NewProc("SetWindowPos")
	procGetWindowRect                 = dllUser32.NewProc("GetWindowRect")
	procGetClientRect                 = dllUser32.NewProc("GetClientRect")
	procInvalidateRect                = dllUser32.NewProc("InvalidateRect")
	procBeginPaint                    = dllUser32.NewProc("BeginPaint")
	procEndPaint                      = dllUser32.NewProc("EndPaint")
	procGetDC                         = dllUser32.NewProc("GetDC")
	procReleaseDC                     = dllUser32.NewProc("ReleaseDC")
	procDefWindowProcW                = dllUser32.NewProc("DefWindowProcW")
	procCallWindowProcW               = dllUser32.NewProc("CallWindowProcW")
	procSetWindowLongPtrW             = dllUser32.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtrW             = dllUser32.NewProc("GetWindowLongPtrW")
	procGetMessageW                   = dllUser32.NewProc("GetMessageW")
	procTranslateMessage              = dllUser32.NewProc("TranslateMessage")
	procDispatchMessageW              = dllUser32.NewProc("DispatchMessageW")
	procPostQuitMessage               = dllUser32.NewProc("PostQuitMessage")
	procSendMessageW                  = dllUser32.NewProc("SendMessageW")
	procPostMessageW                  = dllUser32.NewProc("PostMessageW")
	procSetTimer                      = dllUser32.NewProc("SetTimer")
	procKillTimer                     = dllUser32.NewProc("KillTimer")
	procLoadCursorW                   = dllUser32.NewProc("LoadCursorW")
	procSetCursor                     = dllUser32.NewProc("SetCursor")
	procTrackMouseEvent               = dllUser32.NewProc("TrackMouseEvent")
	procSetCapture                    = dllUser32.NewProc("SetCapture")
	procReleaseCapture                = dllUser32.NewProc("ReleaseCapture")
	procGetFocus                      = dllUser32.NewProc("GetFocus")
	procSetFocus                      = dllUser32.NewProc("SetFocus")
	procGetWindowTextLengthW          = dllUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW                = dllUser32.NewProc("GetWindowTextW")
	procSetWindowTextW                = dllUser32.NewProc("SetWindowTextW")
	procMessageBoxW                   = dllUser32.NewProc("MessageBoxW")
	procFillRect                      = dllUser32.NewProc("FillRect")
	procDrawTextW                     = dllUser32.NewProc("DrawTextW")
	procSetLayeredWindowAttributes    = dllUser32.NewProc("SetLayeredWindowAttributes")
	procMonitorFromWindow             = dllUser32.NewProc("MonitorFromWindow")
	procMonitorFromPoint              = dllUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW               = dllUser32.NewProc("GetMonitorInfoW")
	procSetProcessDpiAwarenessContext = dllUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = dllUser32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = dllUser32.NewProc("GetDpiForWindow")
	procOpenClipboard                 = dllUser32.NewProc("OpenClipboard")
	procCloseClipboard                = dllUser32.NewProc("CloseClipboard")
	procEmptyClipboard                = dllUser32.NewProc("EmptyClipboard")
	procSetClipboardData              = dllUser32.NewProc("SetClipboardData")
	procGetCursorPos                  = dllUser32.NewProc("GetCursorPos")
	procScreenToClient                = dllUser32.NewProc("ScreenToClient")
	procSetForegroundWindow           = dllUser32.NewProc("SetForegroundWindow")
	procGetForegroundWindow           = dllUser32.NewProc("GetForegroundWindow")
	procAllowSetForegroundWindow      = dllUser32.NewProc("AllowSetForegroundWindow")
	procFindWindowW                   = dllUser32.NewProc("FindWindowW")
	procFindWindowExW                 = dllUser32.NewProc("FindWindowExW")
	procCreatePopupMenu               = dllUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = dllUser32.NewProc("AppendMenuW")
	procTrackPopupMenu                = dllUser32.NewProc("TrackPopupMenu")
	procTrackPopupMenuEx              = dllUser32.NewProc("TrackPopupMenuEx")
	procDestroyMenu                   = dllUser32.NewProc("DestroyMenu")
	procRegisterWindowMessageW        = dllUser32.NewProc("RegisterWindowMessageW")
	procMonitorFromRect               = dllUser32.NewProc("MonitorFromRect")
	procSystemParametersInfoW         = dllUser32.NewProc("SystemParametersInfoW")
	procGetShellWindow                = dllUser32.NewProc("GetShellWindow")
	procCreateIconIndirect            = dllUser32.NewProc("CreateIconIndirect")
	procDestroyIcon                   = dllUser32.NewProc("DestroyIcon")
	procMessageBeep                   = dllUser32.NewProc("MessageBeep")
	procIsWindowVisible               = dllUser32.NewProc("IsWindowVisible")
	procBringWindowToTop              = dllUser32.NewProc("BringWindowToTop")
	procSetWindowRgn                  = dllUser32.NewProc("SetWindowRgn")
	procGetSystemMetrics              = dllUser32.NewProc("GetSystemMetrics")
)

// gdi32.dll 过程句柄
var (
	procCreateCompatibleDC     = dllGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = dllGdi32.NewProc("CreateCompatibleBitmap")
	procDeleteDC               = dllGdi32.NewProc("DeleteDC")
	procDeleteObject           = dllGdi32.NewProc("DeleteObject")
	procSelectObject           = dllGdi32.NewProc("SelectObject")
	procBitBlt                 = dllGdi32.NewProc("BitBlt")
	procCreateSolidBrush       = dllGdi32.NewProc("CreateSolidBrush")
	procCreatePen              = dllGdi32.NewProc("CreatePen")
	procExtCreatePen           = dllGdi32.NewProc("ExtCreatePen")
	procCreateFontIndirectW    = dllGdi32.NewProc("CreateFontIndirectW")
	procSetBkMode              = dllGdi32.NewProc("SetBkMode")
	procSetBkColor             = dllGdi32.NewProc("SetBkColor")
	procSetTextColor           = dllGdi32.NewProc("SetTextColor")
	procRectangle              = dllGdi32.NewProc("Rectangle")
	procRoundRect              = dllGdi32.NewProc("RoundRect")
	procEllipse                = dllGdi32.NewProc("Ellipse")
	procArc                    = dllGdi32.NewProc("Arc")
	procMoveToEx               = dllGdi32.NewProc("MoveToEx")
	procLineTo                 = dllGdi32.NewProc("LineTo")
	procPolyline               = dllGdi32.NewProc("Polyline")
	procPolygon                = dllGdi32.NewProc("Polygon")
	procSaveDC                 = dllGdi32.NewProc("SaveDC")
	procRestoreDC              = dllGdi32.NewProc("RestoreDC")
	procIntersectClipRect      = dllGdi32.NewProc("IntersectClipRect")
	procGetStockObject         = dllGdi32.NewProc("GetStockObject")
	procGetDeviceCaps          = dllGdi32.NewProc("GetDeviceCaps")
	procCreateDIBSection       = dllGdi32.NewProc("CreateDIBSection")
	procCreateBitmap           = dllGdi32.NewProc("CreateBitmap")
	procCreateRectRgn          = dllGdi32.NewProc("CreateRectRgn")
	procCombineRgn             = dllGdi32.NewProc("CombineRgn")
)

// shell32.dll / kernel32.dll / shcore.dll / advapi32.dll / winmm.dll 过程句柄
var (
	procShellExecuteW      = dllShell32.NewProc("ShellExecuteW")
	procShellNotifyIconW   = dllShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW   = dllKernel32.NewProc("GetModuleHandleW")
	procGlobalAlloc        = dllKernel32.NewProc("GlobalAlloc")
	procGlobalLock         = dllKernel32.NewProc("GlobalLock")
	procGlobalUnlock       = dllKernel32.NewProc("GlobalUnlock")
	procGlobalFree         = dllKernel32.NewProc("GlobalFree")
	procGetDpiForMonitor   = dllShcore.NewProc("GetDpiForMonitor")
	procRegOpenKeyExW      = dllAdvapi32.NewProc("RegOpenKeyExW")
	procRegCreateKeyExW    = dllAdvapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW     = dllAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW    = dllAdvapi32.NewProc("RegDeleteValueW")
	procRegQueryValueExW   = dllAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey        = dllAdvapi32.NewProc("RegCloseKey")
	procPlaySoundW         = dllWinmm.NewProc("PlaySoundW")
	procTimeBeginPeriod    = dllWinmm.NewProc("timeBeginPeriod")
	procTimeEndPeriod      = dllWinmm.NewProc("timeEndPeriod")
)

// Win32 常用常量
const (
	CS_HREDRAW = 0x0002
	CS_VREDRAW = 0x0001

	WS_OVERLAPPED   = 0x00000000
	WS_POPUP        = 0x80000000
	WS_CHILD        = 0x40000000
	WS_VISIBLE      = 0x10000000
	WS_CLIPCHILDREN = 0x02000000
	WS_CLIPSIBLINGS = 0x04000000
	WS_MINIMIZEBOX  = 0x00020000

	WS_EX_TOPMOST    = 0x00000008
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_LAYERED    = 0x00080000
	WS_EX_NOACTIVATE = 0x08000000

	ES_LEFT        = 0x0000
	ES_AUTOHSCROLL = 0x0080

	EM_SETMARGINS   = 0x00D3
	EC_LEFTMARGIN   = 0x0001
	EC_RIGHTMARGIN  = 0x0002
	EM_SETCUEBANNER = 0x1501
	EN_SETFOCUS     = 0x0100
	EN_KILLFOCUS    = 0x0200

	SW_HIDE           = 0
	SW_SHOWNOACTIVATE = 4
	SW_SHOW           = 5
	SW_MINIMIZE       = 6
	SW_RESTORE        = 9

	WA_INACTIVE = 0

	ASFW_ANY = uintptr(0xFFFFFFFF)

	HWND_TOP       = uintptr(0)  // 0
	HWND_BOTTOM    = uintptr(1)
	HWND_TOPMOST   = ^uintptr(0) // -1
	HWND_NOTOPMOST = ^uintptr(1) // -2

	SWP_NOSIZE       = 0x0001
	SWP_NOMOVE       = 0x0002
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	SWP_FRAMECHANGED = 0x0020
	SWP_SHOWWINDOW   = 0x0040
	SWP_HIDEWINDOW   = 0x0080

	LWA_ALPHA = 0x00000002

	GWLP_WNDPROC = ^uintptr(3)  // -4
	GWL_STYLE    = ^uintptr(15) // -16
	GWL_EXSTYLE  = ^uintptr(19) // -20

	// 窗口消息
	WM_CREATE               = 0x0001
	WM_DESTROY              = 0x0002
	WM_MOVE                 = 0x0003
	WM_SIZE                 = 0x0005
	WM_ACTIVATE             = 0x0006
	WM_SETFOCUS             = 0x0007
	WM_KILLFOCUS            = 0x0008
	WM_PAINT                = 0x000F
	WM_CLOSE                = 0x0010
	WM_ERASEBKGND           = 0x0014
	WM_SETTINGCHANGE        = 0x001A
	WM_TIMECHANGE           = 0x001E
	WM_SETCURSOR            = 0x0020
	WM_GETMINMAXINFO        = 0x0024
	WM_SETFONT              = 0x0030
	WM_DISPLAYCHANGE        = 0x007E
	WM_NCHITTEST            = 0x0084
	WM_NCLBUTTONDOWN        = 0x00A1
	WM_KEYDOWN              = 0x0100
	WM_CHAR                 = 0x0102
	WM_IME_STARTCOMPOSITION = 0x010D
	WM_IME_ENDCOMPOSITION   = 0x010E
	WM_IME_COMPOSITION      = 0x010F
	WM_COMMAND              = 0x0111
	WM_TIMER                = 0x0113
	WM_CTLCOLOREDIT         = 0x0133
	WM_MOUSEMOVE            = 0x0200
	WM_LBUTTONDOWN          = 0x0201
	WM_LBUTTONUP            = 0x0202
	WM_RBUTTONUP            = 0x0205
	WM_MOUSEWHEEL           = 0x020A
	WM_POWERBROADCAST       = 0x0218
	WM_ENTERSIZEMOVE        = 0x0231
	WM_EXITSIZEMOVE         = 0x0232
	WM_MOUSELEAVE           = 0x02A3
	WM_DPICHANGED           = 0x02E0
	WM_APP                  = 0x8000
	WM_TRAYICON             = WM_APP + 101

	// 托盘与菜单常量
	NIM_ADD    = 0x00000000
	NIM_MODIFY = 0x00000001
	NIM_DELETE = 0x00000002

	NIF_MESSAGE = 0x00000001
	NIF_ICON    = 0x00000002
	NIF_TIP     = 0x00000004

	MF_STRING    = 0x00000000
	MF_SEPARATOR = 0x00000800
	MF_UNCHECKED = 0x00000000
	MF_CHECKED   = 0x00000008

	TPM_LEFTALIGN   = 0x0000
	TPM_RIGHTBUTTON = 0x0002
	TPM_NONOTIFY    = 0x0080
	TPM_RETURNCMD   = 0x0100

	SPI_SETWORKAREA            = 0x002F
	SPI_GETWORKAREA            = 0x0030
	SPI_GETCLIENTAREAANIMATION = 0x1042

	SM_REMOTESESSION = 0x1000

	RGN_OR = 2

	BI_RGB         = 0
	DIB_RGB_COLORS = 0

	// 音频播放常量（winmm.dll PlaySoundW）
	SND_ASYNC     = 0x0001
	SND_NODEFAULT = 0x0002
	SND_FILENAME  = 0x00020000

	HTCLIENT      = 1
	HTCAPTION     = 2
	HTLEFT        = 10
	HTRIGHT       = 11
	HTTOP         = 12
	HTTOPLEFT     = 13
	HTTOPRIGHT    = 14
	HTBOTTOM      = 15
	HTBOTTOMLEFT  = 16
	HTBOTTOMRIGHT = 17

	VK_RETURN = 0x0D
	VK_ESCAPE = 0x1B

	// GDI 常量
	SRCCOPY           = 0x00CC0020
	TRANSPARENT       = 1
	OPAQUE            = 2
	PS_SOLID          = 0
	PS_NULL           = 5
	PS_GEOMETRIC      = 0x00010000
	PS_ENDCAP_ROUND   = 0x00000000
	PS_JOIN_ROUND     = 0x00000000
	BS_SOLID          = 0
	NULL_BRUSH        = 5
	NULL_PEN          = 8
	CLEARTYPE_QUALITY = 5
	DEFAULT_CHARSET   = 1
	OUT_DEFAULT_PRECIS = 0
	CLIP_DEFAULT_PRECIS = 0
	DEFAULT_PITCH     = 0
	FF_DONTCARE       = 0
	FW_NORMAL         = 400
	FW_SEMIBOLD       = 600
	FW_BOLD           = 700
	LOGPIXELSX        = 88

	// DrawText 标志
	DT_LEFT         = 0x00000000
	DT_CENTER       = 0x00000001
	DT_RIGHT        = 0x00000002
	DT_VCENTER      = 0x00000004
	DT_WORDBREAK    = 0x00000010
	DT_SINGLELINE   = 0x00000020
	DT_CALCRECT     = 0x00000400
	DT_NOPREFIX     = 0x00000800
	DT_END_ELLIPSIS = 0x00008000
	DT_EDITCONTROL  = 0x00002000

	// 光标
	IDC_ARROW  = 32512
	IDC_IBEAM  = 32513
	IDC_HAND   = 32649
	IDC_SIZEWE = 32644
	IDC_SIZENS = 32645

	TME_LEAVE = 0x00000002

	MONITOR_DEFAULTTONEAREST = 0x00000002

	// DPI Awareness Context
	DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4

	// 剪贴板与内存
	CF_UNICODETEXT = 13
	GMEM_MOVEABLE  = 0x0002

	// MessageBox
	MB_OK              = 0x00000000
	MB_ICONERROR       = 0x00000010
	MB_ICONINFORMATION = 0x00000040

	// 电源事件（供 T06 扩展）
	PBT_APMRESUMEAUTOMATIC = 0x0012
	PBT_APMRESUMESUSPEND   = 0x0007
)

// Win32 基础结构体定义
type POINT struct {
	X int32
	Y int32
}

type RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

func (r RECT) Width() int32  { return r.Right - r.Left }
func (r RECT) Height() int32 { return r.Bottom - r.Top }

func (r RECT) Contains(x, y int32) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

func workRectToRECT(w WorkRect) RECT {
	return RECT{Left: w.Left, Top: w.Top, Right: w.Right, Bottom: w.Bottom}
}

func intersectRect(a, b RECT) (RECT, bool) {
	out := RECT{
		Left:   max32(a.Left, b.Left),
		Top:    max32(a.Top, b.Top),
		Right:  min32(a.Right, b.Right),
		Bottom: min32(a.Bottom, b.Bottom),
	}
	if out.Right <= out.Left || out.Bottom <= out.Top {
		return RECT{}, false
	}
	return out, true
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type MINMAXINFO struct {
	PtReserved     POINT
	PtMaxSize      POINT
	PtMaxPosition  POINT
	PtMinTrackSize POINT
	PtMaxTrackSize POINT
}

type LOGFONTW struct {
	LfHeight         int32
	LfWidth          int32
	LfEscapement     int32
	LfOrientation    int32
	LfWeight         int32
	LfItalic         byte
	LfUnderline      byte
	LfStrikeOut      byte
	LfCharSet        byte
	LfOutPrecision   byte
	LfClipPrecision  byte
	LfQuality        byte
	LfPitchAndFamily byte
	LfFaceName       [32]uint16
}

type LOGBRUSH struct {
	LbStyle uint32
	LbColor uint32
	LbHatch uintptr
}

type SCROLLINFO struct {
	CbSize    uint32
	FMask     uint32
	NMin      int32
	NMax      int32
	NPage     uint32
	NPos      int32
	NTrackPos int32
}

type TRACKMOUSEEVENT struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT
	DwFlags   uint32
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type ICONINFO struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	BmiHeader BITMAPINFOHEADER
	BmiColors [1]uint32
}

func registerWindowMessage(name string) uint32 {
	ret, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr(name))))
	return uint32(ret)
}

func getMonitorWorkAreaForRect(rc RECT) WorkRect {
	hmon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), MONITOR_DEFAULTTONEAREST)
	if hmon != 0 {
		var mi MONITORINFO
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
		if ok != 0 {
			return WorkRect{
				Left:   mi.RcWork.Left,
				Top:    mi.RcWork.Top,
				Right:  mi.RcWork.Right,
				Bottom: mi.RcWork.Bottom,
			}
		}
	}
	var spi RECT
	ok, _, _ := procSystemParametersInfoW.Call(SPI_GETWORKAREA, 0, uintptr(unsafe.Pointer(&spi)), 0)
	if ok != 0 && spi.Width() > 0 && spi.Height() > 0 {
		return WorkRect{Left: spi.Left, Top: spi.Top, Right: spi.Right, Bottom: spi.Bottom}
	}
	return WorkRect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
}

// uintptrToPtr 将 Win32 消息中的系统结构指针 lParam 安全转为 unsafe.Pointer（指向非 Go 托管内存）。
func uintptrToPtr(u uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&u))
}

func utf16Ptr(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

func getModuleHandle() uintptr {
	ret, _, _ := procGetModuleHandleW.Call(0)
	return ret
}

func loadCursor(id uintptr) uintptr {
	ret, _, _ := procLoadCursorW.Call(0, id)
	return ret
}

func getWindowDPI(hwnd uintptr) uint32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		ret, _, _ := procGetDpiForWindow.Call(hwnd)
		if ret >= 96 {
			return uint32(ret)
		}
	}
	hdc, _, _ := procGetDC.Call(hwnd)
	if hdc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(hdc, LOGPIXELSX)
		_, _, _ = procReleaseDC.Call(hwnd, hdc)
		if dpi >= 96 {
			return uint32(dpi)
		}
	}
	return 96
}

func getMonitorWorkArea(hwnd uintptr) RECT {
	var hmon uintptr
	if hwnd != 0 {
		hmon, _, _ = procMonitorFromWindow.Call(hwnd, MONITOR_DEFAULTTONEAREST)
	}
	if hmon == 0 {
		var pt POINT
		_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		// MonitorFromPoint 在 x64 上通过单 64 位参数传 POINT 值。
		packed := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
		hmon, _, _ = procMonitorFromPoint.Call(packed, MONITOR_DEFAULTTONEAREST)
	}
	var mi MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if hmon != 0 {
		ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
		if ok != 0 {
			return mi.RcWork
		}
	}
	return RECT{Left: 0, Top: 0, Right: 1366, Bottom: 728}
}

func getWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return windows.UTF16ToString(buf)
}

func setWindowText(hwnd uintptr, text string) {
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(text))))
}

func loword(v uintptr) uint16 {
	return uint16(v & 0xFFFF)
}

func hiword(v uintptr) uint16 {
	return uint16((v >> 16) & 0xFFFF)
}

func getXParam(lp uintptr) int32 {
	return int32(int16(lp & 0xFFFF))
}

func getYParam(lp uintptr) int32 {
	return int32(int16((lp >> 16) & 0xFFFF))
}

// ShowInfoMessageBox 弹出原生信息提示框。
func ShowInfoMessageBox(title, message string) {
	_, _, _ = procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(message))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		MB_OK|MB_ICONINFORMATION,
	)
}

// ShowErrorMessageBox 弹出原生错误提示框。
func ShowErrorMessageBox(title, message string) {
	_, _, _ = procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(message))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		MB_OK|MB_ICONERROR,
	)
}
