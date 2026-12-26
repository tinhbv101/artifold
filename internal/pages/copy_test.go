package pages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitingForTheTurnToCopy(t *testing.T) {
	e := newLockEnv(t)
	e.svc.copySlot <- struct{}{}
	try := func(ctx context.Context) error {
		_, err := e.svc.Copy(ctx, e.owner, e.page.ID, CopyInput{Title: "Bản sao"})
		return err
	}
	gone, leave := context.WithTimeout(e.ctx, 50*time.Millisecond)
	defer leave()
	done := make(chan error)
	go func() { done <- try(gone) }()
	for range 20 {
		if _, err := e.svc.Get(e.ctx, e.owner, e.page.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a request that ended while waiting: %v", err)
	}
	e.svc.copyWait = time.Millisecond
	if err := try(e.ctx); !errors.Is(err, ErrCopyBusy) {
		t.Errorf("waiting too long: %v", err)
	}
	<-e.svc.copySlot
	if err := try(e.ctx); err != nil {
		t.Errorf("a free turn: %v", err)
	}
}

func TestSendingTheSameCopyAgain(t *testing.T) {
	e := newLockEnv(t)
	again := func() Page {
		p, err := e.svc.Copy(e.ctx, e.owner, e.page.ID, CopyInput{Title: "Bản sao", Once: "w"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := again()
	if p := again(); p.ID != first.ID {
		t.Errorf("sent twice: %s, want %s", p.ID, first.ID)
	}
	if err := e.svc.Delete(e.ctx, e.owner, first.ID); err != nil {
		t.Fatal(err)
	}
	if p := again(); p.ID == first.ID || p.DeletedAt != nil {
		t.Errorf("after the copy went to the trash: %+v", p)
	}
}
