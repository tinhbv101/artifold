package live

import (
	"encoding/json"
	"testing"
)

func TestHelloAndBatchCarryServerTime(t *testing.T) {
	e := newHTTPEnv(t)
	want := e.clock.now().UnixMilli()
	c, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	pub := e.pubTokFor(t)
	pc, _ := e.stream(t, pub, 0)
	status, body := e.post(t, e.liveTok(e.page.ID, e.owner.ID), "ops", `{"ops":[{"op":"set","coll":"elements","id":"a","data":{"type":"shape","x":1,"y":2}}]}`)
	if status != 200 {
		t.Fatalf("ops = %d %s", status, body)
	}
	for name, conn := range map[string]*sseConn{"member": c, "public": pc} {
		var b struct{ Now int64 }
		must(t, json.Unmarshal(conn.next(t, "batch"), &b))
		if b.Now != want {
			t.Errorf("%s batch now = %d, want %d", name, b.Now, want)
		}
	}
	for name, tok := range map[string]string{"member": e.memberTok(e.page.ID, e.owner.ID), "public": pub} {
		status, conn := e.openStream(t, tok, 0)
		if status != 200 {
			t.Fatalf("%s stream = %d", name, status)
		}
		var hello struct{ Now int64 }
		must(t, json.Unmarshal(conn.next(t, "hello"), &hello))
		if hello.Now != want {
			t.Errorf("%s hello now = %d, want %d", name, hello.Now, want)
		}
	}
}

func (e *httpEnv) pubTokFor(t *testing.T) string {
	t.Helper()
	_, err := e.ps.EnablePublicLink(t.Context(), e.owner, e.page.ID)
	must(t, err)
	return e.pubTok()
}
