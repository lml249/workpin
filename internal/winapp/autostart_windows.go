//go:build windows

package winapp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	autoStartRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValueName  = "WorkPin"

	hkeyCurrentUser = uintptr(0x80000001)
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002
	regSZ           = 1
)

// IsAutoStartEnabled 查询当前用户 HKCU Run 注册表中是否已启用 WorkPin 开机自启。
func IsAutoStartEnabled() (bool, error) {
	var hKey uintptr
	r1, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(utf16Ptr(autoStartRunKeyPath))),
		0,
		keyQueryValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r1 != 0 {
		if windows.Errno(r1) == windows.ERROR_FILE_NOT_FOUND {
			return false, nil
		}
		return false, fmt.Errorf("读取开机自启注册表失败: %w", windows.Errno(r1))
	}
	defer procRegCloseKey.Call(hKey)

	valName := utf16Ptr(autoStartValueName)
	var valType uint32
	var dataBytes uint32
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		0,
		uintptr(unsafe.Pointer(&dataBytes)),
	)
	if r1 != 0 {
		if windows.Errno(r1) == windows.ERROR_FILE_NOT_FOUND {
			return false, nil
		}
		return false, fmt.Errorf("查询开机自启项失败: %w", windows.Errno(r1))
	}
	if dataBytes < 2 {
		return false, nil
	}

	buf := make([]uint16, (dataBytes+1)/2)
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&dataBytes)),
	)
	if r1 != 0 {
		return false, fmt.Errorf("读取开机自启值内容失败: %w", windows.Errno(r1))
	}
	return strings.TrimSpace(windows.UTF16ToString(buf)) != "", nil
}

// SetAutoStart 仅操作当前用户 HKCU\...\Run 下的 WorkPin 键值，免管理员权限。
// 开启时写入 "<绝对路径>" --autostart；关闭时删除该值（不存在视为成功）。
// 若受企业域策略限制无权写入，返回真实错误供托盘/界面提示用户。
func SetAutoStart(enable bool, exePath string) error {
	if enable {
		if strings.TrimSpace(exePath) == "" {
			p, err := os.Executable()
			if err != nil {
				return fmt.Errorf("获取可执行文件路径失败: %w", err)
			}
			exePath = p
		}
		absPath, err := filepath.Abs(exePath)
		if err != nil {
			return fmt.Errorf("解析可执行文件绝对路径失败: %w", err)
		}

		var hKey uintptr
		r1, _, _ := procRegCreateKeyExW.Call(
			hkeyCurrentUser,
			uintptr(unsafe.Pointer(utf16Ptr(autoStartRunKeyPath))),
			0,
			0,
			0,
			keySetValue,
			0,
			uintptr(unsafe.Pointer(&hKey)),
			0,
		)
		if r1 != 0 {
			return fmt.Errorf("无法写入 HKCU 开机自启项（可能受系统或域策略限制）: %w", windows.Errno(r1))
		}
		defer procRegCloseKey.Call(hKey)

		cmd := fmt.Sprintf(`"%s" --autostart`, absPath)
		u16, err := windows.UTF16FromString(cmd)
		if err != nil {
			return fmt.Errorf("编码开机自启命令失败: %w", err)
		}
		r1, _, _ = procRegSetValueExW.Call(
			hKey,
			uintptr(unsafe.Pointer(utf16Ptr(autoStartValueName))),
			0,
			regSZ,
			uintptr(unsafe.Pointer(&u16[0])),
			uintptr(len(u16)*2),
		)
		if r1 != 0 {
			return fmt.Errorf("设置开机自启命令失败: %w", windows.Errno(r1))
		}
		return nil
	}

	var hKey uintptr
	r1, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(utf16Ptr(autoStartRunKeyPath))),
		0,
		keySetValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r1 != 0 {
		if windows.Errno(r1) == windows.ERROR_FILE_NOT_FOUND {
			return nil
		}
		return fmt.Errorf("打开 HKCU 启动项键失败: %w", windows.Errno(r1))
	}
	defer procRegCloseKey.Call(hKey)

	r1, _, _ = procRegDeleteValueW.Call(
		hKey,
		uintptr(unsafe.Pointer(utf16Ptr(autoStartValueName))),
	)
	if r1 != 0 && windows.Errno(r1) != windows.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("移除开机自启项失败: %w", windows.Errno(r1))
	}
	return nil
}

// SyncInitialAutoStart 在程序首次启动且用户未在托盘手动覆盖时，按 config.settings.auto_start 尽力同步自启。
func SyncInitialAutoStart(desired bool, userOverridden bool, exePath string) error {
	if userOverridden || !desired {
		return nil
	}
	enabled, err := IsAutoStartEnabled()
	if err != nil {
		return err
	}
	if enabled {
		return nil
	}
	return SetAutoStart(true, exePath)
}
