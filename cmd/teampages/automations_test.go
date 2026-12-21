package main

import (
	"testing"
	"time"

	"teampages/internal/automations"
	"teampages/internal/live"
)

func TestLiveCommentsSkipsAutomationWrites(t *testing.T) {
	s := automations.New(automations.Deps{Now: time.Now})
	recs := []live.Record{{Coll: "comments", ID: "c1", Data: []byte(`{"text":"#gấp"}`)}, {Coll: "cards", ID: "k", Data: []byte(`{"text":"x"}`)}}
	liveComments(s, "p", live.Author{ID: 1, Source: live.SourceAutomation}, recs)
	if n := s.Pending(); n != 0 {
		t.Fatalf("queued %d from an automation write", n)
	}
	liveComments(s, "p", live.Author{ID: 1}, recs)
	if n := s.Pending(); n != 1 {
		t.Fatalf("queued %d, want the one comment", n)
	}
}
