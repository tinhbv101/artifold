package goals

import (
	"math"
	"testing"
	"time"
)

func num(v float64) *float64 { return &v }

func TestProgressOfOneResult(t *testing.T) {
	for _, c := range []struct {
		name          string
		start, target float64
		value         *float64
		want          int
	}{
		{"half way", 0, 10, num(5), 50},
		{"a target below the start", 100, 20, num(60), 50},
		{"below the start of a falling target", 100, 20, num(120), 0},
		{"beyond the target", 0, 10, num(30), 100},
		{"wrong way", 0, 10, num(-5), 0},
		{"negative numbers", -10, -20, num(-15), 50},
		{"nothing typed yet", 5, 10, nil, 0},
		{"almost there is not there", 0, 1000, num(999.9), 99},
		{"no float noise", 0, 100, num(29), 29},
		{"exactly there", 0, 0.3, num(0.3), 100},
		{"very large", -MaxNumber, MaxNumber, num(0), 50},
		{"very close together", 1, 1.0001, num(MaxNumber), 100},
		{"a third", 0, 3, num(1), 33},
	} {
		if got := Percent(share(c.start, c.target, c.value)); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestProgressOfAGoalIsTheMeanOfWhatHasANumber(t *testing.T) {
	typed := func(v *float64) Result { return Result{Start: 0, Target: 10, Value: v} }
	lost := Result{Target: 10, Bound: true, State: Stopped}
	for _, c := range []struct {
		name    string
		results []Result
		want    *int
		left    int
	}{
		{"mean", []Result{typed(num(10)), typed(num(5))}, ptr(75), 0},
		{"not yet typed counts as nothing done", []Result{typed(num(10)), typed(nil)}, ptr(50), 0},
		{"a stopped number is left out", []Result{typed(num(5)), lost}, ptr(50), 1},
		{"only stopped numbers", []Result{lost}, nil, 1},
		{"rounded once", []Result{typed(num(3.333)), typed(num(3.333)), typed(num(3.334))}, ptr(33), 0},
		{"one short of all", []Result{typed(num(10)), typed(num(9.99))}, ptr(99), 0},
		{"none", nil, nil, 0},
	} {
		got, left := progress(c.results)
		if left != c.left || (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s = %v left out %d", c.name, got, left)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestNumbersAreReadAndWrittenOneWay(t *testing.T) {
	for in, want := range map[string]float64{"12.5": 12.5, "-3": -3, " 1e3 ": 1000, "0.12345": 0.1235, "-0": 0, ".5": 0.5} {
		for _, lang := range []string{"vi", "en"} {
			if got, err := ParseNumber(lang, in); err != nil || got != want || math.Signbit(got) != (want < 0) {
				t.Errorf("%s %q = %v %v, want %v", lang, in, got, err, want)
			}
		}
	}
	for _, in := range []string{"", "x", "NaN", "Inf", "0x10", "1_000", "1e16", "-1e300", "1e999", "1,5,", "1.2.3", "1.2345.678", "1,2345,678", ",", "1 000"} {
		for _, lang := range []string{"vi", "en"} {
			if got, err := ParseNumber(lang, in); err == nil {
				t.Errorf("%s %q is taken as %v", lang, in, got)
			}
		}
	}
	for _, c := range []struct {
		v      float64
		vi, en string
	}{{0, "0", "0"}, {1234567.5, "1.234.567,5", "1,234,567.5"}, {-1000, "-1.000", "-1,000"}, {0.1 + 0.2, "0,3", "0.3"}, {999, "999", "999"}, {MaxNumber, "1.000.000.000.000.000", "1,000,000,000,000,000"}} {
		if vi, en := Number("vi", c.v), Number("en", c.v); vi != c.vi || en != c.en {
			t.Errorf("%v = %q %q", c.v, vi, en)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 2 * MaxNumber} {
		if usable(&v) != nil {
			t.Errorf("%v is usable", v)
		}
	}
	if usable(nil) != nil || *usable(num(0.1 + 0.2)) != 0.3 {
		t.Error("a usable number is not rounded")
	}
}

func TestQuarters(t *testing.T) {
	ict := time.FixedZone("ICT", 7*3600)
	at := time.Date(2026, 12, 31, 17, 5, 0, 0, time.UTC)
	if a, b := quarterOf(at), quarterOf(at.In(ict)); a != "2026-Q4" || b != "2027-Q1" {
		t.Errorf("five past midnight = %s in UTC, %s at +07", a, b)
	}
	for q, want := range map[string][2]string{"2026-Q4": {"2026-10-01", "2026-12-31"}, "2028-Q1": {"2028-01-01", "2028-03-31"}, "2027-Q2": {"2027-04-01", "2027-06-30"}, "2027-Q3": {"2027-07-01", "2027-09-30"}} {
		first, last, ok := Days(q)
		if !ok || first != want[0] || last != want[1] {
			t.Errorf("%s = %s %s %v", q, first, last, ok)
		}
	}
	for _, q := range []string{"", "2026", "2026-Q5", "2026-Q0", "26-Q1", "2026-q1", "1999-Q1", "2101-Q1", "2026-Q1 "} {
		if _, _, ok := Days(q); ok {
			t.Errorf("%q is a quarter", q)
		}
	}
	if a, b := Shift("2026-Q4", 1), Shift("2027-Q1", -1); a != "2027-Q1" || b != "2026-Q4" || Shift("2026-Q2", 6) != "2027-Q4" {
		t.Errorf("neighbours = %s %s", a, b)
	}
}

func TestANumberIsReadTheWayItIsShown(t *testing.T) {
	for _, c := range []struct {
		lang, in string
		want     float64
	}{{"vi", "3.500", 3500}, {"vi", "1.234.567,5", 1234567.5}, {"vi", "12,5", 12.5}, {"vi", "-1.000", -1000}, {"vi", "0.125", 0.125},
		{"en", "3,500", 3500}, {"en", "3.500", 3.5}, {"en", "1,234,567.5", 1234567.5}} {
		if got, err := ParseNumber(c.lang, c.in); err != nil || got != c.want {
			t.Errorf("%s %q = %v %v, want %v", c.lang, c.in, got, err, c.want)
		}
	}
	if got, err := ParseNumber("en", "1,5"); err == nil {
		t.Errorf("en 1,5 is taken as %v", got)
	}
	for _, v := range []float64{0, 3.125, 0.125, -3.125, 3125, 1234567.5, -1000, MaxNumber, 0.0001, 12.5} {
		for _, lang := range []string{"vi", "en"} {
			if got, err := ParseNumber(lang, Number(lang, v)); err != nil || got != v {
				t.Errorf("%s: %v is shown as %q and read as %v %v", lang, v, Number(lang, v), got, err)
			}
		}
	}
}
