//go:build !windows

package store

import (
	"fmt"
	"io"
	"os"
)

// readFileReadOnlyShared 以严格只读模式（O_RDONLY）读取配置文件内容。
func readFileReadOnlyShared(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("只读打开配置文件失败: %w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}
	return raw, nil
}
