// Package output renders command results as JSON or as a table.
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"unicode"
)

// Output formats.
const (
	JSON  = "json"
	Table = "table"
)

// ParseFormat validates a format name.
func ParseFormat(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case JSON:
		return JSON, nil
	case Table:
		return Table, nil
	}
	return "", fmt.Errorf("unknown output format %q (want json or table)", s)
}

// WriteJSON writes raw JSON, compact by default and indented when pretty.
// Field order and number formatting are preserved.
func WriteJSON(w io.Writer, raw []byte, pretty bool) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var buf bytes.Buffer
	var err error
	if pretty {
		err = json.Indent(&buf, raw, "", "  ")
	} else {
		err = json.Compact(&buf, raw)
	}
	if err != nil {
		return fmt.Errorf("format JSON output: %w", err)
	}
	buf.WriteByte('\n')
	_, err = w.Write(buf.Bytes())
	return err
}

// TableData is a simple grid with a header row.
type TableData struct {
	Headers []string
	Rows    [][]string
}

// Write renders the table with aligned columns.
func (t *TableData) Write(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(t.Headers, "\t"))
	for _, row := range t.Rows {
		cells := make([]string, len(row))
		for i, c := range row {
			cells[i] = oneLine(c)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

// unprintable drops characters that act on a terminal instead of showing
// up in it: control characters, such as the one that starts an escape
// sequence, and the marks that reverse the direction of text. Reviews and
// crash reports are written by other people and may contain them.
func unprintable(r rune) rune {
	if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
		return -1
	}
	return r
}

// oneLine keeps a cell on a single row. Free text is cut to a bounded
// width; values without spaces (URLs, hashes, IDs) are kept whole so they
// stay usable.
func oneLine(s string) string {
	s = strings.Map(unprintable, strings.Join(strings.Fields(s), " "))
	const limit = 80
	if r := []rune(s); len(r) > limit && strings.Contains(s, " ") {
		return string(r[:limit-1]) + "…"
	}
	return s
}

// KeyValue renders a JSON object as a two-column table, for commands that
// return a single resource.
func KeyValue(obj map[string]any) *TableData {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	t := &TableData{Headers: []string{"FIELD", "VALUE"}}
	for _, k := range keys {
		t.Rows = append(t.Rows, []string{k, Cell(obj[k])})
	}
	return t
}

// Cell renders a decoded JSON value for a table cell.
func Cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = Cell(e)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	default:
		return fmt.Sprint(x)
	}
}
