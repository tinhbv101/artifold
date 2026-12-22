package channels

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestChannelPostsUseTheChannelsLanguage(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.Add(context.Background(), Input{Kind: KindSlack, Name: "Team", WebhookURL: slackURL, Lang: "en"}); err != nil {
		t.Fatal(err)
	}
	list, _ := f.svc.List(context.Background())
	if len(list) != 1 || list[0].Lang != "en" {
		t.Fatalf("list = %+v", list)
	}
	if err := f.svc.Test(context.Background(), list[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(f.slack.got()[0].body); !strings.Contains(got, "test message") {
		t.Fatalf("english test post = %s", got)
	}
	lines := []line{{actor: "An", action: action("mention"), title: "Plan", link: "https://app.example.test/a/x"}}
	if got := render(KindSlack, "en", lines); !strings.Contains(got, "An mentioned a member in “Plan”") {
		t.Fatalf("en = %q", got)
	}
	if got := render(KindSlack, "vi", lines); !strings.Contains(got, "An nhắc đến một thành viên trong “Plan”") {
		t.Fatalf("vi = %q", got)
	}
}
