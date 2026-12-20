package patterns

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type fixtureFile struct {
	Patterns map[string]patternCase `json:"patterns"`
}

type patternCase struct {
	Bars     []map[string]any `json:"bars"`
	Expected *Result          `json:"expected"`
	Tag      string           `json:"tag"`
}

func loadParity(t *testing.T) fixtureFile {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "python_parity.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var payload fixtureFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return payload
}

func barsFromMaps(rows []map[string]any) []Bar {
	out := make([]Bar, 0, len(rows))
	for _, row := range rows {
		out = append(out, Bar{
			Open:  asFloat(row["open"]),
			High:  asFloat(row["high"]),
			Low:   asFloat(row["low"]),
			Close: asFloat(row["close"]),
		})
	}
	return out
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return math.NaN()
	}
}

func TestParityAgainstPythonFixtures(t *testing.T) {
	payload := loadParity(t)
	if len(payload.Patterns) == 0 {
		t.Fatal("no pattern fixtures")
	}
	for name, cse := range payload.Patterns {
		name, cse := name, cse
		t.Run(name, func(t *testing.T) {
			got := Detect(barsFromMaps(cse.Bars))
			if cse.Expected == nil {
				if got != nil {
					t.Fatalf("expected nil, got %+v", got)
				}
				if FormatTag(got) != cse.Tag {
					t.Fatalf("tag %q != %q", FormatTag(got), cse.Tag)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected %+v, got nil", cse.Expected)
			}
			if got.Name != cse.Expected.Name {
				t.Fatalf("name %q != %q", got.Name, cse.Expected.Name)
			}
			if got.Bias != cse.Expected.Bias {
				t.Fatalf("bias %q != %q", got.Bias, cse.Expected.Bias)
			}
			if got.LabelTH != cse.Expected.LabelTH {
				t.Fatalf("label %q != %q", got.LabelTH, cse.Expected.LabelTH)
			}
			if math.Abs(got.Confidence-cse.Expected.Confidence) > 0.001 {
				t.Fatalf("confidence %v != %v", got.Confidence, cse.Expected.Confidence)
			}
			if FormatTag(got) != cse.Tag {
				t.Fatalf("tag %q != %q", FormatTag(got), cse.Tag)
			}
		})
	}
}

func TestFailOpenOnBadInput(t *testing.T) {
	cases := [][]Bar{
		nil,
		{},
		make([]Bar, 10),
		func() []Bar {
			bars := make([]Bar, 40)
			for i := range bars {
				bars[i] = Bar{Open: 1, High: math.NaN(), Low: 0.9, Close: 1}
			}
			return bars
		}(),
		func() []Bar {
			bars := make([]Bar, 40)
			for i := range bars {
				bars[i] = Bar{Open: 1, High: 0.5, Low: 0.9, Close: 1}
			}
			return bars
		}(),
	}
	for i, bars := range cases {
		if Detect(bars) != nil {
			t.Fatalf("case %d: expected nil", i)
		}
	}
	if FormatTag(nil) != "" {
		t.Fatal("nil tag should be empty")
	}
	if FormatTag(&Result{}) != "" {
		t.Fatal("empty result tag should be empty")
	}
}

func TestFormatTag(t *testing.T) {
	got := FormatTag(&Result{LabelTH: "หัวไหล่", Bias: "BEAR"})
	if got != "แพทเทิร์น: หัวไหล่ (BEAR)" {
		t.Fatalf("got %q", got)
	}
}

func TestDetectDoesNotMutateInput(t *testing.T) {
	payload := loadParity(t)
	bars := barsFromMaps(payload.Patterns["head_shoulders"].Bars)
	before := append([]Bar(nil), bars...)
	_ = Detect(bars)
	for i := range bars {
		if bars[i] != before[i] {
			t.Fatalf("bar %d mutated", i)
		}
	}
}
