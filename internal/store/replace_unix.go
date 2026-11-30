//go:build !windows

package store

import (
	"fmt"
	"os"
	"path/filepath"
)

// atomicReplace 在 Unix/macOS 下通过同目录 os.Rename 实现原子替换，并尽力同步父目录。
func atomicReplace(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return fmt.Errorf("原子替换文件失败: %w", err)
	}
	if dirFile, err := os.Open(filepath.Dir(to)); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
