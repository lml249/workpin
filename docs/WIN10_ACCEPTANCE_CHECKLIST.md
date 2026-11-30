# WorkPin Win10 实机验收与 72h 长稳压测签收单

> **目标验收环境**：中低端 Windows 电脑（Windows 10 64-bit）/ 纯内网离线 / 标准受限用户账号（无管理员权限）
> **候选交付包**：`dist/workpin-win64.zip`（校验和见 `dist/workpin-win64.zip.sha256`）

| 验收元数据 | 填写栏 |
| :--- | :--- |
| 实机系统版本（`winver`） | |
| CPU / 内存规格 | |
| 显示器分辨率与 DPI 缩放 | |
| 交付包 SHA-256 核对 | |
| 测试日期 / 验收人 | |

---

## 1. 启动与交互检查项

- [ ] **绿色解压即用（含中文与空格路径）**：将 `workpin-win64.zip` 解压至包含中文与空格的本地可写目录（如 `D:\办公工具\Work Pin\`），以受限账号直接双击 `workpin.exe`，无需管理员权限、无需安装运行库即可正常启动，且不弹出控制台黑框。
- [ ] **单实例防双开与重复双击唤醒**：程序运行时（无论贴纸处于收起、隐藏或被其他窗口遮挡状态），再次双击 `workpin.exe`，任务管理器中仅存在 1 个 `workpin.exe` 进程，且既有贴纸窗口立即唤醒前置显示。
- [ ] **中文输入法（IME）候选回车不误提交**：在底部临时待办输入框及自定义备注输入框中，分别使用 **微软拼音** 与 **搜狗拼音** 输入中文，在候选词上屏阶段按 `Enter` 键仅确认中文上屏、不误触发提交；再次按 `Enter` 方才正式提交新待办。
- [ ] **多档 DPI 清晰度与布局**：在 `100%`、`125%`、`150%`、`200%` 缩放比例下分别启动及动态切换 DPI，文字无模糊截断、按钮命中区与视觉对齐、滚动列表无残影。
- [ ] **左右贴边与多屏拔插自愈**：在 `edge_hide` 模式下切换左/右侧贴边，空闲自动收起为边缘细条、鼠标移入展开、移出延迟收起；在副屏运行或拔掉副屏、变更分辨率后，贴纸自动回落至主屏可见工作区，不出现窗口飞出屏幕外无法找回的情况。
- [ ] **三态切换与 `Win+D` 桌面降级**：依次在 **贴边自动隐藏（`edge_hide`）**、**悬浮置顶（`pin_top`，含不透明度调节与位置锁定防误拖）**、**贴桌面背景（`desktop_pin`）** 之间反复切换无闪烁或窗口丢失；在 `desktop_pin` 模式下按 `Win+D` 显示桌面时贴纸保持可见（或按预期安全降级不卡死、不丢失）。
- [ ] **资源管理器重启与托盘图标重建**：通过任务管理器重启 `explorer.exe` 后，WorkPin 系统托盘图标自动重建，右键菜单（显示/隐藏、模式切换、重载配置、打开数据目录、开机自启、退出）全部可用。
- [ ] **快捷路径占位符与动作**：点击含 `{YYYY}`、`{MM}`、`{YYYYMM}` 占位符的快捷路径，确认复制路径到剪贴板及拉起资源管理器打开目标目录均按当前月份正确展开。
- [ ] **`HKCU` 免管理员开机自启**：在受限用户下开启托盘「开机自动启动」，注销后重新登录 Windows，确认 WorkPin 自动启动且注册表仅写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`；关闭开关后对应键值清理干净。

---

## 2. 数据与调度检查项

- [ ] **只读 `config.json` 属性保护**：将 `config.json` 文件属性设为「只读」（`attrib +R config.json`），重启及执行打卡、新增待办、热重载等全部操作均正常，程序绝不尝试改写 `config.json`。
- [ ] **编辑器慢写与原子替换保存**：在程序运行时，使用记事本、VS Code 等编辑器分别以「直接覆写」和「临时文件替换保存」方式修改 `config.json`，触发热重载后新规则正常生效，不出现文件锁冲突或读到半截内容导致崩溃。
- [ ] **非法配置行号报错与保旧容错**：人为在 `config.json` 中制造 JSON 语法错误（如漏逗号、单反斜杠）及逻辑错误（如重复任务 `id`、`after_task` 依赖成环），点击「重载配置」后弹出含精准行号或错误原因的提示，且内存中原有任务列表与已勾选进度完整保留、程序不闪退；修正后再次重载平滑恢复。
- [ ] **热重载切换窗口模式不卡死**：编辑 `config.json` 修改 `settings.window_mode`（如 `edge_hide` ↔ `pin_top` ↔ `desktop_pin`）或 `edge_side` 后触发热重载，窗口平滑切换且无消息队列死锁、无界面假死。
- [ ] **双漏提醒单次汇总**：关闭程序（或系统休眠）使其错过至少 2 个不同任务的提醒时刻，随后重新启动或唤醒系统，确认仅弹出 **1 次** 汇总补提醒（列出全部已触发未闭环项），不发生多弹窗轰炸。
- [ ] **休眠唤醒与跨零点刷新**：模拟系统睡眠/休眠（`WM_POWERBROADCAST`）后唤醒，以及跨自然日零点（`23:59 -> 00:01`）与跨月（月末 -> 次月 1 日）场景，确认顶部日期/工作日计数自动刷新、昨日「今日不再提示」自动解除、跨月自动生成新月份空白周期状态且历史月份完整保留。
- [ ] **强退/截断主文件自愈与 5 份备份上限**：
  - 连续执行多次进度变更（或按备份节流周期触发写入），核查 `backups\` 目录下备份文件数量始终 **≤ 5 份**。
  - 使用任务管理器强制结束 `workpin.exe` 并人为将 `data.json` 截断为非法 JSON 后重新启动，确认程序自动从 `backups\` 恢复最近一份合法备份并弹出明确恢复提示，无静默丢数据。

---

## 3. 离线合规与 72h 长稳压测项

### 3.1 零联网与离线合规核查

- [ ] **静态与运行时零网络连接**：在实机运行期间，使用管理员/审计终端执行 `netstat -ano` 或系统资源监视器（`resmon.exe` -> 网络）及抓包工具核查 `workpin.exe` 对应 PID：
  - 对外 TCP/UDP 连接数为 **0**；
  - 本地监听端口数为 **0**；
  - 断网/纯内网环境下启动、重载、弹窗、自启全流程无超时卡顿与弹窗报错。

### 3.2 72 小时中低端机型长稳压测指标

在中低端 Windows 10 64-bit 电脑（并行开启常用办公表格与浏览器）环境下连续常驻运行 **≥ 72 小时**，期间穿插日常打卡、配置重载与至少 2 次系统休眠唤醒：

- [ ] **常驻工作集内存（`WorkingSet64`）**：稳定期 **≤ 25 MiB**
- [ ] **峰值内存（弹窗 / 热重载 / 展开全部任务）**：峰值 **≤ 40 MiB**
- [ ] **空闲 CPU 占用**：持续 **< 0.5%**
- [ ] **句柄与图形资源趋势**：`HandleCount`、`GDI` 对象数、`USER` 对象数 72 小时内保持平稳，无持续单调上升泄漏趋势

### 3.3 PowerShell 72h 定时采样脚本（直接复制运行）

以下脚本无需管理员权限、不依赖任何外部模块，每 60 秒采样一次 `workpin.exe` 的内存（MiB）、CPU 占用率（%）、总句柄数、GDI 对象数与 USER 对象数，并追加写入 `workpin_72h_metrics.csv`：

```powershell
# WorkPin 72 小时资源与句柄采样脚本（纯离线，无需管理员权限）
# 用法：先启动 workpin.exe，然后在 PowerShell 中运行本脚本；按 Ctrl+C 可随时停止。

$ProcessName = "workpin"
$IntervalSec = 60
$DurationHours = 72
$OutCsv = Join-Path $PWD "workpin_72h_metrics.csv"

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class GuiCounter {
    [DllImport("user32.dll")]
    public static extern uint GetGuiResources(IntPtr hProcess, uint uiFlags);
}
"@

$cpuCores = [Environment]::ProcessorCount
$deadline = (Get-Date).AddHours($DurationHours)

if (-not (Test-Path $OutCsv)) {
    "Timestamp,PID,WorkingSet_MiB,Private_MiB,CPU_Percent,Handles,GDI_Objects,USER_Objects" |
        Out-File -FilePath $OutCsv -Encoding UTF8
}

$prevCpu = $null
$prevTime = $null
Write-Host "开始采样 $ProcessName -> $OutCsv (间隔 ${IntervalSec}s，目标 ${DurationHours}h)..."

while ((Get-Date) -lt $deadline) {
    $now = Get-Date
    $proc = Get-Process -Name $ProcessName -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $proc) {
        Write-Warning "$($now.ToString('s')) 未检测到 $ProcessName 进程"
        $prevCpu = $null
        $prevTime = $null
        Start-Sleep -Seconds $IntervalSec
        continue
    }

    $wsMiB = [Math]::Round($proc.WorkingSet64 / 1MB, 2)
    $privMiB = [Math]::Round($proc.PrivateMemorySize64 / 1MB, 2)
    $handles = $proc.HandleCount
    $gdi = [GuiCounter]::GetGuiResources($proc.Handle, 0)
    $user = [GuiCounter]::GetGuiResources($proc.Handle, 1)

    $cpuPct = 0.0
    if ($null -ne $prevCpu -and $null -ne $prevTime) {
        $elapsed = ($now - $prevTime).TotalSeconds
        if ($elapsed -gt 0) {
            $cpuDelta = $proc.TotalProcessorTime.TotalSeconds - $prevCpu
            $cpuPct = [Math]::Round(($cpuDelta / ($elapsed * $cpuCores)) * 100.0, 3)
        }
    }
    $prevCpu = $proc.TotalProcessorTime.TotalSeconds
    $prevTime = $now

    $line = "{0},{1},{2},{3},{4},{5},{6},{7}" -f $now.ToString("yyyy-MM-dd HH:mm:ss"), $proc.Id, $wsMiB, $privMiB, $cpuPct, $handles, $gdi, $user
    Add-Content -Path $OutCsv -Value $line -Encoding UTF8
    Write-Host $line

    Start-Sleep -Seconds $IntervalSec
}

Write-Host "72h 采样完成，结果已保存至 $OutCsv"
```

#### 压测结果汇总表

| 观测指标 | 验收阈值 | 实测起始值 | 实测峰值 | 72h 结束值 | 是否达标 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| `WorkingSet_MiB`（常驻） | ≤ 25 MiB | | | | [ ] |
| `WorkingSet_MiB`（操作峰值） | ≤ 40 MiB | | | | [ ] |
| `CPU_Percent`（空闲均值） | < 0.5% | | | | [ ] |
| `Handles`（句柄数） | 无泄漏 | | | | [ ] |
| `GDI_Objects`（GDI 对象） | 无泄漏 | | | | [ ] |
| `USER_Objects`（USER 对象） | 无泄漏 | | | | [ ] |
| 对外网络连接 / 监听端口 | 0 / 0 | | | | [ ] |

---

## 4. 验收结论与签收

- [ ] 全部必检项通过，同意放行进入纯内网日常办公使用。
- [ ] 存在待整改项（详见下方备注）。

**备注与问题记录**：

> 

**签收人**：____________________　　**日期**：____________________
