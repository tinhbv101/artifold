package notify

import (
	"context"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type fakeViewers []auth.User

func (f fakeViewers) Access(context.Context, int64, string) (pages.Page, error) {
	return pages.Page{}, nil
}
func (f fakeViewers) VisibleTitles(context.Context, auth.User, []string) (map[string]string, error) {
	return nil, nil
}
func (f fakeViewers) Viewers(context.Context, string) ([]auth.User, error) { return f, nil }

func TestPeopleTokensRoundTrip(t *testing.T) {
	viewers := fakeViewers{
		{ID: 1, Email: "an@example.com"},
		{ID: 2, Email: "an@example.org"},
		{ID: 3, Email: "Bo@example.com"},
		{ID: 4, Email: "ti.@example.com"},
		{ID: 5, Email: "ti@example.com"},
		{ID: 6, Email: "cy.x_y-z@example.com"},
		{ID: 7, Email: "a+b@example.com"},
	}
	got, err := People(context.Background(), viewers, 1, "p")
	if err != nil {
		t.Fatal(err)
	}
	// a+b cannot be typed as a mention at all, so it is left out of the picker.
	want := map[string]string{"an@example.com": "@an@example.com", "an@example.org": "@an@example.org", "Bo@example.com": "@bo",
		"ti.@example.com": "@ti.@example.com", "ti@example.com": "@ti", "cy.x_y-z@example.com": "@cy.x_y-z"}
	byEmail := map[string]int64{}
	for _, v := range viewers {
		byEmail[v.Email] = v.ID
	}
	if len(got) != len(want) {
		t.Errorf("people = %+v", got)
	}
	for _, p := range got {
		if p.Token != want[p.Email] {
			t.Errorf("token of %s = %q, want %q", p.Email, p.Token, want[p.Email])
		}
		if ids := Mentions("hi "+p.Token+" there", viewers); len(ids) != 1 || ids[0] != byEmail[p.Email] {
			t.Errorf("Mentions(%q) = %v, want [%d]", p.Token, ids, byEmail[p.Email])
		}
	}
}

func TestPlusAddressNeverResolvesToAnotherUser(t *testing.T) {
	viewers := fakeViewers{{ID: 1, Email: "a@example.com"}, {ID: 2, Email: "a+b@example.com"}}
	got, err := People(context.Background(), viewers, 1, "p")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got {
		for _, v := range viewers {
			if v.Email != p.Email {
				continue
			}
			if ids := Mentions(p.Token, viewers); len(ids) != 1 || ids[0] != v.ID {
				t.Errorf("token %q of %s resolves to %v", p.Token, p.Email, ids)
			}
		}
	}
	if ids := Mentions("hi @a+b@example.com there", viewers); len(ids) != 0 {
		t.Errorf("Mentions(@a+b@example.com) = %v, want none", ids)
	}
	if ids := Mentions("hi @a, thanks @a!", viewers); len(ids) != 1 || ids[0] != 1 {
		t.Errorf("Mentions(@a) = %v, want [1]", ids)
	}
}
