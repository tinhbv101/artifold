package events

import (
	"testing"
)

func TestBusDeliversToEachSubscriberUntilCancelled(t *testing.T) {
	var b Bus
	var a, c []string
	stopA := b.Subscribe(func(ev Event) { a = append(a, ev.Type) })
	b.Subscribe(func(ev Event) { c = append(c, ev.Type+"/"+ev.PageID) })
	b.Publish(Event{Type: PageCreated, PageID: "p1"})
	stopA()
	b.Publish(Event{Type: TaskMoved, PageID: "p2"})
	if len(a) != 1 || a[0] != PageCreated {
		t.Fatalf("a = %v", a)
	}
	if len(c) != 2 || c[1] != "task.moved/p2" {
		t.Fatalf("c = %v", c)
	}
}

func TestNilBusPublishIsSafe(t *testing.T) {
	var b *Bus
	b.Publish(Event{Type: PageCreated})
}

func TestTypesListsEveryEvent(t *testing.T) {
	want := map[string]bool{"page.created": true, "page.versioned": true, "form.response": true, "form.approval": true, "review.decided": true, "task.moved": true}
	if len(Types) != len(want) {
		t.Fatalf("Types = %v", Types)
	}
	for _, ty := range Types {
		if !want[ty] {
			t.Errorf("unexpected %s", ty)
		}
	}
}
