package jsonfmt

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/shiuoei/stools/internal/tool"
)

func TestPreservesNumbersAndOrder(t *testing.T) {
	got, err := (Tool{}).Run(context.Background(), `{"z":9007199254740993,"a":1.2300e+45}`)
	if err != nil {
		t.Fatal(err)
	}
	if got != "{\n  \"z\": 9007199254740993,\n  \"a\": 1.2300e+45\n}" {
		t.Fatalf("unexpected result: %s", got)
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", " ", "{", "{} []", strings.Repeat(" ", tool.MaxInputBytes+1)} {
		if _, err := (Tool{}).Run(context.Background(), input); err == nil {
			t.Fatalf("accepted invalid input of length %d", len(input))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Tool{}).Run(ctx, "{}"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestOperations(t *testing.T) {
	for _, tc := range []struct {
		name        string
		options     Options
		input, want string
	}{
		{"compact", Options{Operation: Compact}, " {\n\"z\": 1.2300e+45, \"a\":9007199254740993 } ", `{"z":1.2300e+45,"a":9007199254740993}`},
		{"tabs", Options{Indent: "\t"}, `{"a":[1]}`, "{\n\t\"a\": [\n\t\t1\n\t]\n}"},
		{"BOM", Options{}, "\ufeff{\"中文\":true}", "{\n  \"中文\": true\n}"},
		{"sort nested and duplicates", Options{Operation: Compact, SortKeys: true}, `{"z":[{"b":1.2300e+45,"a":9007199254740993}],"a":1,"a":2}`, `{"a":1,"a":2,"z":[{"a":9007199254740993,"b":1.2300e+45}]}`},
		{"escape", Options{Operation: Escape}, `{"a":"中文"}`, `"{\"a\":\"中文\"}"`},
		{"unescape JSON", Options{Operation: Unescape}, `"{\"a\":1}"`, `{"a":1}`},
		{"unescape text one layer", Options{Operation: Unescape}, `"a\nb\\nc"`, "a\nb\\nc"},
		{"validate primitive", Options{Operation: Validate}, "null", "JSON 校验通过"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (Tool{Options: tc.options}).Run(context.Background(), tc.input)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestDiagnosticsAndBounds(t *testing.T) {
	_, err := (Tool{}).Run(context.Background(), "{\n  \"中文\": ?\n}")
	if err == nil || !strings.Contains(err.Error(), "第 2 行，第 9 列") {
		t.Fatalf("missing Unicode position: %v", err)
	}
	for _, tc := range []struct {
		options Options
		input   string
	}{
		{Options{}, strings.Repeat("[", 257) + "0" + strings.Repeat("]", 257)},
		{Options{}, strings.Repeat("[", 200) + strings.Repeat("0,", 50000) + "0" + strings.Repeat("]", 200)},
		{Options{Operation: Unescape}, `null`},
		{Options{Operation: Unescape}, `{}`},
		{Options{Operation: Compact}, "\"\xff\""},
	} {
		if _, err := (Tool{Options: tc.options}).Run(context.Background(), tc.input); err == nil {
			t.Fatal("accepted invalid or unbounded operation")
		}
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	input := "{\"text\":\"中文😀\\n\\\\\\\"\",\"n\":1e100}"
	escaped, err := (Tool{Options: Options{Operation: Escape}}).Run(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := (Tool{Options: Options{Operation: Unescape}}).Run(context.Background(), escaped)
	if err != nil || got != input {
		t.Fatalf("round trip: %q %v", got, err)
	}
}
