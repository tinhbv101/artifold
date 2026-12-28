package main

import (
	"context"
	"log"
	"time"
)

const (
	decisionsEvery = 6 * time.Hour
	decisionsPause = 2 * time.Second
)

func indexDecisions(ctx context.Context, a app) {
	total, from := 0, ""
	for {
		next, n, err := a.decisions.Fill(ctx, from)
		total += n
		if err != nil && ctx.Err() == nil {
			log.Printf("decision index of documents: %v", err)
		}
		if next == "" || ctx.Err() != nil {
			break
		}
		from = next
		select {
		case <-ctx.Done():
		case <-time.After(decisionsPause):
		}
	}
	if total > 0 {
		log.Printf("indexed the decisions of %d documents", total)
	}
}
