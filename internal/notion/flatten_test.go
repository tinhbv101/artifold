package notion

import (
	"encoding/json"
	"reflect"
	"testing"
)

func prop(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func checkFlatten(t *testing.T, cases []struct {
	name, in string
	want     any
}) {
	t.Helper()
	for _, tc := range cases {
		if got := Flatten(prop(t, tc.in)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Flatten = %#v, want %#v", tc.name, got, tc.want)
		}
	}
}

func TestFlattenTypes(t *testing.T) {
	checkFlatten(t, []struct {
		name, in string
		want     any
	}{
		{"title", `{"type":"title","title":[{"plain_text":"Hi"}]}`, "Hi"},
		{"rich_text", `{"type":"rich_text","rich_text":[{"plain_text":"text"}]}`, "text"},
		{"number", `{"type":"number","number":4.5}`, 4.5},
		{"checkbox", `{"type":"checkbox","checkbox":true}`, true},
		{"url", `{"type":"url","url":"https://example.test"}`, "https://example.test"},
		{"email", `{"type":"email","email":"a@example.test"}`, "a@example.test"},
		{"phone_number", `{"type":"phone_number","phone_number":"123"}`, "123"},
		{"select", `{"type":"select","select":{"name":"High"}}`, "High"},
		{"status", `{"type":"status","status":{"name":"Done"}}`, "Done"},
		{"multi_select", `{"type":"multi_select","multi_select":[{"name":"a"},{"name":"b"}]}`, []any{"a", "b"}},
		{"date range", `{"type":"date","date":{"start":"2026-01-01","end":"2026-01-02"}}`, map[string]any{"start": "2026-01-01", "end": "2026-01-02"}},
		{"people", `{"type":"people","people":[{"name":"Ann","person":{"email":"ann@example.test"}},{"id":"x"}]}`, []any{"Ann"}},
		{"relation", `{"type":"relation","relation":[{"id":"r1"},{"id":"r2"}]}`, []any{"r1", "r2"}},
		{"formula", `{"type":"formula","formula":{"type":"string","string":"s"}}`, "s"},
		{"formula bool", `{"type":"formula","formula":{"type":"boolean","boolean":false}}`, false},
		{"rollup", `{"type":"rollup","rollup":{"type":"number","number":7}}`, 7.0},
		{"files", `{"type":"files","files":[{"type":"file","file":{"url":"https://a.test/f"}},{"type":"external","external":{"url":"https://b.test/g"}}]}`, []any{"https://a.test/f", "https://b.test/g"}},
		{"created_time", `{"type":"created_time","created_time":"2026-01-01T00:00:00Z"}`, "2026-01-01T00:00:00Z"},
		{"last_edited_time", `{"type":"last_edited_time","last_edited_time":"2026-01-02T00:00:00Z"}`, "2026-01-02T00:00:00Z"},
		{"unique_id", `{"type":"unique_id","unique_id":{"prefix":"TASK","number":12}}`, "TASK-12"},
		{"unique_id no prefix", `{"type":"unique_id","unique_id":{"prefix":null,"number":3}}`, "3"},
		{"created_by", `{"type":"created_by","created_by":{"object":"user","name":"Ann"}}`, "Ann"},
		{"last_edited_by", `{"type":"last_edited_by","last_edited_by":{"object":"user","name":"Bob"}}`, "Bob"},
		{"other", `{"type":"button","button":{}}`, nil},
	})
}

func TestFlattenEdgeCases(t *testing.T) {
	checkFlatten(t, []struct {
		name, in string
		want     any
	}{
		{"rich text segments", `{"type":"rich_text","rich_text":[{"plain_text":"a "},{"plain_text":"b"}]}`, "a b"},
		{"empty rich text", `{"type":"rich_text","rich_text":[]}`, ""},
		{"null select", `{"type":"select","select":null}`, nil},
		{"null number", `{"type":"number","number":null}`, nil},
		{"date no end", `{"type":"date","date":{"start":"2026-01-01","end":null}}`, "2026-01-01"},
		{"null date", `{"type":"date","date":null}`, nil},
		{"formula date", `{"type":"formula","formula":{"type":"date","date":{"start":"2026-03-01"}}}`, "2026-03-01"},
		{"rollup array", `{"type":"rollup","rollup":{"type":"array","array":[{"type":"number","number":1},{"type":"number","number":2}]}}`, []any{1.0, 2.0}},
		{"unknown", `{"type":"mystery","mystery":1}`, nil},
		{"missing type", `{}`, nil},
		{"wrong shape", `{"type":"multi_select","multi_select":"x"}`, nil},
	})
}
