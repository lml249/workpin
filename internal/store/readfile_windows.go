//go:build windows

package store

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// readFileReadOnlyShared 在 Windows 下以只读且允许其他进程读写删共享的方式读取文件，
// 避免在用户使用外部编辑器保存或原子替换 config.json 时产生共享冲突。
func readFileReadOnlyShared(path string) ([]byte, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("转换配置文件路径失败: %w", err)
	}

	handle, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("只读打开配置文件失败: %w", err)
	}

	f := os.NewFile(uintptr(handle), path)
	defer f.Close()

	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}
	return raw, nil
}
