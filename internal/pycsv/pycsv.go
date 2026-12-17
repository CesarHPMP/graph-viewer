// Package pycsv writes and reads CSV files exactly the way the original Python
// crawlers did (csv.DictWriter / csv.DictReader), so output from the Go and
// Python versions can be mixed, compared byte for byte and resumed from either.
package pycsv

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Value is one cell as Python held it: nil (None), bool, int64, float64
// (Python float) or string.
type Value = any

// Row is an ordered dict, like a Python dict built row by row.
type Row struct {
	Keys []string
	Vals map[string]Value
}

func NewRow() *Row { return &Row{Vals: map[string]Value{}} }

func (r *Row) Set(k string, v Value) {
	if _, ok := r.Vals[k]; !ok {
		r.Keys = append(r.Keys, k)
	}
	r.Vals[k] = v
}

func (r *Row) Get(k string) Value { return r.Vals[k] }

func (r *Row) Clone() *Row {
	c := &Row{Keys: append([]string(nil), r.Keys...), Vals: make(map[string]Value, len(r.Vals))}
	for k, v := range r.Vals {
		c.Vals[k] = v
	}
	return c
}

// String returns a cell's text when it is a string, or "".
func (r *Row) String(k string) string {
	if s, ok := r.Vals[k].(string); ok {
		return s
	}
	return ""
}

// PyFloat formats like Python's repr(float).
func PyFloat(x float64) string {
	switch {
	case x != x:
		return "nan"
	case x > 1.7976931348623157e308:
		return "inf"
	case x < -1.7976931348623157e308:
		return "-inf"
	case x == 0:
		if 1/x < 0 {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if x < 0 {
		sign, x = "-", -x
	}
	e := strconv.FormatFloat(x, 'e', -1, 64) // d.dddde±XX, shortest round-trip
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	if exp >= -4 && exp < 16 {
		if exp >= 0 {
			for len(digits) < exp+1 {
				digits += "0"
			}
			frac := digits[exp+1:]
			if frac == "" {
				frac = "0"
			}
			return sign + digits[:exp+1] + "." + frac
		}
		return sign + "0." + strings.Repeat("0", -exp-1) + digits
	}
	m := digits
	if len(digits) > 1 {
		m = digits[:1] + "." + digits[1:]
	}
	es := "+"
	if exp < 0 {
		es, exp = "-", -exp
	}
	return fmt.Sprintf("%s%se%s%02d", sign, m, es, exp)
}

// Cell renders a value as Python's csv module would (str(value), None -> "").
func Cell(v Value) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return PyFloat(t)
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func field(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// Write writes a header and rows (QUOTE_MINIMAL, \r\n line endings).
func Write(w io.Writer, fieldnames []string, rows []*Row) error {
	var b bytes.Buffer
	line := func(cells []string) {
		for i, c := range cells {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(field(c))
		}
		b.WriteString("\r\n")
	}
	line(fieldnames)
	cells := make([]string, len(fieldnames))
	for _, r := range rows {
		for i, k := range fieldnames {
			cells[i] = Cell(r.Vals[k])
		}
		line(cells)
		if b.Len() > 1<<20 {
			if _, err := w.Write(b.Bytes()); err != nil {
				return err
			}
			b.Reset()
		}
	}
	_, err := w.Write(b.Bytes())
	return err
}

func WriteFile(path string, fieldnames []string, rows []*Row) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := Write(f, fieldnames, rows); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadFile reads a CSV like csv.DictReader: every value is a string; a short
// row leaves its missing keys as nil (DictReader's restval None).
func ReadFile(path string) (fieldnames []string, rows []*Row, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	all, err := r.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(all) == 0 {
		return nil, nil, nil
	}
	fieldnames = all[0]
	for _, rec := range all[1:] {
		if len(rec) == 1 && rec[0] == "" {
			continue
		}
		row := NewRow()
		for i, k := range fieldnames {
			if i < len(rec) {
				row.Set(k, rec[i])
			} else {
				row.Set(k, nil)
			}
		}
		rows = append(rows, row)
	}
	return fieldnames, rows, nil
}
