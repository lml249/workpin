//go:build !windows

package main

import "fmt"

func run() int {
	fmt.Println("WorkPin 原生桌面界面仅支持 Windows 平台（请使用 GOOS=windows GOARCH=amd64 交叉编译并在 Windows 上运行）。")
	return 0
}
