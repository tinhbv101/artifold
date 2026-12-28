package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"time"
)

// PathsPath is the app path of the reading paths.
const PathsPath = "/paths"

// What an EventRef tells about a reading path, whose ID it holds. The day, if there is one, is its Start; for PathsAhead,
// Others are the other paths and More their number; it is read as being about those that still have a day. Once the person is no longer on the path, its first notice is read as PathPast.
const (
	PathGiven    = "path"
	PathGivenDue = "path_due"
	PathSoon     = "path_soon"
	PathsAhead   = "paths_soon"
	PathPast     = "path_past"
)

// ReadingPath is the app path of the reading path id.
func ReadingPath(id string) string { return PathsPath + "/" + url.PathEscape(id) }

// PathRef says that a reading path was given to someone.
func PathRef(id string, workspace int64, title, due string) EventRef {
	return EventRef{What: PathGiven, ID: id, Workspace: workspace, Title: title}.dueOn(due)
}

// PathsSoon says that the day of a reading path is near, and perhaps that of others.
func PathsSoon(id string, workspace int64, title, due string, others []string) EventRef {
	r := EventRef{What: PathSoon, ID: id, Workspace: workspace, Title: title, Others: others, More: len(others)}
	if len(others) > 0 {
		r.What = PathsAhead
	}
	return r.dueOn(due)
}

func (r EventRef) dueOn(due string) EventRef {
	day, err := time.Parse(time.DateOnly, due)
	r.Start, r.AllDay = 0, err == nil
	if err == nil {
		r.Start = day.Unix()
	}
	if r.What == PathGiven || r.What == PathGivenDue {
		r.What = map[bool]string{true: PathGivenDue, false: PathGiven}[r.AllDay]
	}
	return r
}

func (r EventRef) aboutPath() bool {
	return r.What == PathGiven || r.What == PathGivenDue || r.What == PathSoon || r.What == PathsAhead || r.What == PathPast
}

type ownPath struct {
	id, due, title string
	workspace      int64
}

func stillDue(ids []string, mine map[string]ownPath) []ownPath {
	var out []ownPath
	for _, id := range ids {
		if p := mine[id]; p.due != "" {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b ownPath) int { return cmp.Compare(a.due, b.due) })
	return out
}

func (s *Store) openPaths(ctx context.Context, userID int64, refs map[string]EventRef, workspaces map[int64]bool, shown map[string]string) error {
	about := map[string]EventRef{}
	ids := []string{}
	for key, r := range refs {
		if r.aboutPath() {
			about[key] = r
			ids = append(append(ids, r.ID), r.Others...)
		}
	}
	if len(about) == 0 {
		return nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT x.path_id, x.due, p.title, COALESCE(p.workspace_id, 0) FROM path_people x JOIN paths p ON p.id = x.path_id
		WHERE x.user_id = ? AND x.path_id IN (SELECT value FROM json_each(?))`, userID, string(b))
	if err != nil {
		return err
	}
	defer rows.Close()
	mine := map[string]ownPath{}
	for rows.Next() {
		var p ownPath
		if err := rows.Scan(&p.id, &p.due, &p.title, &p.workspace); err != nil {
			return err
		}
		mine[p.id] = p
	}
	for key, r := range about {
		own, on := mine[r.ID]
		due := own.due
		first := r.What == PathGiven || r.What == PathGivenDue
		switch {
		case r.What == PathsAhead:
			left := stillDue(append([]string{r.ID}, r.Others...), mine)
			if len(left) == 0 {
				continue
			}
			others := make([]string, len(left)-1)
			for i, p := range left[1:] {
				others[i] = p.id
			}
			r = PathsSoon(left[0].id, left[0].workspace, left[0].title, left[0].due, others)
		case on && (first || due != ""):
			r = r.dueOn(due)
		case !on && first && workspaces[r.Workspace]:
			r = EventRef{What: PathPast, ID: r.ID, Title: r.Title}
		default:
			continue
		}
		words, err := json.Marshal(r)
		if err != nil {
			return err
		}
		shown[key] = string(words)
	}
	return rows.Err()
}
