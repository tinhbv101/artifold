package notify

import (
	"context"
	"testing"

	"teampages/internal/live"
)

func TestTaskAssigneesNotifyNewlyAssignedOnce(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uC, uO)
	ctx := context.Background()
	an := live.Author{ID: uA.ID, Name: "An"}

	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": {uA.ID, uB.ID}})
	eq(t, kinds(t, st), "2:assign:kk1:1")
	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": {uA.ID, uB.ID}})
	eq(t, kinds(t, st), "2:assign:kk1:1")

	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": {uC.ID}})
	eq(t, kinds(t, st), "2:assign:kk1:1", "3:assign:kk1:1")
	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": {uB.ID, uC.ID}})
	eq(t, kinds(t, st), "2:assign:kk1:1", "2:assign:kk1:1", "3:assign:kk1:1")

	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": nil})
	s.TaskAssignees(ctx, "p1", an, map[string][]int64{"k1": {uC.ID}})
	if got := len(kinds(t, st)); got != 4 {
		t.Errorf("reassign after delete: %d notes, want 4", got)
	}
}

func TestTaskAssigneesSkipsNonViewers(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	s.TaskAssignees(context.Background(), "p1", live.Author{ID: uO.ID}, map[string][]int64{"k1": {uB.ID}})
	eq(t, kinds(t, st))
}

func TestTaskDueOncePerCardAndDate(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.TaskDue(ctx, "p1", "k1", "2026-12-20", []int64{uA.ID, uB.ID})
	s.TaskDue(ctx, "p1", "k1", "2026-12-20", []int64{uA.ID, uB.ID})
	eq(t, kinds(t, st), "1:due:kk1:0", "2:due:kk1:0")
	s.TaskDue(ctx, "p1", "k1", "2026-12-27", []int64{uA.ID})
	eq(t, kinds(t, st), "1:due:kk1:0", "1:due:kk1:0", "2:due:kk1:0")
}

func TestDueNoteDoesNotHideGuestComment(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	ctx := context.Background()
	s.TaskDue(ctx, "p1", "k1", "2026-12-20", []int64{uO.ID})
	s.GuestComment(ctx, "p1", "g1")
	eq(t, kinds(t, st), "4:comment:g1:0", "4:due:kk1:0")
}

func TestPeopleCarryUserIDs(t *testing.T) {
	got, err := People(context.Background(), fakeViewers{{ID: 7, Email: "an@example.com"}}, 7, "p")
	if err != nil || len(got) != 1 || got[0].ID != 7 {
		t.Fatalf("people = %+v, %v", got, err)
	}
}
