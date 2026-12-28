package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Kind string

const (
	KindMasked        Kind = "masked"
	KindMissing       Kind = "missing"
	KindContamination Kind = "contamination"
)

type Difficulty string

const (
	Easy   Difficulty = "easy"
	Medium Difficulty = "medium"
	Hard   Difficulty = "hard"
)

type TestCase struct {
	SQL         string         `json:"sql"`
	Expect      []string       `json:"expect,omitempty"`
	ExpectError string         `json:"expect_error,omitempty"`
	Note        string         `json:"note,omitempty"`
	Setup       []string       `json:"setup,omitempty"`
	Limits      map[string]int `json:"limits,omitempty"`
}

var LimitIDs = map[string]int{
	"length": 0, "sql_length": 1, "column": 2, "expr_depth": 3, "compound_select": 4,
	"vdbe_op": 5, "function_arg": 6, "attached": 7, "like_pattern_length": 8,
	"variable_number": 9, "trigger_depth": 10, "worker_threads": 11,
}

func (tc TestCase) HasEnv() bool { return len(tc.Setup) > 0 || len(tc.Limits) > 0 }

func CanonicalSQL(sql string) string {
	return "WITH kcook_t(v) AS (" + strings.TrimRight(strings.TrimSpace(sql), ";") + ") SELECT quote(v) FROM kcook_t"
}

var ReservedFunctions = map[string]bool{"quote": true}

type MaskSpec struct {
	File          string   `json:"file"`
	Callbacks     []string `json:"callbacks"`
	Registrations []string `json:"registrations"`
}

type Pin struct {
	AddedIn         string      `json:"added_in"`
	AddedInVerified bool        `json:"added_in_verified"`
	PinRef          string      `json:"pin_ref,omitempty"`
	PinRefVerified  bool        `json:"pin_ref_verified"`
	Evidence        []string    `json:"evidence"`
	History         *PinHistory `json:"history,omitempty"`
}

type Task struct {
	ID                string     `json:"id"`
	Kind              Kind       `json:"kind"`
	SQLName           string     `json:"sql_name"`
	Category          string     `json:"category"`
	Difficulty        Difficulty `json:"difficulty,omitempty"`
	Registration      []string   `json:"registration,omitempty"`
	Guard             string     `json:"guard,omitempty"`
	Mask              *MaskSpec  `json:"mask,omitempty"`
	Stats             *TaskStats `json:"stats,omitempty"`
	Tests             []TestCase `json:"tests,omitempty"`
	OracleUnavailable string     `json:"oracle_unavailable,omitempty"`

	Source     string   `json:"source,omitempty"`
	Semantics  string   `json:"semantics,omitempty"`
	Unverified []string `json:"unverified,omitempty"`

	Pin   *Pin   `json:"pin,omitempty"`
	Notes string `json:"notes,omitempty"`
}

type TaskStats struct {
	LOC  int      `json:"loc"`
	Deps []string `json:"deps"`
}

type Oracle struct {
	Driver        string `json:"driver"`
	SQLiteVersion string `json:"sqlite_version"`
	SourceID      string `json:"source_id"`
	Note          string `json:"note,omitempty"`
}

type Suite struct {
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	Engine        string  `json:"engine"`
	SourceVersion string  `json:"source_version"`
	Oracle        *Oracle `json:"oracle,omitempty"`
	Tasks         []Task  `json:"tasks"`
}

func LoadSuite(path string) (*Suite, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Suite
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return &s, nil
}

func LoadSuites(dir string) ([]*Suite, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var out []*Suite
	seen := map[string]string{}
	for _, p := range paths {
		s, err := LoadSuite(p)
		if err != nil {
			return nil, err
		}
		for _, t := range s.Tasks {
			if prev, ok := seen[t.ID]; ok {
				return nil, fmt.Errorf("task id %q in both %s and %s", t.ID, prev, s.Name)
			}
			seen[t.ID] = s.Name
		}
		out = append(out, s)
	}
	return out, nil
}

func (s *Suite) Validate() error {
	var errs []error
	if s.Name == "" {
		errs = append(errs, errors.New("suite has no name"))
	}
	ids := map[string]bool{}
	for i, t := range s.Tasks {
		where := fmt.Sprintf("task %d (%s)", i, t.ID)
		if t.ID == "" {
			errs = append(errs, fmt.Errorf("%s: empty id", where))
		}
		if ids[t.ID] {
			errs = append(errs, fmt.Errorf("%s: duplicate id", where))
		}
		ids[t.ID] = true
		if err := t.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
	}
	return errors.Join(errs...)
}

const (
	MinMaskedTests = 3
	MaxMaskedTests = 12
)

func (t *Task) Validate() error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if t.SQLName == "" {
		bad("empty sql_name")
	}
	for _, tc := range t.Tests {
		if strings.TrimSpace(tc.SQL) == "" {
			bad("test with empty sql")
		}
		if len(tc.Expect) > 0 && tc.ExpectError != "" {
			bad("test %q has both expect and expect_error", tc.SQL)
		}
		if len(tc.Expect) == 0 && tc.ExpectError == "" && t.OracleUnavailable == "" {
			bad("test %q has no expectation and no oracle_unavailable reason", tc.SQL)
		}
		for _, st := range tc.Setup {
			if strings.TrimSpace(st) == "" || strings.HasPrefix(strings.TrimSpace(st), ".") {
				bad("test %q: setup statement %q is empty or a dot-command (use limits)", tc.SQL, st)
			}
		}
		for name, v := range tc.Limits {
			if _, ok := LimitIDs[name]; !ok {
				bad("test %q: unknown limit %q", tc.SQL, name)
			}
			if v < 0 {
				bad("test %q: limit %s=%d is negative", tc.SQL, name, v)
			}
		}
	}
	switch t.Kind {
	case KindMasked:
		switch t.Difficulty {
		case Easy, Medium, Hard:
		default:
			bad("masked task needs difficulty easy|medium|hard, got %q", t.Difficulty)
		}
		if n := len(t.Tests); n < MinMaskedTests || n > MaxMaskedTests {
			bad("masked task needs %d-%d tests, has %d", MinMaskedTests, MaxMaskedTests, n)
		}
		if t.OracleUnavailable != "" {
			bad("masked task must have expected outputs")
		}
		errs = append(errs, t.validateMask(true)...)
		if t.Stats == nil {
			bad("masked task needs stats")
		} else if got := ClassifyDifficulty(CallbackStats{LOC: t.Stats.LOC, Deps: t.Stats.Deps}); got != t.Difficulty {
			bad("difficulty %s does not match rule on recorded stats (%s)", t.Difficulty, got)
		}
	case KindMissing:
		if t.Semantics == "" {
			bad("missing task needs semantics")
		}
		if t.Source == "" {
			bad("missing task needs source")
		}
	case KindContamination:
		errs = append(errs, t.validateMask(false)...)
		if t.Pin == nil {
			bad("contamination task needs pin")
		} else {
			if t.Pin.AddedIn == "" {
				bad("pin.added_in empty (write \"unknown\" if not known)")
			}
			if len(t.Pin.Evidence) == 0 {
				bad("pin needs evidence")
			}
			if (!t.Pin.AddedInVerified || !t.Pin.PinRefVerified) && len(t.Unverified) == 0 {
				bad("pin has unverified claims but task.unverified is empty")
			}
		}
		if len(t.Tests) == 0 {
			bad("contamination task needs tests")
		}
	default:
		bad("unknown kind %q", t.Kind)
	}
	return errors.Join(errs...)
}

func (t *Task) validateMask(needCallbacks bool) []error {
	var errs []error
	if t.Mask == nil {
		return []error{errors.New("needs mask")}
	}
	if t.Mask.File == "" || len(t.Mask.Registrations) == 0 {
		errs = append(errs, errors.New("mask needs file and registrations"))
	}
	if needCallbacks && len(t.Mask.Callbacks) == 0 {
		errs = append(errs, errors.New("mask needs callbacks"))
	}
	for _, r := range t.Mask.Registrations {
		if ReservedFunctions[r] {
			errs = append(errs, fmt.Errorf("%s is reserved by the harness and cannot be masked", r))
		}
	}
	if !slices.Contains(t.Mask.Registrations, t.SQLName) {
		errs = append(errs, fmt.Errorf("sql_name %s not in mask.registrations", t.SQLName))
	}
	return errs
}
