package form

import "teampages/internal/live"

var copyRules = &live.CopyRules{
	Takes:  map[string][]string{"settings": {"title", "description", "confirm"}, "fields": fieldKeys},
	Leaves: []string{"sys"},
}
