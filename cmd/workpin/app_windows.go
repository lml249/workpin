//go:build windows

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"workpin/internal/store"
	"workpin/internal/winapp"
)

func run() int {
	dirFlag := flag.String("dir", "", "指定配置与数据目录（默认使用程序所在目录）")
	autoStartFlag := flag.Bool("autostart", false, "由开机自启静默拉起")
	flag.Parse()

	dataDir := strings.TrimSpace(*dirFlag)
	if dataDir == "" {
		exePath, err := os.Executable()
		if err != nil {
			winapp.ShowErrorMessageBox("WorkPin 启动失败", fmt.Sprintf("无法获取程序路径：%v", err))
			return 1
		}
		dataDir = filepath.Dir(exePath)
	}
	if absDir, err := filepath.Abs(dataDir); err == nil {
		dataDir = absDir
	}

	// 在打开 Controller / StateStore 之前先执行单实例互斥与跨实例唤醒仲裁，
	// 防止重复双击启动产生第二个进程或锁冲突报错。
	guard, alreadyRunning, err := winapp.AcquireSingleInstance(dataDir)
	if err != nil {
		winapp.ShowErrorMessageBox("WorkPin 启动失败", fmt.Sprintf("单实例互斥初始化失败：\n%v", err))
		return 1
	}
	if alreadyRunning {
		return 0
	}
	defer guard.Release()

	ctrl, err := winapp.OpenController(dataDir, nil)
	if err != nil {
		if errors.Is(err, store.ErrDirLocked) {
			winapp.ShowInfoMessageBox("WorkPin 已在运行", "检测到同一数据目录已有 WorkPin 实例正在运行，请勿重复启动。")
			return 0
		}
		winapp.ShowErrorMessageBox("WorkPin 启动失败", fmt.Sprintf("初始化数据目录失败：\n%v", err))
		return 1
	}
	defer func() {
		_ = ctrl.Close()
	}()

	win := winapp.NewStickyWindow()
	if err := win.RunWithOptions(ctrl, guard, *autoStartFlag); err != nil {
		winapp.ShowErrorMessageBox("WorkPin 运行异常", fmt.Sprintf("主窗口运行失败：\n%v", err))
		return 1
	}
	return 0
}
