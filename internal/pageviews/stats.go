package pageviews

import (
	"context"
	"time"
)

type Day struct {
	Day             time.Time
	Members, Public int
}

// Visitor is a member who viewed the page in the window; Days counts distinct days.
type Visitor struct {
	Email, Name string
	LastAt      time.Time
	Days        int
}

// Stats covers the last StatsDays days, oldest day first; Members counts member-days.
type Stats struct {
	Days            []Day
	Visitors        []Visitor
	Members, Public int
}

func (r *Recorder) since() (time.Time, string) {
	today := r.now().UTC().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, 1-StatsDays)
	return first, r.day(first)
}

// PageStats is for the page owner only; callers check that.
func (r *Recorder) PageStats(ctx context.Context, pageID string) (Stats, error) {
	first, from := r.since()
	byDay := map[string]*Day{}
	s := Stats{Days: make([]Day, StatsDays)}
	for i := range s.Days {
		s.Days[i].Day = first.AddDate(0, 0, i)
		byDay[r.day(s.Days[i].Day)] = &s.Days[i]
	}
	rows, err := r.db.QueryContext(ctx, `SELECT day, count(*), 0 FROM page_views_user WHERE page_id = ? AND day >= ? GROUP BY day
		UNION ALL SELECT day, 0, count FROM page_views_public WHERE page_id = ? AND day >= ?`, pageID, from, pageID, from)
	if err != nil {
		return Stats{}, err
	}
	for rows.Next() {
		var day string
		var m, p int
		if err := rows.Scan(&day, &m, &p); err != nil {
			rows.Close()
			return Stats{}, err
		}
		if d := byDay[day]; d != nil {
			d.Members += m
			d.Public += p
			s.Members += m
			s.Public += p
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}
	s.Visitors, err = r.visitors(ctx, pageID, from)
	return s, err
}

func (r *Recorder) visitors(ctx context.Context, pageID, from string) ([]Visitor, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT u.email, u.name, max(v.at), count(*) FROM page_views_user v
		JOIN users u ON u.id = v.user_id WHERE v.page_id = ? AND v.day >= ?
		GROUP BY v.user_id ORDER BY max(v.at) DESC, u.email`, pageID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Visitor
	for rows.Next() {
		var v Visitor
		var at int64
		if err := rows.Scan(&v.Email, &v.Name, &at, &v.Days); err != nil {
			return nil, err
		}
		v.LastAt = time.Unix(at, 0).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

type TopPage struct {
	ID, Title       string
	Members, Public int
}

// Top lists the most viewed untrashed pages over the last StatsDays days, for admins.
func (r *Recorder) Top(ctx context.Context, limit int) ([]TopPage, error) {
	_, from := r.since()
	rows, err := r.db.QueryContext(ctx, `SELECT p.id, p.title,
		(SELECT count(*) FROM page_views_user v WHERE v.page_id = p.id AND v.day >= ?1) AS m,
		(SELECT COALESCE(sum(count), 0) FROM page_views_public v WHERE v.page_id = p.id AND v.day >= ?1) AS pub
		FROM pages p WHERE p.deleted_at IS NULL AND (m > 0 OR pub > 0)
		ORDER BY m + pub DESC, p.id LIMIT ?2`, from, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopPage
	for rows.Next() {
		var t TopPage
		if err := rows.Scan(&t.ID, &t.Title, &t.Members, &t.Public); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d Day) Total() int { return d.Members + d.Public }
