package store

import "errors"

var (
	// ErrDirLocked 表示数据目录已被同目录另一实例独占锁定。
	ErrDirLocked = errors.New("数据目录已被其他实例锁定")

	// ErrCorruptNoBackup 表示主数据文件已损坏且 backups 目录中无任何完整合法备份。
	ErrCorruptNoBackup = errors.New("主数据文件损坏且无可用备份")

	// ErrReadOnlyRepair 表示存储处于只读修复模式，拒绝覆盖写入以保护现场。
	ErrReadOnlyRepair = errors.New("当前处于只读修复模式，禁止写入数据")

	// ErrStoreClosed 表示存储实例已关闭，拒绝后续写入以防覆盖其他实例的新数据。
	ErrStoreClosed = errors.New("数据存储已关闭，禁止写入")
)
