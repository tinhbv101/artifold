package dashboard

import "teampages/internal/live"

var copyRules = &live.CopyRules{
	Takes:  map[string][]string{"cards": {"type", "x", "y", "w", "h", "title", "source", "body"}},
	Leaves: []string{"settings"},
}
