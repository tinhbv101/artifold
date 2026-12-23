package api

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

type listPartBody struct {
	Pages []pageBody `json:"pages"`
	Next  *string    `json:"next_cursor"`
}

func TestPageListIsWholeUnlessALimitIsPassed(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	for i := range 5 {
		alice.createPage(fmt.Sprint("Trang ", i))
	}
	get := func(q string) listPartBody {
		t.Helper()
		return decode[listPartBody](t, alice.do(http.MethodGet, "/api/v1/pages?"+q, nil), http.StatusOK)
	}
	idsOf := func(b listPartBody) (out []string) {
		for _, p := range b.Pages {
			out = append(out, p.ID)
		}
		return out
	}
	whole := get("")
	if len(whole.Pages) != 5 || whole.Next != nil {
		t.Fatalf("whole list = %d pages, next %v", len(whole.Pages), whole.Next)
	}
	var got []string
	for q := "limit=2"; ; {
		part := get(q)
		got = append(got, idsOf(part)...)
		if part.Next == nil {
			break
		}
		q = "limit=2&cursor=" + url.QueryEscape(*part.Next)
	}
	if !slices.Equal(got, idsOf(whole)) {
		t.Errorf("parts = %v, want %v", got, idsOf(whole))
	}
	for _, q := range []string{"limit=0", "limit=501", "limit=x", "limit=2&cursor=x"} {
		decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages?"+q, nil), http.StatusBadRequest)
	}
}
