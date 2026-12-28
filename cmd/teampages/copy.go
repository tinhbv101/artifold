package main

import (
	"context"
	"database/sql"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
)

const staleKeyNote = "Đáp án chấm điểm không còn khớp với câu hỏi. Bài gửi mới sẽ chờ chấm cho đến khi bạn sửa đáp án."

// copiedPage gives a copied form its answer key when its maker may edit the source, and
// keeps a copy from telling the person who made it about the tasks they kept: not when a card is edited later, nor
// by a reminder of tasks already due tomorrow, which the page they come from sends.
func copiedPage(now func() time.Time) func(ctx context.Context, tx *sql.Tx, from string, by int64, pageID, kind string, recs []live.Record) error {
	return func(ctx context.Context, tx *sql.Tx, from string, by int64, pageID, kind string, recs []live.Record) error {
		switch kind {
		case form.Kind.Name:
			return form.CopyKey(ctx, tx, from, by, pageID)
		case tasks.Kind.Name:
			due := map[string]string{}
			for _, d := range tasks.DueSoon(recs, now()) {
				due[d.Card] = d.Due
			}
			for card, people := range tasks.Assigned(recs) {
				for _, uid := range people {
					if err := notify.CardKnown(ctx, tx, pageID, card, uid, due[card]); err != nil {
						return err
					}
				}
			}
		case doc.Kind.Name:
			tomorrow := now().AddDate(0, 0, 1).Format(tasks.DateLayout)
			for _, b := range doc.Load(recs).Blocks() {
				if b.Who == 0 || b.Due != tomorrow {
					continue
				}
				if err := notify.DocTaskKnown(ctx, tx, pageID, b.ID, b.Due, b.Who); err != nil {
					return err
				}
			}
		}
		return nil
	}
}
