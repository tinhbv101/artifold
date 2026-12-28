package teamevents

import (
	"slices"
	"sync"
	"time"

	"teampages/internal/notify"
)

const (
	pushesPerSpan = 6
	pushSpan      = time.Hour
)

type pushKey struct {
	event string
	user  int64
}

type pushLimit struct {
	mu   sync.Mutex
	sent map[pushKey][]time.Time
}

func (l *pushLimit) allow(was, event string, notes []notify.Note, now time.Time) []notify.Note {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[pushKey][]time.Time{}
	}
	for k, times := range l.sent {
		if times = slices.DeleteFunc(times, func(t time.Time) bool { return now.Sub(t) >= pushSpan }); len(times) == 0 {
			delete(l.sent, k)
		} else {
			l.sent[k] = times
		}
	}
	var out []notify.Note
	for _, n := range notes {
		k := pushKey{event, n.UserID}
		times := l.sent[k]
		if len(times) == 0 {
			times = slices.Clone(l.sent[pushKey{was, n.UserID}])
		}
		if len(times) < pushesPerSpan {
			if len(times) == pushesPerSpan-1 {
				n = notify.ChangedOften(n)
			}
			times, out = append(times, now), append(out, n)
		}
		l.sent[k] = times
	}
	return out
}
