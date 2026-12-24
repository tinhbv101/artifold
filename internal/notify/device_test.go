package notify

import (
	"context"
	"strings"
	"testing"
)

func TestNewDeviceTellsOnlyItsOwner(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uO)
	ctx := context.Background()
	s.NewDevice(ctx, uA.ID, "Chrome, macOS")
	items, unread, err := st.Feed(ctx, noAccess{}, fakeNamer{}, uA.ID, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 || items[0].Kind != KindNewDevice || items[0].Ref != "Chrome, macOS" || len(*onNew) != 1 {
		t.Fatalf("feed = %+v %d %v", items, unread, err)
	}
	if others, err := st.List(ctx, uO.ID, 0, 10); err != nil || len(others) != 0 {
		t.Fatalf("others were told: %+v %v", others, err)
	}
	if text := PasskeyText(KindNewDevice); !strings.Contains(text, "{0}") {
		t.Errorf("text = %q", text)
	}
	if got := AccountPath(KindNewDevice) + " " + AccountPath(KindPasskey); got != "/settings/devices /settings/passkeys" {
		t.Errorf("paths = %s", got)
	}
}
