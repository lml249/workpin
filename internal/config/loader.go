package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// SyntaxError 表示 JSON 解析阶段带精准行列定位的错误。
type SyntaxError struct {
	Line   int
	Column int
	Offset int64
	Reason string
	Err    error
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("JSON 解析错误（第 %d 行 第 %d 列）: %s", e.Line, e.Column, e.Reason)
}

func (e *SyntaxError) Unwrap() error {
	return e.Err
}

// ParseBytes 解析配置字节流并执行完整 Schema 校验。
// 若存在 UTF-8 BOM 将自动剥离兼容处理；发生 JSON 语法错误时返回精准行列号。
func ParseBytes(data []byte) (*Config, error) {
	payload := data
	if bytes.HasPrefix(payload, utf8BOM) {
		payload = payload[len(utf8BOM):]
	}

	if len(bytes.TrimSpace(payload)) == 0 {
		return nil, &SyntaxError{
			Line:   1,
			Column: 1,
			Offset: 0,
			Reason: "配置文件内容为空",
		}
	}

	top, err := decodeStrictTopLevelObject(payload)
	if err != nil {
		return nil, err
	}

	if err := validateTopLevelContainers(top); err != nil {
		return nil, err
	}

	cfg := &Config{
		Settings: DefaultSettings(),
	}

	if err := json.Unmarshal(payload, cfg); err != nil {
		return nil, wrapJSONError(payload, err)
	}

	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func decodeStrictTopLevelObject(payload []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	tok, err := dec.Token()
	if err != nil {
		return nil, wrapJSONError(payload, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, ValidationErrors{{Field: "", Message: "配置顶层必须为 JSON 对象"}}
	}

	top := make(map[string]json.RawMessage)
	seenLower := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, wrapJSONError(payload, err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, ValidationErrors{{Field: "", Message: "配置顶层键必须为字符串"}}
		}
		lowerKey := strings.ToLower(key)
		if key != lowerKey {
			return nil, ValidationErrors{{Field: key, Message: fmt.Sprintf("顶层键 %q 必须使用小写形式 %q", key, lowerKey)}}
		}
		if _, dup := seenLower[lowerKey]; dup {
			return nil, ValidationErrors{{Field: key, Message: fmt.Sprintf("顶层存在重复键 %q", key)}}
		}

		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, wrapJSONError(payload, err)
		}
		seenLower[lowerKey] = struct{}{}
		top[key] = raw
	}

	endTok, err := dec.Token()
	if err != nil {
		return nil, wrapJSONError(payload, err)
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, ValidationErrors{{Field: "", Message: "JSON 对象结束符异常"}}
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, wrapJSONError(payload, err)
		}
		offset := dec.InputOffset()
		line, col := byteOffsetToLineCol(payload, offset)
		return nil, &SyntaxError{
			Line:   line,
			Column: col,
			Offset: offset,
			Reason: "JSON 末尾存在多余非法数据",
		}
	}

	return top, nil
}

func validateTopLevelContainers(top map[string]json.RawMessage) error {
	var errs ValidationErrors
	addErr := func(field, msg string) {
		errs = append(errs, ValidationError{Field: field, Message: msg})
	}

	if raw, ok := top["schema_version"]; !ok || isJSONNull(raw) {
		addErr("schema_version", "必填字段缺失或为空")
	} else if !isJSONNumber(raw) {
		addErr("schema_version", "必须为 JSON 数字")
	}

	if raw, ok := top["settings"]; !ok {
		addErr("settings", "必填顶层字段缺失")
	} else if !isJSONObject(raw) {
		addErr("settings", "必须为非 null 的 JSON 对象")
	}

	if raw, ok := top["holidays"]; !ok {
		addErr("holidays", "必填顶层字段缺失")
	} else if !isJSONObject(raw) {
		addErr("holidays", "必须为非 null 的 JSON 对象")
	}

	if raw, ok := top["tasks"]; !ok {
		addErr("tasks", "必填顶层字段缺失")
	} else if !isJSONArray(raw) {
		addErr("tasks", "必须为非 null 的 JSON 数组")
	}

	if len(errs) > 0 {
		return errs
	}
	return nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func isJSONNumber(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	c := trimmed[0]
	return c == '-' || (c >= '0' && c <= '9')
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func isJSONArray(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '['
}

func wrapJSONError(payload []byte, err error) error {
	var synErr *json.SyntaxError
	if errors.As(err, &synErr) {
		line, col := byteOffsetToLineCol(payload, synErr.Offset)
		return &SyntaxError{
			Line:   line,
			Column: col,
			Offset: synErr.Offset,
			Reason: synErr.Error(),
			Err:    err,
		}
	}

	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		line, col := byteOffsetToLineCol(payload, typeErr.Offset)
		reason := fmt.Sprintf("字段 %q 类型不匹配（收到 %s，期望 %s）", typeErr.Field, typeErr.Value, typeErr.Type)
		if typeErr.Field == "" {
			reason = fmt.Sprintf("类型不匹配（收到 %s，期望 %s）", typeErr.Value, typeErr.Type)
		}
		return &SyntaxError{
			Line:   line,
			Column: col,
			Offset: typeErr.Offset,
			Reason: reason,
			Err:    err,
		}
	}

	return fmt.Errorf("JSON 解析失败: %w", err)
}

// LoadFileReadOnly 以只读模式（os.O_RDONLY）加载并校验配置文件，返回解析结果与原始字节 SHA-256。
func LoadFileReadOnly(path string) (*Config, [32]byte, error) {
	var zeroHash [32]byte

	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, zeroHash, fmt.Errorf("只读打开配置文件失败: %w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, zeroHash, fmt.Errorf("读取配置文件失败: %w", err)
	}

	hash := sha256.Sum256(raw)
	cfg, err := ParseBytes(raw)
	if err != nil {
		return nil, hash, err
	}
	return cfg, hash, nil
}

// byteOffsetToLineCol 将 JSON 字节偏移（encoding/json 为 1-based 或末尾偏移）转换为 1-based 行列号。
func byteOffsetToLineCol(data []byte, offset int64) (line int, col int) {
	line = 1
	col = 1
	if len(data) == 0 || offset <= 1 {
		return line, col
	}

	// encoding/json.SyntaxError.Offset 表示已读取字节数（1-based 指向出错字节）。
	limit := int(offset - 1)
	if limit > len(data) {
		limit = len(data)
	}

	i := 0
	for i < limit {
		r, size := utf8.DecodeRune(data[i:limit])
		if r == '\n' {
			line++
			col = 1
		} else if r == '\r' {
			// 忽略 \r\n 中的 \r，避免列号偏移；单独的 \r 也按换行处理。
			if i+1 < limit && data[i+1] == '\n' {
				i += size
				continue
			}
			line++
			col = 1
		} else {
			col++
		}
		i += size
	}
	return line, col
}
