package reforacle

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type Class int

const (
	Null Class = iota
	Integer
	Real
	Text
	Blob
)

func (c Class) String() string {
	return [...]string{"null", "integer", "real", "text", "blob"}[c]
}

type Value struct {
	Class Class
	I     *big.Int
	F     float64
	S     string
	B     []byte
	Type  string
	Raw   string
}

func (v Value) String() string {
	if v.Raw != "" && v.Type == "" {
		return v.Raw
	}
	switch v.Class {
	case Null:
		return "NULL"
	case Integer:
		return v.I.String()
	case Real:
		switch {
		case math.IsNaN(v.F):
			return "NaN"
		case math.IsInf(v.F, 1):
			return "Inf"
		case math.IsInf(v.F, -1):
			return "-Inf"
		}
		s := strconv.FormatFloat(v.F, 'g', -1, 64)
		if a := math.Abs(v.F); a == 0 || (a >= 1e-4 && a < 1e15) {
			s = strconv.FormatFloat(v.F, 'f', -1, 64)
		}
		if !strings.ContainsAny(s, ".eEIN") {
			s += ".0"
		}
		return s
	case Text:
		return quoteString(v.S)
	default:
		return "X'" + strings.ToUpper(hex.EncodeToString(v.B)) + "'"
	}
}

func ParseQuoted(s string) (Value, error) {
	v := Value{Raw: s}
	switch {
	case s == "NULL":
		v.Class = Null
	case strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'") && len(s) >= 2:
		v.Class, v.S = Text, unquoteString(s)
	case (strings.HasPrefix(s, "X'") || strings.HasPrefix(s, "x'")) && strings.HasSuffix(s, "'"):
		b, err := hex.DecodeString(s[2 : len(s)-1])
		if err != nil {
			return v, fmt.Errorf("bad blob %q: %w", s, err)
		}
		v.Class, v.B = Blob, b
	default:
		if i, ok := new(big.Int).SetString(s, 10); ok {
			v.Class, v.I = Integer, i
			return v, nil
		}
		f, err := parseFloat(s)
		if err != nil {
			return v, fmt.Errorf("unrecognized quote() output %q", s)
		}
		v.Class, v.F = Real, f
	}
	return v, nil
}

func parseFloat(s string) (float64, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "inf", "+inf", "infinity", "+infinity":
		return math.Inf(1), nil
	case "-inf", "-infinity":
		return math.Inf(-1), nil
	case "nan", "-nan":
		return math.NaN(), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := errors.AsType[*strconv.NumError](err); ok && errors.Is(ne.Err, strconv.ErrRange) {
			return f, nil
		}
		return 0, err
	}
	return f, nil
}

const DefaultTolerance = 1e-12

const (
	ModeValue       = "value"
	ModeJSON        = "json"
	ModeJSONExtract = "sqlite_json_extract"
	ModeDatetime    = "datetime"
)

func equalValues(a, b Value, mode string, tol float64) (ok bool, note string) {
	if tol == 0 {
		tol = DefaultTolerance
	}
	switch mode {
	case ModeJSON, ModeJSONExtract:
		return equalJSONValues(a, b, mode, tol)
	case ModeDatetime:
		if a.Class == Text && b.Class == Text {
			ta, okA := parseDatetime(a.S)
			tb, okB := parseDatetime(b.S)
			if okA && okB {
				if ta.Equal(tb) {
					if a.S != b.S {
						return true, "datetime"
					}
					return true, ""
				}
				return false, ""
			}
		}
	}
	return equalScalar(a, b, tol)
}

func equalScalar(a, b Value, tol float64) (bool, string) {
	if a.Class == Null || b.Class == Null {
		return a.Class == b.Class, ""
	}
	if isNum(a) && isNum(b) {
		switch {
		case a.Class == Integer && b.Class == Integer:
			return a.I.Cmp(b.I) == 0, ""
		case a.Class == Real && b.Class == Real:
			ok := floatsClose(a.F, b.F, tol)
			if ok && a.F != b.F && !math.IsNaN(a.F) {
				return true, "float tolerance"
			}
			return ok, ""
		default:
			i, f := a, b
			if a.Class == Real {
				i, f = b, a
			}
			return intEqualsFloat(i.I, f.F), "integer/real"
		}
	}
	if (a.Class == Text || a.Class == Blob) && (b.Class == Text || b.Class == Blob) {
		ab, bb := bytesOf(a), bytesOf(b)
		if !bytes.Equal(ab, bb) {
			return false, ""
		}
		if a.Class != b.Class {
			return true, "text/blob"
		}
		return true, ""
	}
	return false, ""
}

func isNum(v Value) bool { return v.Class == Integer || v.Class == Real }

func bytesOf(v Value) []byte {
	if v.Class == Blob {
		return v.B
	}
	return []byte(v.S)
}

func floatsClose(a, b, tol float64) bool {
	if a == b {
		return true
	}
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	if math.IsInf(a, 0) || math.IsInf(b, 0) {
		return false
	}
	return math.Abs(a-b) <= tol*math.Max(math.Abs(a), math.Abs(b))
}

func intEqualsFloat(i *big.Int, f float64) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return false
	}
	return new(big.Float).SetFloat64(f).Cmp(new(big.Float).SetInt(i)) == 0
}

type jv struct {
	kind    byte
	b       bool
	num     json.Number
	s       string
	arr     []jv
	members []jmember
}

type jmember struct {
	key string
	val jv
}

func parseJSON(s string) (jv, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	v, err := decodeJV(dec)
	if err != nil {
		return jv{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return jv{}, errors.New("trailing data after JSON value")
	}
	return v, nil
}

func decodeJV(dec *json.Decoder) (jv, error) {
	t, err := dec.Token()
	if err != nil {
		return jv{}, err
	}
	switch t := t.(type) {
	case nil:
		return jv{kind: 'n'}, nil
	case bool:
		return jv{kind: 'b', b: t}, nil
	case json.Number:
		return jv{kind: 'd', num: t}, nil
	case string:
		return jv{kind: 's', s: t}, nil
	case json.Delim:
		switch t {
		case '[':
			v := jv{kind: 'a'}
			for dec.More() {
				e, err := decodeJV(dec)
				if err != nil {
					return jv{}, err
				}
				v.arr = append(v.arr, e)
			}
			_, err := dec.Token()
			return v, err
		case '{':
			v := jv{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return jv{}, err
				}
				k, _ := kt.(string)
				e, err := decodeJV(dec)
				if err != nil {
					return jv{}, err
				}
				v.members = append(v.members, jmember{k, e})
			}
			_, err := dec.Token()
			return v, err
		}
	}
	return jv{}, fmt.Errorf("unexpected JSON token %v", t)
}

func jvEqual(a, b jv, tol float64) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case 'n':
		return true
	case 'b':
		return a.b == b.b
	case 's':
		return a.s == b.s
	case 'd':
		ai, aok := new(big.Int).SetString(string(a.num), 10)
		bi, bok := new(big.Int).SetString(string(b.num), 10)
		if aok && bok {
			return ai.Cmp(bi) == 0
		}
		af, err1 := parseFloat(string(a.num))
		bf, err2 := parseFloat(string(b.num))
		return err1 == nil && err2 == nil && floatsClose(af, bf, tol)
	case 'a':
		if len(a.arr) != len(b.arr) {
			return false
		}
		for i := range a.arr {
			if !jvEqual(a.arr[i], b.arr[i], tol) {
				return false
			}
		}
		return true
	default:
		if len(a.members) != len(b.members) {
			return false
		}
		used := make([]bool, len(b.members))
	next:
		for _, m := range a.members {
			for j, n := range b.members {
				if !used[j] && m.key == n.key && jvEqual(m.val, n.val, tol) {
					used[j] = true
					continue next
				}
			}
			return false
		}
		return true
	}
}

func toJSON(v Value, extract bool) (jv, bool, error) {
	switch v.Class {
	case Null:
		return jv{kind: 'n'}, true, nil
	case Integer:
		return jv{kind: 'd', num: json.Number(v.I.String())}, false, nil
	case Real:
		if math.IsNaN(v.F) || math.IsInf(v.F, 0) {
			return jv{}, false, fmt.Errorf("non-finite real %v", v.F)
		}
		return jv{kind: 'd', num: json.Number(strconv.FormatFloat(v.F, 'g', -1, 64))}, false, nil
	}
	s := v.S
	if v.Class == Blob {
		s = string(v.B)
	}
	if extract {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
			if j, err := parseJSON(s); err == nil {
				return j, false, nil
			}
		}
		return jv{kind: 's', s: s}, false, nil
	}
	j, err := parseJSON(s)
	return j, false, err
}

func equalJSONValues(a, b Value, mode string, tol float64) (bool, string) {
	extract := mode == ModeJSONExtract
	if !extract && (a.Class == Null || b.Class == Null) {
		return a.Class == b.Class, ""
	}
	ja, aSQLNull, err1 := toJSON(a, extract)
	jb, _, err2 := toJSON(b, false)
	if err1 != nil || err2 != nil {
		ok, note := equalScalar(a, b, tol)
		if ok {
			return true, note
		}
		return false, "not JSON"
	}
	if extract && (aSQLNull || b.Class == Null) {
		return (aSQLNull || ja.kind == 'n') && (b.Class == Null || jb.kind == 'n'), ""
	}
	if !jvEqual(ja, jb, tol) {
		return false, ""
	}
	if a.Class == b.Class && a.S == b.S && bytes.Equal(a.B, b.B) && a.Class != Integer && a.Class != Real {
		return true, ""
	}
	return true, "json"
}

var datetimeLayouts = []string{
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04",
	"2006-01-02T15:04",
	"2006-01-02",
	"15:04:05.999999999",
	"15:04",
}

func parseDatetime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range datetimeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
