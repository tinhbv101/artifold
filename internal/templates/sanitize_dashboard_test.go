package templates

import (
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

func TestUnboundDashboardDropsPublicAndBinder(t *testing.T) {
	recs := []live.Record{
		{Coll: "settings", ID: "main", Data: []byte(`{"public":1}`)},
		{Coll: "cards", ID: "c1", Data: []byte(`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"by":7}`)},
	}
	out, err := unbound(dashboard.Kind.Name, recs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out[0].Data), "public") || strings.Contains(string(out[1].Data), `"by"`) || !strings.Contains(string(out[1].Data), `"type":"kpi"`) {
		t.Fatalf("unbound = %s %s", out[0].Data, out[1].Data)
	}
}

func TestDashboardShellIsAPureRuntimeShell(t *testing.T) {
	files, err := Files("bang-dieu-khien")
	if err != nil {
		t.Fatal(err)
	}
	if !pages.PureShell(files[0].Data) {
		t.Fatalf("dashboard shell is not trusted, so editors get no page search: %s", files[0].Data)
	}
}
