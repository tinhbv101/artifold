package push

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestWorkerOnResult(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, d := range []Device{{Platform: "fcm", Token: "good"}, {Platform: "apns", Token: "dead"}, {Platform: "fcm", Token: "misconf"}, {Platform: "fcm", Token: "down"}} {
		if err := f.devices.Register(ctx, f.bob.ID, 0, d.Platform, d.Token); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recSender{reply: func(_ context.Context, d Device, _ int) error {
		switch d.Token {
		case "dead":
			return fmt.Errorf("%w: apns 410", ErrInvalidToken)
		case "misconf":
			return fmt.Errorf("%w: fcm 403", errConfig)
		case "down":
			return errors.New("fcm 400")
		}
		return nil
	}}
	captureLog(t)
	w, nt, got := newWorker(t, f, rec)
	var results []error
	w.OnResult(func(err error) { results = append(results, err) })
	nt.PageComment(ctx, f.page.ID, f.alice, 7, "@bob hi")
	w.deliver(ctx, (*got)[0])

	if len(results) != 3 {
		t.Fatalf("results = %v", results)
	}
	var ok, config, other int
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case IsConfigError(err):
			config++
		default:
			other++
		}
	}
	if ok != 1 || config != 1 || other != 1 {
		t.Fatalf("ok %d config %d other %d", ok, config, other)
	}
}
