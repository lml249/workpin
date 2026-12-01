package core

import (
	"fmt"
	"strings"
	"time"
)

const (
	StateSchemaVersion = 1

	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusDone       = "done"
)

// State 表示 data.json 的运行态数据结构。
type State struct {
	SchemaVersion int                                 `json:"schema_version"`
	UpdatedAt     string                              `json:"updated_at"`
	UIState       UIState                             `json:"ui_state"`
	Months        map[string]map[string]*TaskProgress `json:"months"`
	ManualSeq     map[string]int                      `json:"manual_seq,omitempty"`
	ManualTodos   []*ManualTodo                       `json:"manual_todos"`
}

// UIState 记录窗口形态与几何位置。
type UIState struct {
	WindowMode string `json:"window_mode,omitempty"`
	EdgeSide   string `json:"edge_side,omitempty"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// StepSnapshot 固化 manual_recurring 实例创建时的 SOP 子步骤定义。
type StepSnapshot struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
}

// TaskProgress 记录单条月度任务实例的运行态进度。
type TaskProgress struct {
	Status              string         `json:"status"`
	Waiting             bool           `json:"waiting,omitempty"`
	Note                string         `json:"note,omitempty"`
	TitleSnapshot       string         `json:"title_snapshot,omitempty"`
	StepsSnapshotted    bool           `json:"steps_snapshotted,omitempty"`
	StepsSnapshot       []StepSnapshot `json:"steps_snapshot,omitempty"`
	ScheduledDate       string         `json:"scheduled_date,omitempty"`
	DueDate             string         `json:"due_date,omitempty"`
	CompletedAt         *string        `json:"completed_at"`
	StepsDone           []string       `json:"steps_done"`
	SnoozedUntil        *string        `json:"snoozed_until"`
	MutedDate           *string        `json:"muted_date"`
	LastRemindedDate    string         `json:"last_reminded_date,omitempty"`
	LastRemindedBatch   string         `json:"last_reminded_batch,omitempty"`
	TransferredToTodoID string         `json:"transferred_to_todo_id,omitempty"`
}

// ManualTodo 表示一条手动临时待办事项。
type ManualTodo struct {
	ID                string  `json:"id"`
	Title             string  `json:"title"`
	DueDate           *string `json:"due_date"`
	Done              bool    `json:"done"`
	Waiting           bool    `json:"waiting,omitempty"`
	Order             int     `json:"order"`
	CreatedAt         string  `json:"created_at"`
	CompletedAt       *string `json:"completed_at"`
	FromMonth         *string `json:"from_month"`
	FromKey           *string `json:"from_key"`
	LastRemindedDate  string  `json:"last_reminded_date,omitempty"`
	LastRemindedBatch string  `json:"last_reminded_batch,omitempty"`
}

// NewEmptyState 创建一份空白初始化的运行态对象。
func NewEmptyState() *State {
	return &State{
		SchemaVersion: StateSchemaVersion,
		Months:        make(map[string]map[string]*TaskProgress),
		ManualTodos:   make([]*ManualTodo, 0),
	}
}

// EnsureMonth 确保指定月份节点存在（跨月初始化空白当月节点且完整保留历史月份）。
func EnsureMonth(state *State, monthKey string) map[string]*TaskProgress {
	if state == nil {
		return nil
	}
	if state.Months == nil {
		state.Months = make(map[string]map[string]*TaskProgress)
	}
	m, ok := state.Months[monthKey]
	if !ok || m == nil {
		m = make(map[string]*TaskProgress)
		state.Months[monthKey] = m
	}
	return m
}

// ExpandPath 按实例所属年月展开路径中的 {YYYY}、{MM}、{YYYYMM} 占位符。
func ExpandPath(raw string, year int, month time.Month) string {
	yyyy := fmt.Sprintf("%04d", year)
	mm := fmt.Sprintf("%02d", int(month))
	yyyymm := yyyy + mm
	replacer := strings.NewReplacer(
		"{YYYYMM}", yyyymm,
		"{YYYY}", yyyy,
		"{MM}", mm,
	)
	return replacer.Replace(raw)
}

// FixedDayInstanceKey 生成 fixed_days 任务实例的规范状态键：<task_id>#dNN。
func FixedDayInstanceKey(taskID string, day int) string {
	return fmt.Sprintf("%s#d%02d", taskID, day)
}

// ManualInstanceKey 生成 manual_recurring 任务实例的规范状态键：<task_id>@<seq>。
func ManualInstanceKey(taskID string, seq int) string {
	return fmt.Sprintf("%s@%d", taskID, seq)
}

// FormatTaskDisplayTitle 组合任务标题与实例备注（如批次号/备注）。
func FormatTaskDisplayTitle(title, note string) string {
	trimmedNote := strings.TrimSpace(note)
	if trimmedNote == "" {
		return title
	}
	return title + " · " + trimmedNote
}

func stringPtr(s string) *string {
	v := s
	return &v
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
