package templates

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

func TestTemplateOfADocumentNamesNobody(t *testing.T) {
	for _, data := range []string{`{"at":"a0","type":"check","runs":[{"t":"x"}],"who":7,"due":"2026-12-31"}`, `{"at":"a0","type":"check","who":7,"due":"2026-12-31"}`} {
		out, err := unbound(doc.Kind.Name, []live.Record{{Coll: "blocks", ID: "b1", Data: json.RawMessage(data)}})
		if err != nil || len(out) != 1 {
			t.Fatal(out, err)
		}
		if s := string(out[0].Data); strings.Contains(s, "who") || !strings.Contains(s, "2026-12-31") {
			t.Errorf("template block = %s", s)
		}
	}
}
