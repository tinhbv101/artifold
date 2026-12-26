package main

import (
	"context"
	"log"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func lockChanged(hub *live.Hub, srv *live.Server, ps *pages.Service, forms *form.Service) func(pages.Page, bool) {
	return func(p pages.Page, locked bool) {
		ctx := context.Background()
		formID, err := forms.SheetForm(ctx, p.ID)
		if err != nil {
			log.Printf("lock of %s: %v", p.ID, err)
		} else if formID != "" {
			hub.CloseAll(formID)
		}
		if locked {
			return
		}
		go forms.Unlocked(ctx, p.ID)
		if p.LiveKind == tasks.Kind.Name {
			go recurTasks(ctx, srv, ps, p.ID, time.Now())
		}
	}
}
