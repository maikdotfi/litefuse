package handlers

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"
)

// funcMap holds the template helpers used across views.
var funcMap = template.FuncMap{
	"ts":         formatTS,
	"tsShort":    formatTSShort,
	"durMs":      formatDurMs,
	"dur":        formatDurNanos,
	"comma":      comma,
	"cost":       formatCost,
	"prettyJSON": prettyJSON,
	"ns":         nullStr,
	"ni":         nullInt,
	"nf":         nullFloat,
	"truncate":   truncate,
	"tags":       decodeTags,
	"add":        func(a, b int) int { return a + b },
	"json":       toJSON,
}

// formatTS renders unix nanos as a human-readable local timestamp.
func formatTS(nanos int64) string {
	if nanos == 0 {
		return "—"
	}
	return time.Unix(0, nanos).Format("2006-01-02 15:04:05")
}

func formatTSShort(nanos int64) string {
	if nanos == 0 {
		return "—"
	}
	return time.Unix(0, nanos).Format("15:04:05.000")
}

// formatDurMs renders a millisecond duration; -1 means still open.
func formatDurMs(ms float64) string {
	if ms < 0 {
		return "—"
	}
	if ms < 1000 {
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.2f s", ms/1000)
}

// formatDurNanos renders the gap between two unix-nano values.
func formatDurNanos(start int64, end sql.NullInt64) string {
	if !end.Valid {
		return "—"
	}
	return formatDurMs(float64(end.Int64-start) / 1e6)
}

// comma formats an integer with thousands separators.
func comma(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// formatCost renders a USD cost; blank for zero so tables stay quiet.
func formatCost(c float64) string {
	if c == 0 {
		return "—"
	}
	if c < 0.01 {
		return fmt.Sprintf("$%.5f", c)
	}
	return fmt.Sprintf("$%.4f", c)
}

// prettyJSON indents a JSON string for display; if the input is not valid JSON
// it is returned unchanged so plain-text payloads still show.
func prettyJSON(s sql.NullString) string {
	if !s.Valid || s.String == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(s.String), "", "  "); err != nil {
		return s.String
	}
	return buf.String()
}

func nullStr(s sql.NullString) string {
	if !s.Valid {
		return ""
	}
	return s.String
}

func nullInt(n sql.NullInt64) string {
	if !n.Valid {
		return "—"
	}
	return comma(n.Int64)
}

func nullFloat(f sql.NullFloat64) string {
	if !f.Valid {
		return "—"
	}
	return formatCost(f.Float64)
}

// truncate shortens a string to n runes with an ellipsis.
func truncate(n int, s string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// decodeTags parses a JSON array string into a slice for ranging in templates.
func decodeTags(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// toJSON marshals a value for embedding in a <script> data block.
func toJSON(v any) (template.JS, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return template.JS(b), nil
}
