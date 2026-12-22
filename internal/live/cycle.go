package live

import (
	"maps"
	"slices"
)

// CycleAt returns a node on a cycle of the graph, or "" when there is none; edges to unknown nodes are ignored.
func CycleAt(graph map[string][]string) string {
	state := map[string]int{}
	var visit func(id string) bool
	visit = func(id string) bool {
		state[id] = 1
		for _, d := range graph[id] {
			if _, ok := graph[d]; !ok || state[d] == 2 {
				continue
			}
			if state[d] == 1 || visit(d) {
				return true
			}
		}
		state[id] = 2
		return false
	}
	for _, id := range slices.Sorted(maps.Keys(graph)) {
		if state[id] == 0 && visit(id) {
			return id
		}
	}
	return ""
}
