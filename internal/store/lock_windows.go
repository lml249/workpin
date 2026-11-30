//go:build windows

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

const lockFileName = ".workpin.lock"

// DirLock 表示对数据目录的跨进程非阻塞独占锁。
type DirLock struct {
	mu     sync.Mutex
	path   string
	handle windows.Handle
}

// AcquireDirLock 在 dir 下创建/打开 .workpin.lock 并以完全独占方式锁定。
// 若已有其他进程持有该锁，立即返回 ErrDirLocked。
func AcquireDirLock(dir string) (*DirLock, error) {
	if dir == "" {
		return nil, errors.New("数据目录路径不能为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}

	lockPath := filepath.Join(dir, lockFileName)
	pathPtr, err := windows.UTF16PtrFromString(lockPath)
	if err != nil {
		return nil, fmt.Errorf("转换锁文件路径失败: %w", err)
	}

	// shareMode = 0：完全独占，禁止其他进程读、写或删除；进程退出或崩溃时内核自动释放句柄。
	handle, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, fmt.Errorf("%w: %v", ErrDirLocked, err)
		}
		return nil, fmt.Errorf("获取目录锁失败: %w", err)
	}

	return &DirLock{
		path:   lockPath,
		handle: handle,
	}, nil
}

// Release 释放目录独占锁，重复调用幂等安全。
func (l *DirLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.handle == 0 || l.handle == windows.InvalidHandle {
		return nil
	}
	err := windows.CloseHandle(l.handle)
	l.handle = windows.InvalidHandle
	return err
}
