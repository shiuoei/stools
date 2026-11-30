// Package jsonfmt formats JSON without converting numbers to float64.
package jsonfmt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/shiuoei/stools/internal/tool"
)

type Operation string

const (
	Format   Operation = "format"
	Compact  Operation = "compact"
	Validate Operation = "validate"
	Escape   Operation = "escape"
	Unescape Operation = "unescape"
)

// Options are an immutable snapshot for one execution, not persisted content.
type Options struct {
	Operation Operation
	Indent    string
	SortKeys  bool
}

type Tool struct{ Options Options }

func (Tool) Info() tool.Info {
	return tool.Info{ID: "json.format", Name: "JSON 格式化", Description: "格式化、压缩、校验与转义，自选缩进和键排序，保留数字精度。", Category: "文本与数据"}
}

func (t Tool) Run(ctx context.Context, input string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(input) > tool.MaxInputBytes {
		return "", fmt.Errorf("输入不能超过 1 MiB")
	}
	if len(bytes.TrimSpace([]byte(input))) == 0 {
		return "", fmt.Errorf("请先输入 JSON 内容")
	}
	o := t.Options
	if o.Operation == "" {
		o.Operation = Format
	}
	if o.Indent == "" {
		o.Indent = "  "
	}
	if o.Indent != "  " && o.Indent != "    " && o.Indent != "\t" {
		return "", fmt.Errorf("不支持的缩进")
	}
	// UTF-8 BOM is common in clipboard content; JSON itself has no BOM.
	input = strings.TrimPrefix(input, "\ufeff")
	if !utf8.ValidString(input) {
		return "", fmt.Errorf("输入包含无效 UTF-8 字符")
	}
	if !json.Valid([]byte(input)) {
		var b bytes.Buffer
		err := json.Compact(&b, []byte(input))
		return "", syntaxError(input, err)
	}
	if o.Operation == Unescape {
		var decoded string
		if err := json.Unmarshal([]byte(input), &decoded); err != nil || strings.TrimSpace(input)[0] != '"' {
			return "", fmt.Errorf("反转义需要一个 JSON 字符串，例如 \"{\\\"ok\\\":true}\"")
		}
		// Unescape exactly one layer; it may be ordinary text rather than JSON.
		return decoded, ctx.Err()
	}
	if o.Operation == Escape {
		data, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		return string(data), ctx.Err()
	}
	if o.Operation == Validate {
		return "JSON 校验通过", ctx.Err()
	}
	if o.Operation != Format && o.Operation != Compact {
		return "", fmt.Errorf("不支持的 JSON 操作")
	}
	input = strings.TrimSpace(input)
	if err := checkExpansion(ctx, input, len(o.Indent), o.Operation == Format); err != nil {
		return "", err
	}
	if o.SortKeys {
		d := json.NewDecoder(strings.NewReader(input))
		d.UseNumber()
		data, err := sortedValue(ctx, d)
		if err != nil {
			return "", err
		}
		input = string(data)
		if err := checkExpansion(ctx, input, len(o.Indent), o.Operation == Format); err != nil {
			return "", err
		}
	}
	var out bytes.Buffer
	var err error
	if o.Operation == Compact {
		err = json.Compact(&out, []byte(input))
	} else {
		err = json.Indent(&out, []byte(input), "", o.Indent)
	}
	if err != nil {
		return "", syntaxError(input, err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func syntaxError(input string, err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		end := min(len(input), max(0, int(syntax.Offset)-1))
		prefix := input[:end]
		line := strings.Count(prefix, "\n") + 1
		column := utf8.RuneCountInString(prefix[strings.LastIndex(prefix, "\n")+1:]) + 1
		return fmt.Errorf("JSON 格式错误 · 第 %d 行，第 %d 列（字节 %d）：%w", line, column, syntax.Offset, err)
	}
	return fmt.Errorf("JSON 格式错误：%w", err)
}

// Bound both nesting and whitespace amplification before allocating formatted output.
func checkExpansion(ctx context.Context, input string, indent int, pretty bool) error {
	depth, estimate := 0, len(input)
	quoted, escaped := false, false
	for i := 0; i < len(input); i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		b := input[i]
		if quoted {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				quoted = false
			}
			continue
		}
		switch b {
		case '"':
			quoted = true
		case '{', '[':
			depth++
			estimate += 2 + depth*indent
		case '}', ']':
			estimate += 2 + depth*indent
			depth--
		case ',':
			estimate += 2 + depth*indent
		case ':':
			estimate++
		}
		if depth > 256 {
			return fmt.Errorf("嵌套超过 256 层，请缩小数据后重试")
		}
		if pretty && estimate > 16<<20 {
			return fmt.Errorf("格式化结果可能超过 16 MiB，请使用压缩或缩小数据")
		}
	}
	return nil
}

// Token decoding retains number lexemes. Stable member sorting preserves duplicate
// keys instead of silently dropping them through a map[string]any conversion.
func sortedValue(ctx context.Context, d *json.Decoder) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, container := token.(json.Delim)
	if !container {
		return json.Marshal(token)
	}
	var out bytes.Buffer
	out.WriteByte(byte(delim))
	if delim == '{' {
		type member struct {
			key   string
			value []byte
		}
		var members []member
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			value, err := sortedValue(ctx, d)
			if err != nil {
				return nil, err
			}
			members = append(members, member{key.(string), value})
		}
		sort.SliceStable(members, func(i, j int) bool { return members[i].key < members[j].key })
		for i, m := range members {
			if i > 0 {
				out.WriteByte(',')
			}
			key, _ := json.Marshal(m.key)
			out.Write(key)
			out.WriteByte(':')
			out.Write(m.value)
		}
	} else {
		for i := 0; d.More(); i++ {
			if i > 0 {
				out.WriteByte(',')
			}
			value, err := sortedValue(ctx, d)
			if err != nil {
				return nil, err
			}
			out.Write(value)
		}
	}
	closing, err := d.Token()
	if err != nil {
		return nil, err
	}
	out.WriteByte(byte(closing.(json.Delim)))
	return out.Bytes(), nil
}
