package goals

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// MaxNumber is the largest number, either side of zero, that a goal counts with.
const MaxNumber = 1e15

const decimals = 1e4

var (
	numberForm = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	grouped    = regexp.MustCompile(`^[+-]?[1-9]\d{0,2}(,\d{3})+(\.\d+)?$`)
	swapMarks  = strings.NewReplacer(".", ",", ",", ".")
	dropGroups = strings.NewReplacer(",", "")
)

func usable(v *float64) *float64 {
	if v == nil || !(math.Abs(*v) <= MaxNumber) {
		return nil
	}
	n := math.Round(*v*decimals)/decimals + 0
	return &n
}

func badNumber() error {
	return i18n.Wrap(pages.ErrInvalid, "số phải viết dạng 1.234,5 và không lớn hơn một triệu tỷ")
}

// ParseNumber reads a number typed the way Number writes it for lang, or plainly with a point for decimals, and rounds it the way
// goals keep numbers.
func ParseNumber(lang, s string) (float64, error) {
	s = strings.TrimSpace(s)
	if i18n.Normalize(lang) != i18n.EN && (strings.Contains(s, ",") || grouped.MatchString(swapMarks.Replace(s))) {
		s = swapMarks.Replace(s)
	}
	if grouped.MatchString(s) {
		s = dropGroups.Replace(s)
	}
	v, err := strconv.ParseFloat(s, 64)
	n := usable(&v)
	if err != nil || n == nil || !numberForm.MatchString(s) {
		return 0, badNumber()
	}
	return *n, nil
}

// Number writes a number of a goal for a reader of lang.
func Number(lang string, v float64) string {
	s := strconv.FormatFloat(v, 'f', 4, 64)
	s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	whole, part, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	thousands, point := ".", ","
	if i18n.Normalize(lang) == i18n.EN {
		thousands, point = ",", "."
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousands + whole[i:]
	}
	if part != "" {
		whole += point + part
	}
	if v < 0 {
		return "-" + whole
	}
	return whole
}

func share(start, target float64, value *float64) float64 {
	if value == nil {
		return 0
	}
	return min(max((*value-start)/(target-start), 0), 1)
}

// Percent writes a share between 0 and 1 as whole percents. Only what is complete is 100.
func Percent(share float64) int {
	n := int(math.Round(share * 100))
	if share < 1 {
		return min(n, 99)
	}
	return n
}

func progress(results []Result) (percent *int, leftOut int) {
	sum, n := 0.0, 0
	for _, r := range results {
		if r.Bound && r.Value == nil {
			leftOut++
			continue
		}
		sum += share(r.Start, r.Target, r.Value)
		n++
	}
	if n == 0 {
		return nil, leftOut
	}
	p := Percent(sum / float64(n))
	return &p, leftOut
}
