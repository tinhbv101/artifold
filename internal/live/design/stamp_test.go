package design

import (
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/live"
)

func TestStampComments(t *testing.T) {
	now := time.Unix(1765000000, 0)
	an := live.Author{ID: 3, Name: "An"}
	binh := live.Author{ID: 4, Name: "Bình"}
	sys := live.Author{}
	op := func(kind string) live.Op { return live.Op{Op: kind, Coll: "comments", ID: "c1"} }
	str := func(m map[string]json.RawMessage, k string) string { return string(m[k]) }

	// Create: client values replaced by the writer and server time.
	got, err := Stamp(an, op("set"), nil, obj(t, `{"board":"a1","x":0,"y":0,"text":"Hi","by":"Giả","uid":99,"at":5}`), now)
	if err != nil {
		t.Fatal(err)
	}
	if str(got, "by") != `"An"` || str(got, "uid") != "3" || str(got, "at") != "1765000000" || str(got, "text") != `"Hi"` {
		t.Fatalf("created = %v", got)
	}
	old := got

	// Other collections pass through untouched, even with author fields.
	art := obj(t, `{"name":"A","by":"x"}`)
	if m, err := Stamp(binh, live.Op{Op: "patch", Coll: "artboards", ID: "a1"}, art, art, now); err != nil || str(m, "by") != `"x"` {
		t.Fatalf("artboard = %v, %v", m, err)
	}
	// Artboards are soft-deleted; only the system hard-deletes them.
	if _, err := Stamp(binh, live.Op{Op: "delete", Coll: "artboards", ID: "a1"}, art, nil, now); err == nil {
		t.Fatal("user hard delete of an artboard allowed")
	}
	if _, err := Stamp(sys, live.Op{Op: "delete", Coll: "artboards", ID: "a1"}, art, nil, now); err != nil {
		t.Fatalf("system artboard delete: %v", err)
	}
	if _, err := Stamp(binh, live.Op{Op: "delete", Coll: "html", ID: "a1"}, art, nil, now); err != nil {
		t.Fatalf("html delete is Check's call: %v", err)
	}

	merge := func(fields string) map[string]json.RawMessage {
		m := map[string]json.RawMessage{}
		for k, v := range old {
			m[k] = v
		}
		for k, v := range obj(t, fields) {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name   string
		a      live.Author
		fields string
		ok     bool
	}{
		{"author edits text", an, `{"text":"Sửa"}`, true},
		{"other edits text", binh, `{"text":"Sửa"}`, false},
		{"system edits text", sys, `{"text":"Sửa"}`, true},
		{"other resolves", binh, `{"resolved":1}`, true},
		{"other re-sends same text", binh, `{"text":"Hi","resolved":1}`, true},
		{"other soft-deletes", binh, `{"gone":1}`, false},
		{"author soft-deletes", an, `{"gone":1}`, true},
		{"other moves pin", binh, `{"x":0.5}`, false},
		// A thread's board and parent are fixed at creation, for everyone.
		{"author moves board", an, `{"board":"a9"}`, false},
		{"system moves board", sys, `{"board":"a9"}`, false},
		{"author adds parent", an, `{"parent":"c0"}`, false},
		{"author re-sends same board", an, `{"board":"a1","text":"x"}`, true},
	}
	for _, c := range cases {
		m, err := Stamp(c.a, op("patch"), old, merge(c.fields), now.Add(time.Hour))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
			continue
		}
		if err == nil && (str(m, "by") != `"An"` || str(m, "uid") != "3" || str(m, "at") != "1765000000") {
			t.Errorf("%s: author fields changed: %v", c.name, m)
		}
	}

	// Author fields cannot be forged or cleared by a patch, even by the author.
	forged := merge(`{"by":"Khác","uid":4,"at":1}`)
	delete(forged, "at")
	if m, err := Stamp(an, op("patch"), old, forged, now); err != nil || str(m, "by") != `"An"` || str(m, "uid") != "3" || str(m, "at") != "1765000000" {
		t.Fatalf("forged = %v, %v", m, err)
	}
	// A set over an existing comment is an edit, not a create.
	if m, err := Stamp(an, op("set"), old, obj(t, `{"board":"a1","x":0,"y":0,"text":"Mới"}`), now.Add(time.Hour)); err != nil || str(m, "at") != "1765000000" {
		t.Fatalf("set over = %v, %v", m, err)
	}
	// Comments are soft-deleted; only the system hard-deletes them.
	if _, err := Stamp(an, op("delete"), old, nil, now); err == nil {
		t.Fatal("author hard delete allowed")
	}
	if _, err := Stamp(sys, op("delete"), old, nil, now); err != nil {
		t.Fatalf("system delete: %v", err)
	}
}
