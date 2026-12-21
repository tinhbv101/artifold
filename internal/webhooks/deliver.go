package webhooks

import (
	"context"
	"log"
	"strconv"
	"sync"
)

const (
	maxSending       = 8
	perOwnerSending  = 2
	perOwnerWaiting  = 200
	deliveredMessage = "Đã gửi"
)

type job struct {
	sub    subscriber
	event  string
	secret []byte
	body   []byte
	tries  int
	status int
	detail string
}

// scheduler sends deliveries concurrently: at most maxSending at once, perOwnerSending per owner and one per
// subscription, oldest first; a retry waits on a timer, never in a sender.
type scheduler struct {
	mu       sync.Mutex
	ctx      context.Context
	waiting  []*job
	sending  int
	byOwner  map[int64]int
	queued   map[int64]int
	busySub  map[int64]bool
	senders  sync.WaitGroup
	inFlight sync.WaitGroup
}

func newScheduler() *scheduler {
	return &scheduler{ctx: context.Background(), byOwner: map[int64]int{}, queued: map[int64]int{}, busySub: map[int64]bool{}}
}

func (q *scheduler) start(ctx context.Context) {
	q.mu.Lock()
	q.ctx = ctx
	q.mu.Unlock()
}

// add queues a new delivery; false when its owner already has perOwnerWaiting deliveries queued.
func (q *scheduler) add(s *Service, j *job) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.queued[j.sub.owner] >= perOwnerWaiting {
		return false
	}
	q.queued[j.sub.owner]++
	q.inFlight.Add(1)
	q.waiting = append(q.waiting, j)
	q.dispatch(s)
	return true
}

func (q *scheduler) requeue(s *Service, j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.waiting = append(q.waiting, j)
	q.dispatch(s)
}

// dispatch starts every waiting job that fits the limits; the caller holds mu.
func (q *scheduler) dispatch(s *Service) {
	kept := q.waiting[:0]
	for _, j := range q.waiting {
		if q.ctx.Err() != nil {
			q.finishLocked(j)
			q.inFlight.Done()
			continue
		}
		if q.sending >= maxSending || q.byOwner[j.sub.owner] >= perOwnerSending || q.busySub[j.sub.id] {
			kept = append(kept, j)
			continue
		}
		q.sending++
		q.byOwner[j.sub.owner]++
		q.busySub[j.sub.id] = true
		q.senders.Add(1)
		go q.send(s, q.ctx, j)
	}
	q.waiting = kept
}

func (q *scheduler) send(s *Service, ctx context.Context, j *job) {
	defer q.senders.Done()
	j.tries++
	status, err := s.send(ctx, j.sub.url, j.secret, j.event, j.body)
	j.status = status
	switch {
	case err != nil:
		j.detail = err.Error()
	case status/100 == 2:
		j.detail = deliveredMessage
	default:
		j.detail = "Máy nhận trả về " + strconv.Itoa(status)
	}
	retry := status/100 != 2 && j.tries < attempts && ctx.Err() == nil
	q.mu.Lock()
	q.sending--
	q.byOwner[j.sub.owner]--
	delete(q.busySub, j.sub.id)
	if !retry {
		q.finishLocked(j)
	}
	q.dispatch(s)
	q.mu.Unlock()
	if !retry {
		if err := s.logDelivery(context.WithoutCancel(ctx), "out", j.sub.id, j.event, j.status, j.status/100 == 2, j.tries, j.detail); err != nil {
			log.Printf("webhook out %d: %v", j.sub.id, err)
		}
		q.inFlight.Done()
		return
	}
	s.d.After(s.backoff[j.tries-1], func() { q.requeue(s, j) })
}

// finishLocked drops j from its owner's queued count; the caller holds mu.
func (q *scheduler) finishLocked(j *job) {
	if q.queued[j.sub.owner]--; q.queued[j.sub.owner] <= 0 {
		delete(q.queued, j.sub.owner)
	}
}
