package form

import (
	"encoding/json"
	"slices"

	"teampages/internal/live"
)

// shownRecords hides the conditions Shown leaves out: they quote questions and options that are deleted.
func shownRecords(read func(coll string) ([]live.Record, error), recs []live.Record) ([]live.Record, error) {
	fields, err := read("fields")
	if err != nil {
		return nil, err
	}
	fit, earlier := map[string]*Show{}, map[string]Field{}
	for _, f := range Load(fields).Fields {
		if f.Show != nil {
			kept := slices.DeleteFunc(slices.Clone(f.Show.If), func(c Cond) bool {
				src, ok := earlier[c.Q]
				return !ok || !c.fits(src)
			})
			if len(kept) < len(f.Show.If) {
				fit[f.ID] = &Show{Any: f.Show.Any, If: kept}
			}
		}
		earlier[f.ID] = f
	}
	return live.EditShown(recs, func(r live.Record, d map[string]json.RawMessage) (keep, changed bool) {
		show := fit[r.ID]
		if r.Coll != "fields" || show == nil {
			return true, false
		}
		if len(show.If) == 0 {
			delete(d, "show")
			return true, true
		}
		raw, err := json.Marshal(show)
		d["show"] = raw
		return err == nil, true
	})
}

// reveals counts every change of a question: its options and its place decide which conditions fit.
func reveals(w live.Written) bool { return w.Coll == "fields" && w.New != nil }
