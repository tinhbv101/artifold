package design

import (
	"maps"
	"math"
	"slices"

	"teampages/internal/live"
)

var copyRules = &live.CopyRules{
	Takes: map[string][]string{"meta": slices.Collect(maps.Keys(metaKeys)), "artboards": slices.Collect(maps.Keys(artboardKeys)),
		"html": slices.Collect(maps.Keys(htmlKeys)), "components": slices.Collect(maps.Keys(componentKeys))},
	Leaves: []string{"comments"},
	Clean: func(_ live.Copying, recs []live.Record) ([]live.Record, error) {
		return live.Without(recs, compactOps(recs, math.MaxInt64, map[string]bool{}))
	},
}
