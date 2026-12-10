package design

import (
	"encoding/json"
	"testing"

	"teampages/internal/live"
)

func TestText(t *testing.T) {
	r := func(coll, id, data string) live.Record {
		return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	recs := []live.Record{
		r("meta", "design", `{"title":"Landing","order":["a1","a2"]}`),
		r("artboards", "a1", `{"name":"Home","x":0,"y":0,"w":100,"h":100}`),
		r("artboards", "a2", `{"name":"Old","x":0,"y":0,"w":100,"h":100,"gone":1}`),
		r("html", "a1", `{"html":"<h1>Xin &amp; chào</h1><script>var secret = 1</script>"}`),
		r("html", "a2", `{"html":"<p>gone board</p>"}`),
		r("comments", "c1", `{"board":"a1","text":"Tighten the hero","at":1}`),
		r("comments", "c2", `{"board":"a1","parent":"c1","text":"Done","at":2}`),
		r("comments", "c3", `{"board":"a1","text":"removed","gone":1,"at":3}`),
	}
	want := "Landing Home Xin & chào Tighten the hero Done"
	if got := Text(recs); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if Kind.Text == nil {
		t.Error("Kind.Text is not set")
	}
}
