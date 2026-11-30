//go:build windows

package winapp

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"workpin/internal/config"
)

const (
	trayIconUID = 1

	trayCmdToggleVisible = 2001
	trayCmdModeEdgeHide  = 2002
	trayCmdModePinTop    = 2003
	trayCmdModeDesktop   = 2004
	trayCmdReloadConfig  = 2005
	trayCmdOpenDataDir   = 2006
	trayCmdToggleAutoRun = 2007
	trayCmdExit          = 2008
)

// TrayIcon 管理系统托盘图标、矢量图钉 HICON 与原生右键菜单。
type TrayIcon struct {
	hwnd             uintptr
	hIcon            uintptr
	added            bool
	taskbarCreateMsg uint32
	lastTip          string
}

// NewTrayIcon 创建系统托盘管理器并动态生成零外部资源依赖的 WorkPin 图钉图标。
func NewTrayIcon(hwnd uintptr) *TrayIcon {
	return &TrayIcon{
		hwnd:             hwnd,
		hIcon:            createPinIcon(32),
		taskbarCreateMsg: registerWindowMessage("TaskbarCreated"),
	}
}

// TaskbarCreatedMsg 返回 Explorer 重建任务栏时广播的窗口消息 ID。
func (t *TrayIcon) TaskbarCreatedMsg() uint32 {
	if t == nil {
		return 0
	}
	return t.taskbarCreateMsg
}

// Add 向系统托盘注册图标。
func (t *TrayIcon) Add(pendingToday int) {
	if t == nil || t.hwnd == 0 {
		return
	}
	tip := formatTrayTooltip(pendingToday)
	nid := t.buildNID(tip)
	ok, _, _ := procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&nid)))
	if ok != 0 {
		t.added = true
		t.lastTip = tip
	}
}

// Readd 响应 TaskbarCreated 消息重新注册托盘图标。
func (t *TrayIcon) Readd(pendingToday int) {
	if t == nil || t.hwnd == 0 {
		return
	}
	t.added = false
	t.Add(pendingToday)
}

// UpdateTooltip 动态更新托盘悬浮提示文本（含今日未完成数）。
func (t *TrayIcon) UpdateTooltip(pendingToday int) {
	if t == nil || t.hwnd == 0 || !t.added {
		return
	}
	tip := formatTrayTooltip(pendingToday)
	if tip == t.lastTip {
		return
	}
	nid := t.buildNID(tip)
	ok, _, _ := procShellNotifyIconW.Call(NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
	if ok != 0 {
		t.lastTip = tip
	}
}

// Destroy 移除托盘图标并销毁动态生成的 HICON（零句柄泄漏）。
func (t *TrayIcon) Destroy() {
	if t == nil {
		return
	}
	if t.added && t.hwnd != 0 {
		var nid NOTIFYICONDATAW
		nid.CbSize = uint32(unsafe.Sizeof(nid))
		nid.Hwnd = t.hwnd
		nid.UID = trayIconUID
		_, _, _ = procShellNotifyIconW.Call(NIM_DELETE, uintptr(unsafe.Pointer(&nid)))
		t.added = false
	}
	if t.hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(t.hIcon)
		t.hIcon = 0
	}
}

func (t *TrayIcon) buildNID(tip string) NOTIFYICONDATAW {
	var nid NOTIFYICONDATAW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = t.hwnd
	nid.UID = trayIconUID
	nid.UFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP
	nid.UCallbackMessage = WM_TRAYICON
	nid.HIcon = t.hIcon
	if u16, err := windows.UTF16FromString(tip); err == nil {
		copy(nid.SzTip[:len(nid.SzTip)-1], u16)
	}
	return nid
}

func formatTrayTooltip(pendingToday int) string {
	if pendingToday > 0 {
		return fmt.Sprintf("WorkPin - 待办贴纸（今日待办 %d 项）", pendingToday)
	}
	return "WorkPin - 待办贴纸（今日已清零）"
}

// ShowContextMenu 弹出原生托盘右键菜单并返回选中的命令 ID（0 表示取消）。
func (t *TrayIcon) ShowContextMenu(visible bool, mode string, autoStart bool) uint32 {
	if t == nil || t.hwnd == 0 {
		return 0
	}
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return 0
	}
	defer procDestroyMenu.Call(hMenu)

	toggleLabel := "显示贴纸"
	if visible {
		toggleLabel = "隐藏贴纸"
	}

	appendMenu := func(flags uint32, id uintptr, label string) {
		var labelPtr *uint16
		if label != "" {
			labelPtr = utf16Ptr(label)
		}
		_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(labelPtr)))
		runtime.KeepAlive(labelPtr)
	}
	checked := func(ok bool) uint32 {
		if ok {
			return MF_STRING | MF_CHECKED
		}
		return MF_STRING | MF_UNCHECKED
	}

	// 严格按工单要求组织 9 项菜单结构
	appendMenu(MF_STRING, trayCmdToggleVisible, toggleLabel)
	appendMenu(MF_SEPARATOR, 0, "")
	appendMenu(checked(mode == config.WindowModeEdgeHide), trayCmdModeEdgeHide, "贴边自动隐藏")
	appendMenu(checked(mode == config.WindowModePinTop), trayCmdModePinTop, "悬浮置顶")
	appendMenu(checked(mode == config.WindowModeDesktopPin), trayCmdModeDesktop, "贴桌面背景")
	appendMenu(MF_SEPARATOR, 0, "")
	appendMenu(MF_STRING, trayCmdReloadConfig, "重新加载配置")
	appendMenu(MF_STRING, trayCmdOpenDataDir, "打开数据目录")
	appendMenu(checked(autoStart), trayCmdToggleAutoRun, "开机自启")
	appendMenu(MF_SEPARATOR, 0, "")
	appendMenu(MF_STRING, trayCmdExit, "退出 WorkPin")

	var pt POINT
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)

	cmd, _, _ := procTrackPopupMenuEx.Call(
		hMenu,
		TPM_LEFTALIGN|TPM_RIGHTBUTTON|TPM_RETURNCMD|TPM_NONOTIFY,
		uintptr(pt.X),
		uintptr(pt.Y),
		t.hwnd,
		0,
	)
	// 发送空消息促使系统正确关闭菜单状态
	_, _, _ = procPostMessageW.Call(t.hwnd, 0, 0, 0)
	return uint32(cmd)
}

// OpenDataDirInExplorer 调用 ShellExecuteW 打开数据目录。
func OpenDataDirInExplorer(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("open"))),
		uintptr(unsafe.Pointer(utf16Ptr(dataDir))),
		0, 0, SW_SHOW,
	)
	return ret > 32
}

// createPinIcon 在内存中用 32 位 BGRA DIBSection 动态绘制 Warm Paper 风格 WorkPin 矢量图钉 HICON。
// 所有临时位图句柄在 CreateIconIndirect 返回后立即释放。
func createPinIcon(size int) uintptr {
	if size < 16 {
		size = 16
	}
	var bi BITMAPINFO
	bi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bi.BmiHeader))
	bi.BmiHeader.BiWidth = int32(size)
	bi.BmiHeader.BiHeight = -int32(size) // top-down
	bi.BmiHeader.BiPlanes = 1
	bi.BmiHeader.BiBitCount = 32
	bi.BmiHeader.BiCompression = BI_RGB

	var bitsPtr unsafe.Pointer
	hColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0, 0,
	)
	if hColor == 0 || bitsPtr == nil {
		return 0
	}
	defer procDeleteObject.Call(hColor)

	pixels := unsafe.Slice((*uint32)(bitsPtr), size*size)
	setPx := func(x, y int, bgra uint32) {
		if x >= 0 && x < size && y >= 0 && y < size {
			pixels[y*size+x] = bgra
		}
	}

	// 圆角暖纸底徽章 + 群青图钉头 + 朱红高亮点 + 银灰针脚
	bgBadge := uint32(0xFFF7F5F0)    // #F7F5F0 (Warm Paper)
	borderCol := uint32(0xFF355C7D)  // #355C7D (Accent Primary)
	pinHeadCol := uint32(0xFFC94030) // #C94030 (Vermilion Pin Head)
	pinNeckCol := uint32(0xFF355C7D) // #355C7D (Pin Body)
	pinTipCol := uint32(0xFF525C68)  // #525C68 (Needle)

	// BGRA 字节序打包 helper
	packBGRA := func(argb uint32) uint32 { return argb }
	_ = packBGRA

	cx := float64(size-1) / 2.0
	cy := float64(size-1) / 2.0
	rad := float64(size)*0.45
	borderR := rad - float64(size)*0.07

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist2 := dx*dx + dy*dy
			if dist2 <= rad*rad {
				if dist2 >= borderR*borderR {
					setPx(x, y, borderCol)
				} else {
					setPx(x, y, bgBadge)
				}
			}
		}
	}

	// 绘制居中略倾的图钉图形（按比例缩放支持 16/32）
	s := func(f float64) int { return int(f*float64(size) + 0.5) }
	// 顶帽（朱红圆角矩形）
	for y := s(0.22); y <= s(0.36); y++ {
		for x := s(0.30); x <= s(0.70); x++ {
			setPx(x, y, pinHeadCol)
		}
	}
	// 钉身（群青窄腰）
	for y := s(0.36); y <= s(0.54); y++ {
		for x := s(0.41); x <= s(0.59); x++ {
			setPx(x, y, pinNeckCol)
		}
	}
	// 钉盘（群青宽底）
	for y := s(0.53); y <= s(0.61); y++ {
		for x := s(0.27); x <= s(0.73); x++ {
			setPx(x, y, pinNeckCol)
		}
	}
	// 针尖（中线向下）
	midX := size / 2
	for y := s(0.61); y <= s(0.81); y++ {
		setPx(midX, y, pinTipCol)
		if size >= 24 && y < s(0.76) {
			setPx(midX-1, y, pinTipCol)
		}
	}

	hMask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	ii := ICONINFO{
		FIcon:    1,
		HbmMask:  hMask,
		HbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}
