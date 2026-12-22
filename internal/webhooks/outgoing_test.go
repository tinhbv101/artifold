package webhooks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

type hit struct {
	header http.Header
	body   []byte
}

type receiver struct {
	mu    sync.Mutex
	hits  []hit
	fails int
	srv   *httptest.Server
}

func newReceiver(t *testing.T, fails int) *receiver {
	rc := &receiver{fails: fails}
	rc.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.hits = append(rc.hits, hit{r.Header.Clone(), b})
		if len(rc.hits) <= rc.fails {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) got() []hit {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]hit(nil), rc.hits...)
}

func runOnce(t *testing.T, e *env, ev events.Event) {
	t.Helper()
	e.svc.Publish(ev)
	select {
	case ev := <-e.svc.queue:
		e.svc.handle(context.Background(), ev)
		e.svc.sched.inFlight.Wait()
	default:
		t.Fatal("event not queued")
	}
}

func TestCreateOutgoingChecksURLScopeAndEvents(t *testing.T) {
	private := ai.Guard{Resolve: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.7")}, nil
	}}
	e := newEnv(t, nil, private)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	other := e.user(t, "other@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	bad := []struct {
		u      string
		page   string
		ws     int64
		events []string
	}{
		{"http://hooks.example.test/x", p.ID, 0, []string{events.PageCreated}},
		{"https://hooks.example.test/x", p.ID, 0, []string{events.PageCreated}},
		{"https://127.0.0.1/x", p.ID, 0, []string{events.PageCreated}},
		{"https://user:pw@hooks.example.test/x", p.ID, 0, []string{events.PageCreated}},
		{"https://203.0.113.5/x", p.ID, 0, nil},
		{"https://203.0.113.5/x", p.ID, 0, []string{"page.deleted"}},
		{"https://203.0.113.5/x", "", 0, []string{events.PageCreated}},
		{"https://203.0.113.5/x", p.ID, 1, []string{events.PageCreated}},
	}
	for _, c := range bad {
		if _, _, err := e.svc.CreateOutgoing(ctx, owner, c.page, c.ws, c.u, c.events); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, other, p.ID, 0, "https://203.0.113.5/x", []string{events.PageCreated}); err == nil {
		t.Error("non-member subscribed to a page")
	}
	ws, err := e.ps.CreateWorkspace(ctx, e.adminUser(t), "Nhóm A")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, other, "", ws.ID, "https://203.0.113.5/x", []string{events.PageCreated}); err == nil {
		t.Error("non-member subscribed to a workspace")
	}
	out, secret, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, "https://203.0.113.5/x?a=1", []string{events.TaskMoved, events.PageCreated})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "whsec_") || out.Events[0] != events.PageCreated {
		t.Fatalf("out = %+v %q", out, secret)
	}
	list, _ := e.svc.ListOutgoing(ctx, owner.ID)
	raw, _ := json.Marshal(list)
	if len(list) != 1 || strings.Contains(string(raw), secret[6:]) {
		t.Fatalf("list = %s", raw)
	}
}

func (e *env) adminUser(t *testing.T) auth.User {
	return e.user(t, "admin@example.com")
}

func TestDeliverySignsRetriesAndLogs(t *testing.T) {
	rc := newReceiver(t, 2)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, tasks.Kind.Name, "Kế hoạch <Q1>", "")
	out, secret, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL+"/hook", []string{events.TaskMoved})
	if err != nil {
		t.Fatal(err)
	}
	runOnce(t, e, events.Event{Type: events.PageCreated, PageID: p.ID, At: e.now})
	if len(rc.got()) != 0 {
		t.Fatal("delivered an event the subscription does not want")
	}
	runOnce(t, e, events.Event{Type: events.TaskMoved, PageID: p.ID, ActorID: owner.ID, At: e.now,
		Data: map[string]any{"card_id": "c1", "card_title": "Viết báo cáo", "from_column": "a", "to_column": "b"}})
	hits := rc.got()
	if len(hits) != attempts {
		t.Fatalf("hits = %d", len(hits))
	}
	h := hits[2]
	if err := Verify([]byte(secret), h.header.Get(SignatureHeader), h.header.Get(TimestampHeader), h.body, e.now); err != nil {
		t.Fatalf("signature: %v", err)
	}
	if h.header.Get(EventHeader) != events.TaskMoved || h.header.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", h.header)
	}
	var body struct {
		ID, Type string
		Page     struct{ ID, Title, URL, Kind string }
		Actor    struct{ ID int64 }
		Data     map[string]any
	}
	if err := json.Unmarshal(h.body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Type != events.TaskMoved || body.Page.ID != p.ID || body.Page.Title != "Kế hoạch <Q1>" || body.Page.URL != "https://app.example.test/a/"+p.ID ||
		body.Actor.ID != owner.ID || body.Data["card_title"] != "Viết báo cáo" || body.ID == "" {
		t.Errorf("body = %s", h.body)
	}
	log, _ := e.svc.Deliveries(ctx, owner.ID, "out", out.ID)
	if len(log) != 1 || !log[0].OK || log[0].Attempts != 3 || log[0].Status != http.StatusNoContent {
		t.Fatalf("log = %+v", log)
	}
}

func TestDeliveryGivesUpAfterThreeTries(t *testing.T) {
	rc := newReceiver(t, 99)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	out, _, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL, []string{events.PageVersioned})
	if err != nil {
		t.Fatal(err)
	}
	runOnce(t, e, events.Event{Type: events.PageVersioned, PageID: p.ID, At: e.now})
	waits := e.waits
	if len(rc.got()) != 3 || len(waits) != 2 || waits[1] <= waits[0] {
		t.Fatalf("hits %d waits %v", len(rc.got()), waits)
	}
	log, _ := e.svc.Deliveries(ctx, owner.ID, "out", out.ID)
	if len(log) != 1 || log[0].OK || log[0].Status != http.StatusBadGateway {
		t.Fatalf("log = %+v", log)
	}
}

func TestNoDeliveryWithoutViewAccess(t *testing.T) {
	rc := newReceiver(t, 0)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	member := e.user(t, "member@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "Bí mật", "")
	if err := e.ps.SetShare(ctx, owner, p.ID, member.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, member, p.ID, 0, rc.srv.URL, []string{events.PageVersioned}); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.RemoveShare(ctx, owner, p.ID, member.Email); err != nil {
		t.Fatal(err)
	}
	runOnce(t, e, events.Event{Type: events.PageVersioned, PageID: p.ID, At: e.now})
	if len(rc.got()) != 0 {
		t.Fatal("delivered a page the owner can no longer view")
	}
}

func TestWorkspaceSubscription(t *testing.T) {
	rc := newReceiver(t, 0)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	admin := e.adminUser(t)
	member := e.user(t, "member@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin, "Nhóm A")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{admin.ID, member.ID} {
		if err := e.ps.AddWorkspaceMember(ctx, admin, ws.ID, id, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, member, "", ws.ID, rc.srv.URL, []string{events.PageCreated}); err != nil {
		t.Fatal(err)
	}
	inWS := e.page(t, admin, sheet.Kind.Name, "Trong nhóm", "")
	if err := e.ps.MoveToWorkspace(ctx, admin, inWS.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetTeamAccess(ctx, admin, inWS.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	outside := e.page(t, admin, sheet.Kind.Name, "Ngoài", "")
	runOnce(t, e, events.Event{Type: events.PageCreated, PageID: outside.ID, At: e.now})
	runOnce(t, e, events.Event{Type: events.PageCreated, PageID: inWS.ID, At: e.now})
	if hits := rc.got(); len(hits) != 1 || !strings.Contains(string(hits[0].body), inWS.ID) {
		t.Fatalf("hits = %d", len(hits))
	}
}

func TestDefaultClientRefusesPrivateTargets(t *testing.T) {
	rc := newReceiver(t, 0)
	e := newEnv(t, nil, ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	out, _, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL, []string{events.PageVersioned})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.d.Client = ai.Guard{}.Client(time.Second)
	runOnce(t, e, events.Event{Type: events.PageVersioned, PageID: p.ID, At: e.now})
	if len(rc.got()) != 0 {
		t.Fatal("dial guard let a loopback receiver through")
	}
	e.svc.d.Guard, e.svc.d.Client = ai.Guard{}, rc.srv.Client()
	runOnce(t, e, events.Event{Type: events.PageVersioned, PageID: p.ID, At: e.now})
	if len(rc.got()) != 0 {
		t.Fatal("URL check let a loopback receiver through")
	}
	log, _ := e.svc.Deliveries(ctx, owner.ID, "out", out.ID)
	if len(log) != 2 || log[0].OK || log[1].OK || log[1].Attempts != attempts {
		t.Fatalf("log = %+v", log)
	}
}

func TestPublishNeverBlocks(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	dropped := 0
	e.svc.dropped = func() { dropped++ }
	for range queueSize + 3 {
		e.svc.Publish(events.Event{Type: events.PageCreated})
	}
	if dropped != 3 {
		t.Fatalf("dropped = %d", dropped)
	}
}

func TestSlowReceiverDoesNotDelayOtherOwners(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	fast := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/slow") {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		mu.Lock()
		fast++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	defer close(release)
	e := newEnv(t, srv.Client(), ai.Guard{AllowPrivate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	slowOwner, other := e.user(t, "slow@example.com"), e.user(t, "other@example.com")
	slowPage, otherPage := e.page(t, slowOwner, sheet.Kind.Name, "S", ""), e.page(t, other, sheet.Kind.Name, "O", "")
	for i := range 5 {
		if _, _, err := e.svc.CreateOutgoing(ctx, slowOwner, slowPage.ID, 0, srv.URL+"/slow/"+strconv.Itoa(i), []string{events.PageVersioned}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, other, otherPage.ID, 0, srv.URL+"/fast", []string{events.PageVersioned}); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		e.svc.Publish(events.Event{Type: events.PageVersioned, PageID: slowPage.ID, At: e.now})
	}
	time.Sleep(100 * time.Millisecond)
	e.svc.Publish(events.Event{Type: events.PageVersioned, PageID: otherPage.ID, At: e.now})
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := fast
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("another owner's event waited behind a slow receiver")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.svc.sched.mu.Lock()
	sending := e.svc.sched.byOwner[slowOwner.ID]
	e.svc.sched.mu.Unlock()
	if sending > perOwnerSending {
		t.Errorf("slow owner sends %d at once", sending)
	}
}
