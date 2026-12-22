package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseFormat(t *testing.T) {
	for in, want := range map[string]string{"json": JSON, "JSON": JSON, " table ": Table} {
		got, err := ParseFormat(in)
		if err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Error("ParseFormat(yaml) should fail")
	}
}

func TestWriteJSON(t *testing.T) {
	// Field order and number formatting must survive untouched.
	const raw = "{\n  \"b\": 1.50,\n  \"a\": [1, 2]\n}\n"
	tests := []struct {
		name   string
		raw    string
		pretty bool
		want   string
	}{
		{"compact", raw, false, "{\"b\":1.50,\"a\":[1,2]}\n"},
		{"pretty", raw, true, "{\n  \"b\": 1.50,\n  \"a\": [\n    1,\n    2\n  ]\n}\n"},
		{"empty body", "", false, "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := WriteJSON(&buf, []byte(tt.raw), tt.pretty); err != nil {
				t.Fatal(err)
			}
			if buf.String() != tt.want {
				t.Errorf("got %q, want %q", buf.String(), tt.want)
			}
		})
	}
	if err := WriteJSON(&bytes.Buffer{}, []byte("{broken"), false); err == nil {
		t.Error("invalid JSON should be an error")
	}
}

func TestTableWrite(t *testing.T) {
	table := &TableData{
		Headers: []string{"TRACK", "STATUS"},
		Rows: [][]string{
			{"production", "completed"},
			{"beta", "multi\nline   text"},
		},
	}
	var buf bytes.Buffer
	if err := table.Write(&buf); err != nil {
		t.Fatal(err)
	}
	want := "TRACK       STATUS\nproduction  completed\nbeta        multi line text\n"
	if buf.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func TestTableTruncatesFreeTextOnly(t *testing.T) {
	text := strings.TrimSpace(strings.Repeat("été ", 60))
	url := "https://example.invalid/" + strings.Repeat("a", 200)
	var buf bytes.Buffer
	table := &TableData{Headers: []string{"VALUE"}, Rows: [][]string{{text}, {url}}}
	if err := table.Write(&buf); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(buf.String(), "\n")
	if got := len([]rune(lines[1])); got != 80 || !strings.HasSuffix(lines[1], "…") {
		t.Errorf("free text is %d runes: %q", got, lines[1])
	}
	if lines[2] != url {
		t.Errorf("a URL must not be truncated: %q", lines[2])
	}
}

func TestKeyValueAndCell(t *testing.T) {
	table := KeyValue(map[string]any{
		"b":    []any{"x", "y"},
		"a":    "text",
		"c":    map[string]any{"k": true},
		"none": nil,
	})
	want := [][]string{{"a", "text"}, {"b", "x, y"}, {"c", `{"k":true}`}, {"none", ""}}
	if len(table.Rows) != len(want) {
		t.Fatalf("rows = %v", table.Rows)
	}
	for i, row := range want {
		if table.Rows[i][0] != row[0] || table.Rows[i][1] != row[1] {
			t.Errorf("row %d = %v, want %v", i, table.Rows[i], row)
		}
	}
}

// Text from other people must not be able to move the cursor, clear the
// screen or show one thing and mean another.
func TestTableDropsTerminalControls(t *testing.T) {
	table := &TableData{Headers: []string{"TEXT"}, Rows: [][]string{
		{"a\x1b[2Jb\x1b]0;title\x07c\u009b1m\x7f"},
		{"\u202egnp.exe\u2066x\u2069"},
		{"line one\r\n\tline two"},
		{"मराठी עברית 👩‍💻 é"},
	}}
	var buf bytes.Buffer
	if err := table.Write(&buf); err != nil {
		t.Fatal(err)
	}
	want := "TEXT\na[2Jb]0;titlec1m\ngnp.exex\nline one line two\nमराठी עברית 👩‍💻 é\n"
	if buf.String() != want {
		t.Errorf("got %q\nwant %q", buf.String(), want)
	}
}
