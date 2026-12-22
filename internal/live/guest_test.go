package live

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func (e *httpEnv) pubTok() string {
	gen, _ := e.ps.PublicLinkGen(context.Background(), e.page.ID)
	return content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(15 * time.Minute), Public: true, LinkGen: gen, Shell: true})
}

func (e *httpEnv) guest(t *testing.T, method, tok, ip, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.url+"/t/"+tok+"/_live/guest-comments", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Forwarded-For", ip)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

type guestList struct {
	Comments []struct {
		ID   string
		Data map[string]json.RawMessage
	}
}

func guestEnv(t *testing.T) *httpEnv {
	t.Helper()
	e := newHTTPEnv(t)
	e.srv.Register(Board)
	ctx := context.Background()
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	return e
}

func TestGuestLiveCommentsGate(t *testing.T) {
	e := guestEnv(t)
	ctx := context.Background()
	root := `{"name":"An","text":"xin chào","x":10,"y":20}`
	if status, _ := e.guest(t, "POST", e.pubTok(), "198.51.100.1", root); status != http.StatusForbidden {
		t.Errorf("guests off = %d", status)
	}
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	render := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Render: true, RenderFor: e.owner.ID})
	for name, tok := range map[string]string{"member": e.memberTok(e.page.ID, e.viewer.ID), "live": e.liveTok(e.page.ID, e.editor.ID), "render": render, "junk": "x.y"} {
		if status, _ := e.guest(t, "POST", tok, "198.51.100.1", root); status != http.StatusForbidden {
			t.Errorf("%s token = %d", name, status)
		}
		if status, _ := e.guest(t, "GET", tok, "198.51.100.1", ""); status != http.StatusForbidden {
			t.Errorf("%s token list = %d", name, status)
		}
	}
	for _, bad := range []string{
		`{"name":"","text":"x","x":1,"y":1}`,
		`{"name":"` + strings.Repeat("n", 51) + `","text":"x","x":1,"y":1}`,
		`{"name":"An","text":"` + strings.Repeat("t", 1001) + `","x":1,"y":1}`,
		`{"name":"An","text":"x"}`,
	} {
		if status, body := e.guest(t, "POST", e.pubTok(), "198.51.100.1", bad); status != http.StatusBadRequest {
			t.Errorf("%.40s = %d %s", bad, status, body)
		}
	}

	pub := e.pubTok()
	ps, _ := e.stream(t, pub, 0)
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true, ExpiresAt: e.clock.now().Add(time.Minute)}))
	ps.waitClosed(t)
	e.clock.add(time.Minute)
	if status, _ := e.guest(t, "POST", e.pubTok(), "198.51.100.2", root); status != http.StatusForbidden {
		t.Errorf("expired link post = %d", status)
	}
	if status, _ := e.guest(t, "GET", e.pubTok(), "198.51.100.2", ""); status != http.StatusForbidden {
		t.Errorf("expired link list = %d", status)
	}
	if status, _ := e.openStream(t, e.pubTok(), 0); status != http.StatusForbidden {
		t.Errorf("expired link stream = %d", status)
	}
}

func TestGuestLiveComments(t *testing.T) {
	e := guestEnv(t)
	ctx := context.Background()
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	var notified []string
	e.srv.OnGuestComment(func(pageID, thread string) { notified = append(notified, pageID+"/"+thread) })

	m, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	status, body := e.guest(t, "POST", e.pubTok(), "198.51.100.1", `{"name":"An","text":"chào @owner","x":10,"y":20,"uid":5,"by":"owner"}`)
	if status != http.StatusCreated {
		t.Fatalf("guest post = %d %s", status, body)
	}
	var created struct{ ID string }
	must(t, json.Unmarshal([]byte(body), &created))
	var b batchMsg
	must(t, json.Unmarshal(m.next(t, "batch"), &b))
	if len(b.Ops) != 1 || b.Ops[0].ID != created.ID {
		t.Fatalf("member batch = %+v", b)
	}
	var d struct {
		By    string
		UID   int64
		Guest int
		Text  string
	}
	must(t, json.Unmarshal(b.Ops[0].Data, &d))
	if d.By != "An" || d.UID != 0 || d.Guest != 1 || d.Text != "chào @owner" {
		t.Errorf("stored guest comment = %+v", d)
	}
	if len(notified) != 1 || notified[0] != e.page.ID+"/"+created.ID {
		t.Errorf("notified = %v", notified)
	}

	e.write(t, `[{"op":"set","coll":"comments","id":"m1","data":{"text":"member only","x":1,"y":1}}]`)
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"set","coll":"comments","id":"m2","data":{"text":"reply to guest","parent":"`+created.ID+`"}},{"op":"set","coll":"comments","id":"f1","data":{"text":"forged","x":2,"y":2,"guest":1}}]}`); status != 200 {
		t.Fatalf("member ops = %d %s", status, body)
	}
	if status, _ := e.guest(t, "POST", e.pubTok(), "198.51.100.1", `{"name":"An","text":"into member thread","parent":"m1"}`); status != http.StatusBadRequest {
		t.Errorf("guest reply to a member thread = %d", status)
	}
	if status, body := e.guest(t, "POST", e.pubTok(), "198.51.100.1", `{"name":"Bình","text":"reply","parent":"`+created.ID+`"}`); status != http.StatusCreated {
		t.Errorf("guest reply = %d %s", status, body)
	}

	status, body = e.guest(t, "GET", e.pubTok(), "198.51.100.1", "")
	var list guestList
	if status != 200 || json.Unmarshal([]byte(body), &list) != nil {
		t.Fatalf("list = %d %s", status, body)
	}
	if len(list.Comments) != 2 || strings.Contains(body, "member only") || strings.Contains(body, "reply to guest") || strings.Contains(body, "forged") {
		t.Errorf("guests see = %s", body)
	}

	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"patch","coll":"comments","id":"`+created.ID+`","fields":{"text":"edited by editor"}}]}`); status == 200 && !strings.Contains(body, "refused") {
		t.Errorf("editor rewrote a guest comment: %s", body)
	}
	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"patch","coll":"comments","id":"`+created.ID+`","fields":{"gone":1}}]}`); status != 200 || strings.Contains(body, `"skipped":["`) {
		t.Fatalf("editor hides guest comment = %d %s", status, body)
	}
	_, body = e.guest(t, "GET", e.pubTok(), "198.51.100.1", "")
	if strings.Contains(body, created.ID+`"`) && strings.Contains(body, "chào @owner") {
		t.Errorf("gone guest comment still listed: %s", body)
	}
	_, recs, err := e.srv.store.Snapshot(ctx, e.page.ID)
	must(t, err)
	for _, r := range recs {
		if r.ID == "f1" && strings.Contains(string(r.Data), "guest") {
			t.Errorf("member forged a guest comment: %s", r.Data)
		}
	}
}

func TestGuestLiveRateLimit(t *testing.T) {
	e := guestEnv(t)
	must(t, e.ps.SetPublicLinkOptions(context.Background(), e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	root := `{"name":"An","text":"x","x":1,"y":1}`
	for i := range guestLivePerMinute {
		if status, body := e.guest(t, "POST", e.pubTok(), "198.51.100.1", root); status != http.StatusCreated {
			t.Fatalf("post %d = %d %s", i, status, body)
		}
	}
	if status, _ := e.guest(t, "POST", e.pubTok(), "198.51.100.1", root); status != http.StatusTooManyRequests {
		t.Errorf("over the limit = %d", status)
	}
	if status, _ := e.guest(t, "POST", e.pubTok(), "198.51.100.2", root); status != http.StatusCreated {
		t.Errorf("another IP = %d", status)
	}
}

func TestGuestOpDesignReplyKeepsBoard(t *testing.T) {
	recs := []Record{{Coll: "comments", ID: "g1", Data: json.RawMessage(`{"board":"a1","x":0.5,"y":0.5,"text":"t","guest":1}`)}}
	op, err := guestOp("g2", guestCommentBody{Text: "re", Parent: "g1", Board: "other"}, recs)
	if err != nil || !strings.Contains(string(op.Data), `"board":"a1"`) || !strings.Contains(string(op.Data), `"guest":1`) {
		t.Fatalf("reply op = %s, %v", op.Data, err)
	}
	if _, err := guestOp("g1", guestCommentBody{Text: "x", X: new(float64), Y: new(float64)}, recs); err == nil {
		t.Error("reused id accepted")
	}
}
