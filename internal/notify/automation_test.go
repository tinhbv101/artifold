package notify

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func TestAutomationNotifiesOnlyViewersIncludingOwner(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uO)
	ctx := context.Background()
	n, err := s.Automation(ctx, "p1", uO.ID, []int64{uA.ID, uB.ID, uO.ID, uA.ID}, "Đơn mới: "+strings.Repeat("x", 400))
	if err != nil || n != 2 {
		t.Fatalf("sent %d, %v", n, err)
	}
	got := kinds(t, st)
	if len(got) != 2 || !strings.HasPrefix(got[0], "1:automation:aĐơn mới: x") || !strings.HasPrefix(got[1], "4:automation:a") {
		t.Fatalf("notes = %v", got)
	}
	if len([]rune(got[0])) > 330 || len(*onNew) != 1 {
		t.Errorf("ref not clipped or OnNew not called: %d %d", len([]rune(got[0])), len(*onNew))
	}
}

func TestAutomationNoticeShowsWithoutPageAccess(t *testing.T) {
	s, st, _ := newTestService(t, uO)
	ctx := context.Background()
	if err := s.AutomationNotice(ctx, uO.ID, "p1", "Quy tắc đã tạm dừng"); err != nil {
		t.Fatal(err)
	}
	items, unread, err := st.Feed(ctx, noAccess{}, fakeNamer{}, uO.ID, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 || items[0].Kind != KindAutomation || items[0].Ref != "pQuy tắc đã tạm dừng" || items[0].PageTitle != "" {
		t.Fatalf("feed = %+v %d %v", items, unread, err)
	}
}

type noAccess struct{}

func (noAccess) VisibleTitles(context.Context, auth.User, []string) (map[string]string, error) {
	return nil, nil
}

func (noAccess) Access(context.Context, int64, string) (pages.Page, error) {
	return pages.Page{}, pages.ErrNotFound
}

type fakeNamer struct{}

func (fakeNamer) UserByID(_ context.Context, id int64) (auth.User, error) {
	return auth.User{ID: id, Name: "Chủ"}, nil
}
