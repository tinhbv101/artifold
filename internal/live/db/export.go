package db

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const csvType = "text/csv; charset=utf-8"

// ViewTable loads a database page for a member who can view it and resolves its relations with that member's access.
func ViewTable(ctx context.Context, srv *live.Server, userID int64, pageID string, names func(uid int64) string) (live.View, []string, [][]Cell, error) {
	v, err := srv.View(ctx, userID, pageID, Kind.Name)
	if err != nil {
		return v, nil, nil, err
	}
	resolve := func(target string) ([]live.Record, error) {
		t, err := srv.View(ctx, userID, target, Kind.Name)
		if err == nil && t.Page.DeletedAt != nil {
			return nil, pages.ErrNotFound
		}
		return t.Records, err
	}
	head, rows := Load(v.Records).Table(resolve, names)
	return v, head, rows, nil
}

// ServeExport writes a viewer's .csv or .xlsx of a database page; on error nothing is written.
func ServeExport(w http.ResponseWriter, r *http.Request, srv *live.Server, userID int64, pageID, format string, names func(uid int64) string) error {
	release, err := sheet.AcquireRead(r.Context())
	if err != nil {
		return err
	}
	defer release()
	v, head, rows, err := ViewTable(r.Context(), srv, userID, pageID, names)
	if err != nil {
		return err
	}
	if v.Page.DeletedAt != nil {
		return pages.ErrNotFound
	}
	var buf bytes.Buffer
	ctype := csvType
	if format == "xlsx" {
		ctype = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		err = WriteXLSX(&buf, v.Page.Title, head, rows, time.Now())
	} else {
		buf.WriteString("\ufeff")
		err = WriteCSV(&buf, head, rows)
	}
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", sheet.ContentDisposition(v.Page.Title, format))
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
	return nil
}
