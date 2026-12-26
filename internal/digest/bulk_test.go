package digest

import (
	"strings"
	"testing"

	"teampages/internal/notify"
)

func TestABatchIsOneLineOfTheDigest(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindBulk, Ref: `{"shared":[{"id":"a","title":"Một"},{"id":"b","title":"Hai"}]}`}, ActorName: "An"}
	text, _ := noteLine(it, "en")
	if text != "An shared 2 pages with you: “Một”, “Hai”" {
		t.Errorf("line = %q", text)
	}
	s := &Service{o: Options{AppOrigin: "https://app.test"}}
	if link := s.noteLink(it, ""); !strings.HasSuffix(link, "app.test/?tab=shared") {
		t.Errorf("link = %q", link)
	}
}
