package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestStampCommentReactions(t *testing.T) {
	now := time.Unix(1766000000, 0)
	an, bi := Author{ID: 3, Name: "An"}, Author{ID: 4, Name: "Bình"}
	old := map[string]json.RawMessage{"text": json.RawMessage(`"Hi"`), "by": json.RawMessage(`"An"`), "uid": json.RawMessage(`3`), "at": json.RawMessage(`1`),
		"re": json.RawMessage(`{"👍":[3]}`)}
	with := func(re string) map[string]json.RawMessage {
		m := map[string]json.RawMessage{}
		for k, v := range old {
			m[k] = v
		}
		m["re"] = json.RawMessage(re)
		return m
	}
	got, err := StampComment(bi, old, with(`{"👍":[4],"🎉":[4,3]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	if string(got["re"]) != `{"🎉":[4],"👍":[3,4]}` {
		t.Errorf("another member reacting = %s", got["re"])
	}
	got, err = StampComment(an, old, with(`{}`), now)
	if err != nil || got["re"] != nil {
		t.Errorf("toggle off own = %s %v", got["re"], err)
	}
	if _, err := StampComment(bi, old, with(`{"💩":[4]}`), now); err == nil {
		t.Error("emoji outside the set allowed")
	}
	got, err = StampComment(an, nil, with(`{"👍":[9]}`), now)
	if err != nil || got["re"] != nil {
		t.Errorf("reactions on a new comment = %s %v", got["re"], err)
	}
	if _, err := StampComment(Author{Guest: true}, old, with(`{"👍":[3,0]}`), now); err == nil {
		t.Error("guest reacted")
	}
}

func TestValidReactions(t *testing.T) {
	for raw, ok := range map[string]bool{`{"👍":[3,4]}`: true, `{}`: true, `{"x":[3]}`: false, `{"👍":[3,3]}`: false, `{"👍":[]}`: false, `{"👍":[-1]}`: false, `[]`: false} {
		if err := ValidReactions(json.RawMessage(raw)); (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok %v", raw, err, ok)
		}
	}
}

func TestBoardCommentReactionsStored(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	must(t, func() error {
		_, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, []Op{commentOp("set", "c1", `{"x":0.5,"y":0.5,"text":"Xem lại"}`)})
		return err
	}())
	_, err := e.srv.Write(ctx, e.owner.ID, e.page.ID, []Op{commentOp("patch", "c1", `{"re":{"❤️":[1,2,3]}}`)})
	must(t, err)
	if c := boardRecord(t, e, "comments", "c1"); string(c["re"]) != `{"❤️":[`+itoa64(e.owner.ID)+`]}` {
		t.Errorf("stored reactions = %s", c["re"])
	}
}
