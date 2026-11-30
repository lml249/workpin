//go:build windows

package winapp

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wakeRetryCount    = 10
	wakeRetryInterval = 100 * time.Millisecond
)

// SingleInstanceGuard 持有当前数据目录的会话级单实例互斥锁与跨实例唤醒元数据。
type SingleInstanceGuard struct {
	handle      windows.Handle
	mutexName   string
	windowClass string
	wakeMsg     uint32
}

// AcquireSingleInstance 在打开数据目录前执行单实例仲裁：
//   - 若为首实例：返回持有句柄的 *SingleInstanceGuard，alreadyRunning=false；
//   - 若同目录已有实例运行：关闭重复句柄，短时重试 FindWindowW 并发送 PostMessageW 唤醒首实例，返回 (nil, true, nil)。
func AcquireSingleInstance(dataDir string) (*SingleInstanceGuard, bool, error) {
	mutexName := SingleInstanceMutexName(dataDir)
	winClass := WakeWindowClassName(dataDir)
	wakeMsg := registerWindowMessage(WakeMessageName(dataDir))

	handle, err := windows.CreateMutex(nil, false, utf16Ptr(mutexName))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		// 短时重试以覆盖首实例尚在建窗阶段的短暂竞态窗口
		if wakeMsg != 0 {
			classPtr := utf16Ptr(winClass)
			for i := 0; i < wakeRetryCount; i++ {
				hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classPtr)), 0)
				if hwnd != 0 {
					_, _, _ = procAllowSetForegroundWindow.Call(ASFW_ANY)
					_, _, _ = procPostMessageW.Call(hwnd, uintptr(wakeMsg), 0, 0)
					break
				}
				time.Sleep(wakeRetryInterval)
			}
		}
		return nil, true, nil
	}
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return nil, false, fmt.Errorf("创建单实例互斥锁失败: %w", err)
	}

	return &SingleInstanceGuard{
		handle:      handle,
		mutexName:   mutexName,
		windowClass: winClass,
		wakeMsg:     wakeMsg,
	}, false, nil
}

// WindowClass 返回与当前数据目录绑定的稳定窗口类名。
func (g *SingleInstanceGuard) WindowClass() string {
	if g == nil || g.windowClass == "" {
		return stickyWindowClassName
	}
	return g.windowClass
}

// WakeMsg 返回 RegisterWindowMessageW 注册的跨实例唤醒消息号。
func (g *SingleInstanceGuard) WakeMsg() uint32 {
	if g == nil {
		return 0
	}
	return g.wakeMsg
}

// Release 释放单实例互斥锁句柄。
func (g *SingleInstanceGuard) Release() {
	if g == nil || g.handle == 0 {
		return
	}
	_ = windows.CloseHandle(g.handle)
	g.handle = 0
}
