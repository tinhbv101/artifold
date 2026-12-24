package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"

	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

func handedOver(nt *notify.Service, th *thumbs.Service, dataDir string) func(pages.HandoverEvent) {
	return func(ev pages.HandoverEvent) {
		nt.Handover(context.Background(), ev)
		for _, p := range ev.Pages {
			switch {
			case p.Trashed:
			case p.LiveKind != "":
				if p.Public {
					th.EnqueueLiveNow(p.ID)
				}
			case p.Sources:
				if err := os.Remove(thumbs.Path(dataDir, p.ID, p.Version)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					log.Printf("thumb %s after a handover: %v", p.ID, err)
					continue
				}
				th.Enqueue(p.ID, p.Version, ev.To.ID)
			}
		}
	}
}
