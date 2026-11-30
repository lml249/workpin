//go:build windows

package store

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// atomicReplace 在 Windows 下通过 MoveFileEx 实现同卷原子替换并刷盘。
func atomicReplace(from, to string) error {
	fromPtr, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return fmt.Errorf("转换源路径失败: %w", err)
	}
	toPtr, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return fmt.Errorf("转换目标路径失败: %w", err)
	}

	if err := windows.MoveFileEx(fromPtr, toPtr, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return fmt.Errorf("原子替换文件失败: %w", err)
	}
	return nil
}
