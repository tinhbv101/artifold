package live

import (
	"encoding/json"
	"strings"
	"testing"
)

type viewMsg struct {
	Client string
	Cursor *cursor
	View   *struct {
		X, Y, Z          float64
		Artboard, Follow string
	}
	Selection []string
}

func TestPresenceViewTypedAndForwarded(t *testing.T) {
	e := newHTTPEnv(t)
	owner, oh := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	body := `{"client":"` + eh.Me.Client + `","view":{"x":-12.5,"y":40,"z":1.5,"artboard":"a1","follow":"` + oh.Me.Client + `","evil":"<script>"}}`
	if status, _ := e.post(t, eh.LiveToken, "presence", body); status != 204 {
		t.Fatalf("view presence = %d", status)
	}
	raw := owner.next(t, "presence")
	var p viewMsg
	must(t, json.Unmarshal(raw, &p))
	if p.View == nil || p.View.X != -12.5 || p.View.Y != 40 || p.View.Z != 1.5 || p.View.Artboard != "a1" || p.View.Follow != oh.Me.Client || strings.Contains(string(raw), "script") {
		t.Errorf("view presence = %s", raw)
	}
}

func TestPresenceViewBounds(t *testing.T) {
	e := newHTTPEnv(t)
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	for _, v := range []string{
		`{"x":0,"y":0,"z":0}`,
		`{"x":0,"y":0,"z":11}`,
		`{"x":2e6,"y":0,"z":1}`,
		`{"x":0,"y":-2e6,"z":1}`,
		`{"x":0,"y":0,"z":1,"artboard":"bad id!"}`,
		`{"x":0,"y":0,"z":1,"follow":"zz"}`,
		`{"x":0,"y":0,"z":1,"follow":"` + strings.Repeat("a", 17) + `"}`,
	} {
		if status, _ := e.post(t, eh.LiveToken, "presence", `{"client":"`+eh.Me.Client+`","view":`+v+`}`); status != 400 {
			t.Errorf("view %s = %d, want 400", v, status)
		}
	}
}

func TestViewerPresenceForwardsViewOnly(t *testing.T) {
	e := newHTTPEnv(t)
	owner, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	body := `{"client":"` + vh.Me.Client + `","cursor":{"x":9,"y":9},"selection":["a"],"view":{"x":1,"y":2,"z":0.5}}`
	if status, _ := e.post(t, vh.LiveToken, "presence", body); status != 204 {
		t.Fatalf("viewer view = %d", status)
	}
	raw := owner.next(t, "presence")
	var p viewMsg
	must(t, json.Unmarshal(raw, &p))
	if p.Client != vh.Me.Client || p.Cursor != nil || len(p.Selection) != 0 || p.View == nil || p.View.Z != 0.5 {
		t.Errorf("viewer view presence = %s", raw)
	}
}
