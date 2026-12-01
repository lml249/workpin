# WorkPin 配置文件与数据格式规范 (CONFIG_SCHEMA)

WorkPin 严格执行**配置与运行数据分离**：
- `config.json`：定义应用偏好、节假日/调休表与周期任务规则。**程序仅以只读方式加载，绝不回写修改**，便于在外网编辑后直接覆盖更新。
- `data.json`：记录按月归档的任务完成状态、子步骤勾选进度、推迟/静默状态、手动临时待办与窗口位置。**程序独占读写**，采用原子写入与滚动备份机制。

---

## 1. `config.json` 规范

### 1.1 顶层结构

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :---: | :--- |
| `schema_version` | integer | 是 | 固定为 `1`，用于后续版本兼容性检测与迁移提示 |
| `settings` | object | 是 | 贴纸显示模式、提醒方式、开机行为等全局设置 |
| `holidays` | object | 是 | 按四位年份字符串（如 `"2026"`）索引的法定节假日与调休补班表 |
| `tasks` | array | 是 | 周期性任务定义列表 |

### 1.2 `settings` 字段说明

| 字段 | 类型 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `window_mode` | string | `"edge_hide"` | 默认贴纸形态：`"edge_hide"`（贴边自动隐藏）、`"pin_top"`（悬浮置顶）、`"desktop_pin"`（贴桌面背景） |
| `edge_side` | string | `"right"` | 贴边吸附方向：`"right"` 或 `"left"` |
| `auto_hide_delay_ms` | integer | `400` | 贴边模式下鼠标移出后的自动收起延迟（毫秒） |
| `opacity` | number | `0.95` | 悬浮置顶模式窗口不透明度，范围 `0.75` ~ `1.0` |
| `sound_enabled` | boolean | `false` | 是否启用提醒提示音，默认静音 |
| `sound_file` | string | `""` | 可选本地 `.wav` 音频路径（仅 `sound_enabled: true` 时生效，留空使用系统轻提示音） |
| `default_remind_time` | string | `"09:30"` | 任务未单独指定 `remind_time` 时的默认提醒时刻（24 小时制 `HH:MM`） |
| `startup_missed_reminder` | boolean | `true` | 启动或系统从休眠唤醒时，是否汇总补提醒本月已触发未完成任务 |
| `auto_start` | boolean | `false` | 是否写入当前用户 `HKCU` 注册表实现免管理员开机自启 |

### 1.3 `holidays` 节假日表与工作日判定算法

`holidays` 按年份组织，每年包含两个 `YYYY-MM-DD` 日期数组：
- `off`：法定节假日放假日期（含原本是周一至周五但放假的调休日）。
- `work`：因节假日调休需要补班的周六、周日日期。

**工作日判定算法（严格按以下优先级逐级判断，命中即返回）：**
1. **调休补班优先**：若日期 `D` 存在于 `holidays[year].work` 中 $\rightarrow$ **判定为工作日**。
2. **法定放假次之**：若日期 `D` 存在于 `holidays[year].off` 中 $\rightarrow$ **判定为休息日**。
3. **常规周末判定**：若日期 `D` 为周六或周日 $\rightarrow$ **判定为休息日**。
4. **常规工作日兜底**：若日期 `D` 为周一至周五 $\rightarrow$ **判定为工作日**。

**缺失年份兜底策略：**
- 若当前日期所属年份不在 `holidays` 中（例如跨入新一年尚未更新节假日表），引擎不会报错或崩溃，而是自动将 `off` 与 `work` 视为空数组，按**标准周一至周五为工作日、周六日为休息日**计算，同时在贴纸顶部状态区显示温和提示（如 `未配置 2028 节假日表`），提醒用户及时更新。

### 1.4 `tasks[]` 任务对象字段

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :---: | :--- |
| `id` | string | 是 | 全局唯一稳定标识符（仅建议字母、数字、下划线与连字符，如 `monthly_archive`）。**修改任务文案或规则时请保持 `id` 不变，以免断开与 `data.json` 的进度关联** |
| `title` | string | 是 | 任务标题，简洁明了 |
| `category` | string | 否 | 分组标签（如 `"月度例行"`、`"数据核对"`、`"专项模板"`） |
| `enabled` | boolean | 否 | 是否启用，默认 `true`；设为 `false` 可停用任务而不删除历史记录 |
| `priority` | string | 否 | 优先级：`"high"` / `"normal"` / `"low"`，默认 `"normal"` |
| `schedule` | object | 是 | 周期调度规则对象（见 1.5 节五类模型） |
| `remind_time` | string | 否 | 提醒时间 `HH:MM`，省略时继承 `settings.default_remind_time` |
| `strong_remind` | boolean | 否 | 是否启用强提醒（贴纸滑出脉冲 + 轻量提醒弹窗），默认 `false` |
| `hint` | string | 否 | 系统菜单路径或操作注意事项备忘，展开任务时可见 |
| `paths` | array | 否 | 关联本地或局域网共享路径快捷项，每项含 `label` 与 `path`；`path` 支持 `{YYYY}`（四位年）、`{MM}`（两位月）、`{YYYYMM}`（六位年月）占位符自动替换 |
| `steps` | array | 否 | SOP 子步骤列表，每项含 `id`（任务内唯一）、`text`（步骤描述）与可选 `required`（默认 `true`） |
| `auto_complete_on_steps` | boolean | 否 | 当所有 `required: true` 的子步骤全部勾选后是否自动完成主任务，默认 `false`（提示确认） |

### 1.5 五类 `schedule.type` 调度规则详解

1. **`fixed_days`（固定日期 / 多日触发）**
   - `days` (integer[]): 每月触发日列表（1~31），如 `[10, 15, 20]`。`days` 不能为空，且不允许重复配置同一日号（重复配置视为配置错误并报错）。
   - `overflow_strategy` (string): 小月不存在该日（如 2 月无 30/31 日）的处理方式，默认 `"last_day_of_month"`（先夹取至当月最后一天）。
   - `holiday_adjust` (string): 触发日遇休息日时的调整策略（**严格夹在当月内计算**）。每个配置日独立求值：先按小月溢出规则夹取至当月最后一天，再判断是否为工作日：
     - `"keep"`：保留夹取后的日期不变；
     - `"next_workday"`：若夹取日为休息日，优先在本月内寻找最近的更晚工作日；若本月后续已无工作日，则回退寻找本月内最近的更早工作日；
     - `"prev_workday"`：与 `next_workday` 镜像处理——若夹取日为休息日，优先在本月内寻找最近的更早工作日；若本月此前已无工作日，则回退寻找本月内最近的更晚工作日；
     - **整月无工作日兜底**：若因极端节假日配置导致整月无任何工作日，保留夹取日并在状态区给出温和提示。
   - 状态键约定：所有 `fixed_days` 实例（无论配置单日还是多日）在 `data.json` 的 `months["YYYY-MM"]` 下统一使用 `<task_id>#dNN`（`NN` 为两位补零的原始配置日号，如 `periodic_notice_dispatch#d10`、`periodic_notice_dispatch#d15`），避免多日经节假日顺延撞到同一天时发生 key 碰撞，同时保证更新节假日表或调整 `days` 顺序时不丢失已完成进度。

2. **`nth_workday`（第 N 个 / 倒数第 N 个工作日）**
   - `nth` (integer): 非零整数。正数 `1` 表示当月第 1 个工作日，`3` 表示第 3 个工作日；负数 `-1` 表示当月倒数第 1 个工作日，`-2` 表示倒数第 2 个工作日。
   - 严格基于 `holidays` 工作日判定算法计算当月工作日序列后定位。

3. **`window`（窗口期持续任务）**
   - `start_day` (integer): 窗口开始日（1~31），包含当日。
   - `end_day` (integer | `"month_end"`): 窗口结束日，可填整数（1~31）或 `"month_end"`（当月最后一天），包含当日。
   - 边界与校验规则：起止日均包含（闭区间）；小月不存在该日时分别先夹取至当月最后一天；若结束日早于开始日（`end_day < start_day`）视为配置错误并报错。
   - 执行与逾期规则：窗口开始日前允许用户提前勾选子步骤或直接标记完成；结束日全天均可正常办理，自结束日次日零点（`00:00`）起标记为逾期。
   - `daily_remind` (boolean): 窗口期内若尚未标记完成，是否每天在 `remind_time` 温和提醒一次，默认 `true`。

4. **`after_task`（前置依赖触发）**
   - `depends_on` (string): 前置任务的 `id`。以下情况均为配置错误（校验阶段报错）：目标 `id` 不存在、自依赖、构成循环依赖（成环）、或依赖类型为 `manual_recurring` 的任务。
   - 前置停用处理：若前置任务配置为 `enabled: false`，允许配置正常加载，后继任务保持等待并在界面清晰显示等待原因（前置任务已停用）。
   - 多日任务依赖：当 `depends_on` 指向 `fixed_days`（含多个触发日）任务时，须当月全部实例均完成后，以最后一个实例的完成时刻激活后继任务。
   - `offset_workdays` (integer, 可选): 前置任务完成后延迟多少个工作日提醒，默认 `0`（前置勾选完成瞬间立即激活）。当 `offset_workdays > 0` 时，从前置完成日的次日起按工作日表计数（允许跨自然月，但该后继实例仍归属原月份 `months["YYYY-MM"]` 归档）。
   - `end_day` (integer | `"month_end"`, 可选): 窗口结束日，可填整数（1~31）或 `"month_end"`（实例所属月份的最后一天）。省略时保持传统单日截止语义（100% 向后兼容 `schema_version: 1` 既有配置）；配置后，后继任务激活起进入闭区间窗口 `[激活起始日, 结束日]`：
     - 小月不存在该日时先夹取至当月最后一天；若结束日早于激活起始日（例如前置完成较晚或 `offset_workdays > 0` 导致起始日晚于结束日），自动夹取为单日窗口（`end_date = start_date`）。
     - 窗口闭区间内（含结束日全天）归入进行中且不标逾期；自结束日次日零点（`00:00`）起标记为逾期。
   - `daily_remind` (boolean, 可选): 仅在 `after_task` 配置了 `end_day` 时生效，表示窗口期内未完成时是否每天在 `remind_time` 温和提醒一次，默认 `true`。设为 `false` 时仅在窗口首日提醒一次（若首日错过则在后续唤醒补提醒一次）。

5. **`manual_recurring`（随来随办 / 常规模板任务）**
   - 无需额外必填参数。平时收起在「随来随办模板」抽屉中，用户可在贴纸内选择模板并填写可选备注/批次号（回车或点击新建）生成独立执行实例，自动带出并固化当时的 `title_snapshot` 与 `steps_snapshot` 进行独立跟踪。
   - **跨月自动延续**：未完成的 `manual_recurring` 实例跨月（含跨多月）不会退化到「上月未清零」，而是自动延续展示在当前月份视图并完整保留原步骤清单、备注与来源月份键；携带标题或步骤快照的历史实例（应用新建时均自动固化快照）在模板移除或停用后仍保留展示与操作。
   - **可选预约提醒日（`due_date`）与删除**：实例支持按需设置或清除预约提醒日（例如快捷预约本月/次月 20 日提醒）；未到日归入进行中静默等待，当日到达 `remind_time`（默认 `default_remind_time`）或逾期时自动升入「今日重点 / 逾期提醒」并触发定时/补提醒，同时支持推迟、今日静默与手动删除实例。

---

## 2. 完整 `config.example.json` 示例（100% 脱敏）

以下示例覆盖全部 5 种 `schedule.type`、默认静音配置、贴边隐藏模式、2026 与 2027 年完整官方节假日与调休表、年月占位符路径及 SOP 子步骤，且为严格合法 JSON：

```json
{
  "schema_version": 1,
  "settings": {
    "window_mode": "edge_hide",
    "edge_side": "right",
    "auto_hide_delay_ms": 400,
    "opacity": 0.95,
    "sound_enabled": false,
    "sound_file": "",
    "default_remind_time": "09:30",
    "startup_missed_reminder": true,
    "auto_start": false
  },
  "holidays": {
    "2026": {
      "off": [
        "2026-01-01",
        "2026-01-02",
        "2026-01-03",
        "2026-02-15",
        "2026-02-16",
        "2026-02-17",
        "2026-02-18",
        "2026-02-19",
        "2026-02-20",
        "2026-02-21",
        "2026-02-22",
        "2026-02-23",
        "2026-04-04",
        "2026-04-05",
        "2026-04-06",
        "2026-05-01",
        "2026-05-02",
        "2026-05-03",
        "2026-05-04",
        "2026-05-05",
        "2026-06-19",
        "2026-06-20",
        "2026-06-21",
        "2026-09-25",
        "2026-09-26",
        "2026-09-27",
        "2026-10-01",
        "2026-10-02",
        "2026-10-03",
        "2026-10-04",
        "2026-10-05",
        "2026-10-06",
        "2026-10-07"
      ],
      "work": [
        "2026-01-04",
        "2026-02-14",
        "2026-02-28",
        "2026-05-09",
        "2026-09-20",
        "2026-10-10"
      ]
    },
    "2027": {
      "off": [
        "2027-01-01",
        "2027-01-02",
        "2027-01-03",
        "2027-02-05",
        "2027-02-06",
        "2027-02-07",
        "2027-02-08",
        "2027-02-09",
        "2027-02-10",
        "2027-02-11",
        "2027-02-12",
        "2027-02-13",
        "2027-04-03",
        "2027-04-04",
        "2027-04-05",
        "2027-05-01",
        "2027-05-02",
        "2027-05-03",
        "2027-05-04",
        "2027-05-05",
        "2027-06-09",
        "2027-09-15",
        "2027-10-01",
        "2027-10-02",
        "2027-10-03",
        "2027-10-04",
        "2027-10-05",
        "2027-10-06",
        "2027-10-07"
      ],
      "work": [
        "2027-01-31",
        "2027-02-14",
        "2027-05-08",
        "2027-09-26",
        "2027-10-09"
      ]
    }
  },
  "tasks": [
    {
      "id": "monthly_base_archive",
      "title": "月初基础数据归档",
      "category": "月度例行",
      "enabled": true,
      "priority": "high",
      "schedule": {
        "type": "nth_workday",
        "nth": 2
      },
      "remind_time": "09:15",
      "strong_remind": true,
      "hint": "先校验上月原始导出文件编码与行数，再按年月目录归档并生成备份校验清单。",
      "paths": [
        {
          "label": "当月归档目录",
          "path": "D:\\WorkData\\Archive\\{YYYY}\\{MM}"
        },
        {
          "label": "共享模板库",
          "path": "\\\\fileserver\\shared\\templates\\{YYYYMM}"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "导出并核对上月基础明细表行数与汇总值",
          "required": true
        },
        {
          "id": "s2",
          "text": "按统一命名规范归档至年月目录",
          "required": true
        },
        {
          "id": "s3",
          "text": "在归档台账中登记完成时间",
          "required": true
        }
      ],
      "auto_complete_on_steps": false
    },
    {
      "id": "periodic_notice_dispatch",
      "title": "周期性通知发送",
      "category": "例行协同",
      "enabled": true,
      "priority": "normal",
      "schedule": {
        "type": "fixed_days",
        "days": [10, 15, 20],
        "overflow_strategy": "last_day_of_month",
        "holiday_adjust": "next_workday"
      },
      "remind_time": "10:00",
      "strong_remind": true,
      "hint": "发送前核对收件名单与当期截止日期，避免沿用上期模板文字。",
      "paths": [
        {
          "label": "通知模板目录",
          "path": "D:\\WorkData\\Templates\\Notices"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "更新当期通知正文与附件数据口径",
          "required": true
        },
        {
          "id": "s2",
          "text": "发送通知并保存回执截图",
          "required": true
        }
      ],
      "auto_complete_on_steps": true
    },
    {
      "id": "late_month_doc_reconcile",
      "title": "下旬单据核对与汇总",
      "category": "数据核对",
      "enabled": true,
      "priority": "high",
      "schedule": {
        "type": "window",
        "start_day": 21,
        "end_day": 26,
        "daily_remind": true
      },
      "remind_time": "14:00",
      "strong_remind": false,
      "hint": "重点比对跨部门汇总口径差异，异常条目先标黄登记后再复核。",
      "paths": [
        {
          "label": "单据核对工作簿",
          "path": "D:\\WorkData\\Reconcile\\{YYYY}\\{YYYYMM}"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "收集各来源当月待核对单据清单",
          "required": true
        },
        {
          "id": "s2",
          "text": "执行交叉比对并清理差异项",
          "required": true
        },
        {
          "id": "s3",
          "text": "输出汇总校验表并归档",
          "required": true
        }
      ],
      "auto_complete_on_steps": false
    },
    {
      "id": "monthly_yoy_mom_report",
      "title": "月度同比环比分析表",
      "category": "数据分析",
      "enabled": true,
      "priority": "high",
      "schedule": {
        "type": "after_task",
        "depends_on": "late_month_doc_reconcile",
        "offset_workdays": 0
      },
      "remind_time": "15:00",
      "strong_remind": true,
      "hint": "依赖下旬单据核对完成后的定稿数据；刷新透视表后检查同比、环比公式无除零错误。",
      "paths": [
        {
          "label": "月度分析报表目录",
          "path": "D:\\WorkData\\Reports\\{YYYY}\\{MM}"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "导入定稿汇总数据并刷新计算表",
          "required": true
        },
        {
          "id": "s2",
          "text": "核对关键指标同比与环比波动说明",
          "required": true
        },
        {
          "id": "s3",
          "text": "导出终版表格与摘要说明",
          "required": true
        }
      ],
      "auto_complete_on_steps": false
    },
    {
      "id": "month_end_closing_check",
      "title": "月末数据收口核查",
      "category": "月度例行",
      "enabled": true,
      "priority": "high",
      "schedule": {
        "type": "nth_workday",
        "nth": -1
      },
      "remind_time": "15:30",
      "strong_remind": true,
      "hint": "确认本月所有待办与归档文件无遗漏，完成本地目录只读封存。",
      "paths": [
        {
          "label": "月末封存目录",
          "path": "D:\\WorkData\\Closing\\{YYYY}\\{YYYYMM}"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "核查本月全部周期任务是否闭环",
          "required": true
        },
        {
          "id": "s2",
          "text": "打包归档本月核心台账与分析文档",
          "required": true
        }
      ],
      "auto_complete_on_steps": false
    },
    {
      "id": "adhoc_record_creation",
      "title": "常规专项建档流程",
      "category": "专项模板",
      "enabled": true,
      "priority": "normal",
      "schedule": {
        "type": "manual_recurring"
      },
      "remind_time": "09:30",
      "strong_remind": false,
      "hint": "收到临时专项建档需求时，在贴纸中点击「新建执行实例」按步骤跟踪。",
      "paths": [
        {
          "label": "专项建档模板",
          "path": "D:\\WorkData\\Templates\\SpecialRecord"
        }
      ],
      "steps": [
        {
          "id": "s1",
          "text": "核对申请要素与附件齐全性",
          "required": true
        },
        {
          "id": "s2",
          "text": "按编码规则建立记录并复核关键字段",
          "required": true
        },
        {
          "id": "s3",
          "text": "反馈建档结果并留存记录",
          "required": true
        }
      ],
      "auto_complete_on_steps": true
    }
  ]
}
```

---

## 3. `data.json` 运行状态规范

### 3.1 结构设计与状态键约定

- **`months`（按 `YYYY-MM` 归档）**：每月独立子树，跨月自动新建当月节点并完整保留历史月份记录。
  - 单次月度任务（`nth_workday`、`window`、`after_task`）：状态键直接为 `<task_id>`（例如 `"monthly_base_archive"`）。
  - 固定日期任务（`fixed_days`，无论单日还是多日）：状态键统一为 `<task_id>#dNN`（`NN` 为两位补零的原始配置日号，例如 `"periodic_notice_dispatch#d10"`、`"periodic_notice_dispatch#d15"`），避免多日经节假日调整撞到同一天时 key 碰撞，同时保证更新节假日表或调整 `days` 顺序时不丢失进度。
  - 随来随办模板任务（`manual_recurring`）：用户每次新建实例生成 `<task_id>@<序号>`（例如 `"adhoc_record_creation@1"`），可附带自定义实例备注 `note`（界面展示为 `<模板名> · <备注>`），并可按需写入 `due_date`（`YYYY-MM-DD`）开启预约提醒。
- **单条任务状态字段**：
  - `status`: `"pending"` | `"in_progress"` | `"done"`
  - `waiting`: 可选布尔值（缺省 `false`），仅用于 `manual_recurring` 随来随办实例标记「等待中」（等待外部反馈）；处于等待中时不进今日重点、不触发提醒、不占贴边胶囊黄格，完成或重新设置预约提醒日时自动清空
  - `due_date`: 可选 `YYYY-MM-DD`，用于 `after_task` 后继截止日或 `manual_recurring` 实例的预约提醒日（为空表示无预约提醒）
  - `completed_at`: ISO-8601 本地时间戳（未完成时为 `null`）
  - `steps_done`: 已勾选的子步骤 `id` 列表
  - `snoozed_until`: 推迟提醒截止时间戳（无推迟时为 `null`）
  - `muted_date`: 若用户点击「今日不再提示」，记录当天 `YYYY-MM-DD`，次日自动恢复提醒
- **`manual_todos`（手动临时待办）**：存储日常快速录入的临时事项，支持 `order` 排序、`waiting` 可选布尔值（缺省 `false`，标为「等待中」时归入主贴纸「等待中」分区、不进今日重点、不触发提醒且不占贴边胶囊红/黄格，勾选完成时自动清空）、`due_date` 可选截止日、`from_month`（若从上月未清零项转入则记录来源月份）与 `from_key`（与 `from_month` 组合记录上月来源项的唯一键，用于跨月转入防重；普通新建待办为 `null`）。

### 3.2 `data.json` 结构示例

```json
{
  "schema_version": 1,
  "updated_at": "2026-11-25T10:20:00+08:00",
  "ui_state": {
    "window_mode": "edge_hide",
    "edge_side": "right",
    "x": 1560,
    "y": 120,
    "height": 680
  },
  "months": {
    "2026-11": {
      "monthly_base_archive": {
        "status": "done",
        "completed_at": "2026-11-03T11:05:00+08:00",
        "steps_done": ["s1", "s2", "s3"],
        "snoozed_until": null,
        "muted_date": null
      },
      "periodic_notice_dispatch#d10": {
        "status": "done",
        "completed_at": "2026-11-10T10:30:00+08:00",
        "steps_done": ["s1", "s2"],
        "snoozed_until": null,
        "muted_date": null
      },
      "periodic_notice_dispatch#d15": {
        "status": "done",
        "completed_at": "2026-11-16T10:15:00+08:00",
        "steps_done": ["s1", "s2"],
        "snoozed_until": null,
        "muted_date": null
      },
      "late_month_doc_reconcile": {
        "status": "in_progress",
        "completed_at": null,
        "steps_done": ["s1"],
        "snoozed_until": "2026-11-25T16:00:00+08:00",
        "muted_date": null
      },
      "adhoc_record_creation@1": {
        "status": "in_progress",
        "note": "第四季度临时汇总建档",
        "title_snapshot": "常规专项建档流程",
        "steps_snapshotted": true,
        "steps_snapshot": [
          { "id": "s1", "text": "汇总基础资料并检查必填字段", "required": true },
          { "id": "s2", "text": "完成系统建档并归档回执", "required": true }
        ],
        "completed_at": null,
        "steps_done": ["s1"],
        "snoozed_until": null,
        "muted_date": null
      }
    }
  },
  "manual_todos": [
    {
      "id": "todo_20261125_01",
      "title": "核对会议纪要并整理下周待办清单",
      "due_date": "2026-11-26",
      "done": false,
      "order": 1,
      "created_at": "2026-11-25T09:10:00+08:00",
      "completed_at": null,
      "from_month": null,
      "from_key": null
    }
  ]
}
```

### 3.3 原子写入与 `backups/` 滚动备份机制

为防止办公电脑突然断电、强制关机或磁盘瞬时异常导致 `data.json` 损坏或清空，写入层强制遵循以下流程：

1. **写入临时文件**：将最新 JSON 序列化写入同目录 `data.json.tmp`。
2. **刷盘落盘**：调用操作系统文件同步（`FlushFileBuffers` / `Sync`）确保内容完整落盘。
3. **滚动备份**：若现有 `data.json` 存在且校验合法，按时间戳（或按次节流，如距上次备份超过 10 分钟或跨日首次写入）复制一份至 `backups/data.YYYYMMDD-HHMMSS.json`，仅保留最近 **5 份**，超出自动清理最早备份。
4. **原子替换**：使用原子替换操作（Windows 下 `MoveFileExW` + `MOVEFILE_REPLACE_EXISTING`）将 `data.json.tmp` 替换为 `data.json`。
5. **启动自愈**：程序启动读取 `data.json` 若发现截断或 JSON 损坏，自动尝试从 `backups/` 中按时间倒序加载最近一份合法备份，并向用户弹出清晰恢复提示，绝不静默丢数据。
