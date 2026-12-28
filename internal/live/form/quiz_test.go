package form

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func num(n float64) *float64 { return &n }

func TestMarkComparesAnAnswerWithTheKey(t *testing.T) {
	choice := Field{ID: "q", Type: "choice", Options: []string{"Đỏ", "Xanh, tím", "Vàng"}}
	multi := Field{ID: "q", Type: "multi", Options: choice.Options}
	number, text, long := Field{ID: "q", Type: "number"}, Field{ID: "q", Type: "text"}, Field{ID: "q", Type: "longtext"}
	pick := QuizItem{ID: "q", Type: "choice", Points: 3, Right: []string{"Đỏ"}}
	picks := QuizItem{ID: "q", Type: "multi", Points: 3, Right: []string{"Đỏ", "Xanh, tím"}}
	about := QuizItem{ID: "q", Type: "number", Points: 3, Number: num(3), Tolerance: 0.1}
	exact := QuizItem{ID: "q", Type: "number", Points: 3, Number: num(0.3)}
	words := QuizItem{ID: "q", Type: "text", Points: 3, Right: []string{"Hà  Nội", "Thăng Long"}}
	hand := QuizItem{ID: "q", Type: "longtext", Points: 3}
	stale := pick
	stale.options = []string{"Đỏ", "Đen"}
	for name, tc := range map[string]struct {
		item  QuizItem
		field Field
		given string
		want  int
	}{
		"right option":                   {pick, choice, `"Đỏ"`, 3},
		"wrong option":                   {pick, choice, `"Vàng"`, 0},
		"no option":                      {pick, choice, `null`, 0},
		"an option that is gone":         {pick, choice, `"Đen"`, -1},
		"all the right options":          {picks, multi, `["Xanh, tím","Đỏ"]`, 3},
		"one right option missing":       {picks, multi, `["Đỏ"]`, 0},
		"one option too many":            {picks, multi, `["Đỏ","Xanh, tím","Vàng"]`, 0},
		"a comma does not split options": {picks, multi, `["Đỏ","Vàng"]`, 0},
		"many, one that is gone":         {picks, multi, `["Đỏ","Đen"]`, -1},
		"number at the tolerance above":  {about, number, `3.1`, 3},
		"number at the tolerance below":  {about, number, `2.9`, 3},
		"number just outside":            {about, number, `3.1000001`, 0},
		"exact number":                   {exact, number, `0.3`, 3},
		"exact number written otherwise": {exact, number, `3e-1`, 3},
		"close is not exact":             {exact, number, `0.30000000000000004`, 0},
		"a huge number":                  {exact, number, `1e308`, 0},
		"text, case and spaces":          {words, text, `"  hà   NỘI "`, 3},
		"text, decomposed letters":       {words, text, "\"ha\u0300 no\u0323\u0302i\"", 3},
		"text, other spelling":           {words, text, `"thăng long"`, 3},
		"text, unseen characters":        {words, text, "\"H\u00e0\u200b N\u1ed9\u00adi\ufeff\"", 3},
		"text, wrong":                    {words, text, `"Ha Noi"`, 0},
		"text, empty":                    {words, text, `"  "`, 0},
		"long text waits":                {hand, long, `"bài làm"`, -1},
		"long text left empty":           {hand, long, `null`, 0},
		"stale key":                      {stale, choice, `"Đỏ"`, -1},
		"stale key, nothing answered":    {stale, choice, `null`, -1},
		"another type of question":       {pick, text, `"Đỏ"`, -1},
	} {
		got := -1
		if g := tc.item.mark(tc.field, raw(tc.given)); g != nil {
			got = *g
		}
		if got != tc.want {
			t.Errorf("%s = %d, want %d", name, got, tc.want)
		}
	}
}

func TestOutcomeNeverRoundsAndWaitsForEveryMark(t *testing.T) {
	marks := func(max int, got ...int) []Mark {
		var out []Mark
		for _, g := range got {
			m := Mark{Max: max}
			if g >= 0 {
				m.Got = &g
			}
			out = append(out, m)
		}
		return out
	}
	for name, tc := range map[string]struct {
		marks  []Mark
		pass   int
		status string
		score  int
	}{
		"two of three is under 67 percent": {marks(1, 1, 1, 0), 67, ResultFailed, 2},
		"two of three is over 66 percent":  {marks(1, 1, 1, 0), 66, ResultPassed, 2},
		"all of it":                        {marks(2, 2, 2), 100, ResultPassed, 4},
		"one mark is missing":              {marks(1, 1, 1, -1), 10, ResultPending, 2},
		"nothing was asked":                {nil, 1, ResultFailed, 0},
	} {
		if status, score, _ := outcome(tc.marks, tc.pass); status != tc.status || score != tc.score {
			t.Errorf("%s = %s %d", name, status, score)
		}
	}
}

func TestOnlyAskedQuestionsOfTheKeyCount(t *testing.T) {
	fields := []Field{{ID: "a", Type: "text"}, {ID: "b", Type: "text"}, {ID: "c", Type: "text"}}
	q := Quiz{Items: []QuizItem{{ID: "a", Type: "text", Points: 1, Right: []string{"x"}}, {ID: "b", Type: "text", Points: 5, Right: []string{"x"}}}}
	marks := q.grade(fields, givenAnswers([]Field{fields[0], fields[2]}, map[string]json.RawMessage{"a": raw(`"x"`), "b": raw(`"x"`)}), nil)
	if len(marks) != 1 || marks[0].ID != "a" || marks[0].Max != 1 || *marks[0].Got != 1 {
		t.Errorf("marks = %+v", marks)
	}
}

func TestMarkingAgainKeepsMarksGivenByHand(t *testing.T) {
	long, pick := Field{ID: "l", Type: "longtext"}, Field{ID: "c", Type: "choice", Options: []string{"A"}}
	three, one := 3, 1
	old := []Mark{{ID: "l", Max: 5, Got: &three, Hand: true, Typed: &three}, {ID: "c", Max: 1, Got: &one}}
	given := map[string]json.RawMessage{"l": raw(`"bài"`), "c": raw(`"đã xoá"`)}
	q := func(points int) Quiz {
		return Quiz{Items: []QuizItem{{ID: "l", Type: "longtext", Points: points}, {ID: "c", Type: "choice", Points: 4, Right: []string{"A"}}}}
	}
	got := q(4).grade([]Field{long, pick}, given, old)
	if got[0].Got == nil || *got[0].Got != 3 || !got[0].Hand || got[1].Got == nil || *got[1].Got != 4 || got[1].Hand {
		t.Errorf("marks = %+v", got)
	}
	less := q(2).grade([]Field{long, pick}, given, old)
	if less[0].Got == nil || *less[0].Got != 2 || !less[0].Hand {
		t.Errorf("3 points on a question that gives 2: %+v", less[0])
	}
	if back := q(5).grade([]Field{long, pick}, given, less); back[0].Got == nil || *back[0].Got != 3 {
		t.Errorf("the 3 points did not come back: %+v", back[0])
	}
}

func TestCleanQuizRefusesAKeyThatCannotMark(t *testing.T) {
	fields := []Field{{ID: "c", Type: "choice", Options: []string{"A", "B"}}, {ID: "m", Type: "multi", Options: []string{"A", "B"}},
		{ID: "n", Type: "number"}, {ID: "t", Type: "text"}, {ID: "l", Type: "longtext"}, {ID: "d", Type: "date"}}
	good := Quiz{On: true, Pass: 80, Reveal: RevealPass, Items: []QuizItem{{ID: "c", Points: 1, Right: []string{"A"}}, {ID: "m", Points: 2, Right: []string{"B", "A"}},
		{ID: "n", Points: 1, Number: num(2)}, {ID: "t", Points: 1, Right: []string{" x ", "X", ""}}, {ID: "l", Points: 9}}}
	out, err := good.clean(fields)
	if err != nil {
		t.Fatal(err)
	}
	if out.Items[3].Right[0] != "x" || len(out.Items[3].Right) != 1 || out.Items[0].Type != "choice" {
		t.Errorf("items = %+v", out.Items)
	}
	with := func(change func(*Quiz)) Quiz {
		q := good
		q.Items = append([]QuizItem(nil), good.Items...)
		change(&q)
		return q
	}
	for name, q := range map[string]Quiz{
		"no question":         with(func(q *Quiz) { q.Items = nil }),
		"pass over 100":       with(func(q *Quiz) { q.Pass = 101 }),
		"pass of 0":           with(func(q *Quiz) { q.Pass = 0 }),
		"negative tries":      with(func(q *Quiz) { q.Tries = -1 }),
		"unknown reveal":      with(func(q *Quiz) { q.Reveal = "key" }),
		"answers, no limit":   with(func(q *Quiz) { q.Reveal = RevealAnswers }),
		"no points":           with(func(q *Quiz) { q.Items[0].Points = 0 }),
		"two for one choice":  with(func(q *Quiz) { q.Items[0].Right = []string{"A", "B"} }),
		"an option not there": with(func(q *Quiz) { q.Items[0].Right = []string{"C"} }),
		"no option of many":   with(func(q *Quiz) { q.Items[1].Right = nil }),
		"no number":           with(func(q *Quiz) { q.Items[2].Number = nil }),
		"negative tolerance":  with(func(q *Quiz) { q.Items[2].Tolerance = -1 }),
		"no spelling":         with(func(q *Quiz) { q.Items[3].Right = []string{"  "} }),
		"a date":              with(func(q *Quiz) { q.Items[4].ID = "d" }),
		"a question gone":     with(func(q *Quiz) { q.Items[4].ID = "z" }),
		"a question twice":    with(func(q *Quiz) { q.Items[4].ID = "t" }),
		"long spelling":       with(func(q *Quiz) { q.Items[3].Right = []string{strings.Repeat("a", MaxOptionRunes+1)} }),
	} {
		if _, err := q.clean(fields); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestRenamesThatAreNotClearAreDropped(t *testing.T) {
	was := []string{"A", "B", "C"}
	for name, tc := range map[string]struct {
		names [][2]string
		now   []string
		want  [][2]string
	}{
		"one":                      {[][2]string{{"A", "X"}}, []string{"X", "B", "C"}, [][2]string{{"A", "X"}}},
		"in two steps":             {[][2]string{{"A", "X"}, {"X", "Y"}}, []string{"Y", "B", "C"}, [][2]string{{"A", "Y"}}},
		"there and back":           {[][2]string{{"A", "X"}, {"X", "A"}}, was, nil},
		"two become one":           {[][2]string{{"A", "X"}, {"B", "X"}}, []string{"X", "C"}, nil},
		"one becomes two":          {[][2]string{{"A", "X"}, {"A", "Y"}}, []string{"X", "Y", "B", "C"}, nil},
		"two that swap":            {[][2]string{{"A", "B"}, {"B", "A"}}, was, nil},
		"one takes another's":      {[][2]string{{"A", "B"}, {"B", "X"}}, []string{"B", "X", "C"}, nil},
		"to a name that is absent": {[][2]string{{"A", "X"}}, []string{"B", "C"}, nil},
	} {
		if got := renames(tc.names, was, tc.now); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", name, got, tc.want)
		}
	}
}
