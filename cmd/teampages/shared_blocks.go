package main

import (
	"strconv"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
)

// readerKey names one reader of a page, so that only they are told about a source they can see.
func readerKey(page string, uid int64) string { return page + "|" + strconv.FormatInt(uid, 10) }

// refresh tells the open streams of a page, or of one reader of it, to fetch their computed data again. A reader's
// watch ends first: only a fetch that still finds the source readable starts it again.
func refresh(hub *live.Hub, watches *dashboard.Service, key string) {
	page, reader, one := strings.Cut(key, "|")
	if one {
		watches.Watch(key, nil)
	}
	uid, _ := strconv.ParseInt(reader, 10, 64)
	hub.Publish(page, live.Event{Name: "computed", Data: []byte("{}"), To: uid})
}
