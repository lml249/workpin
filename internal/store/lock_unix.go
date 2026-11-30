//go:build !windows

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const lockFileName = ".workpin.lock"

// DirLock 表示对数据目录的跨进程非阻塞独占锁。
type DirLock struct {
	mu   sync.Mutex
	path string
	file *os.File
}

// AcquireDirLock 在 dir 下创建/打开 .workpin.lock 并通过非阻塞 flock 获取独占锁。
// 若已有其他持有者锁定该目录，立即返回 ErrDirLocked。
func AcquireDirLock(dir string) (*DirLock, error) {
	if dir == "" {
		return nil, errors.New("数据目录路径不能为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}

	lockPath := filepath.Join(dir, lockFileName)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开目录锁文件失败: %w", err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%w: %v", ErrDirLocked, err)
		}
		return nil, fmt.Errorf("获取目录锁失败: %w", err)
	}

	return &DirLock{
		path: lockPath,
		file: f,
	}, nil
}

// Release 释放目录独占锁，重复调用幂等安全。
func (l *DirLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil

	unlockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	closeErr := f.Close()
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}
