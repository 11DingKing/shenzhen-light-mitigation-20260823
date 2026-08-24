package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/storage/sqlite"
)

type idempotencyReadBarrierStore struct {
	repository.Store
	mu      sync.Mutex
	reads   int
	queried int
	ready   chan struct{}
	release chan struct{}
}

func (s *idempotencyReadBarrierStore) IdempotencyRecord(ctx context.Context, scope, key string) (repository.IdempotencyRecord, error) {
	s.mu.Lock()
	s.reads++
	firstTwo := s.reads <= 2
	s.mu.Unlock()
	if firstTwo {
		s.mu.Lock()
		s.queried++
		if s.queried == 2 {
			close(s.ready)
		}
		s.mu.Unlock()
		<-s.release
		return repository.IdempotencyRecord{}, domain.ErrNotFound
	}
	return s.Store.IdempotencyRecord(ctx, scope, key)
}

type idempotencyReadBarrierUOW struct {
	database *sqlite.Database
	store    *idempotencyReadBarrierStore
	txMu     sync.Mutex
}

func (u *idempotencyReadBarrierUOW) Store() repository.Store { return u.store }

func (u *idempotencyReadBarrierUOW) WithinTx(ctx context.Context, fn func(repository.Store) error) error {
	u.txMu.Lock()
	defer u.txMu.Unlock()
	return u.database.WithinTx(ctx, fn)
}

func TestConcurrentCaseSubmissionKeepsIdempotencyAtomic(t *testing.T) {
	f := newServiceFixture(t)
	barrierStore := &idempotencyReadBarrierStore{
		Store:   f.database.Store(),
		ready:   make(chan struct{}),
		release: make(chan struct{}),
	}
	gated := service.New(&idempotencyReadBarrierUOW{database: f.database, store: barrierStore}, f.clock, 12*time.Hour)
	input := service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID,
		Title:       "Night glare repeats after browser timeout",
		Description: "The same residential complaint is retried while the first response is still pending.",
		Priority:    4, IdempotencyKey: "concurrent-case-submit-001",
	}

	results := make([]service.SubmitCaseResult, 2)
	errorsSeen := make([]error, 2)
	var group sync.WaitGroup
	group.Add(2)
	for index := range results {
		go func(index int) {
			defer group.Done()
			results[index], errorsSeen[index] = gated.SubmitCase(context.Background(), f.liaison, input)
		}(index)
	}
	select {
	case <-barrierStore.ready:
		close(barrierStore.release)
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent submissions did not both observe a missing idempotency record")
	}
	group.Wait()
	for index, err := range errorsSeen {
		if err != nil {
			t.Fatalf("SubmitCase(%d) error = %v", index, err)
		}
	}
	if results[0].Case.ID != results[1].Case.ID || results[0].Replayed == results[1].Replayed {
		t.Fatalf("concurrent results = %#v; expected one shared case and one replay", results)
	}

	page, err := f.database.Store().ListCases(context.Background(), domain.CaseFilter{}, domain.PageRequest{Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 {
		t.Fatalf("case count after concurrent retry = %d, want 1", page.Total)
	}
	events, err := f.database.Store().ListCaseEvents(context.Background(), results[0].Case.ID)
	if err != nil || len(events) != 1 || events[0].Type != "case.submitted" {
		t.Fatalf("case events after concurrent retry = %#v, %v", events, err)
	}
	jobs, err := f.database.Store().ClaimJobs(context.Background(), "private-test-worker", 10, f.clock.Now(), f.clock.Now().Add(time.Minute))
	if err != nil || len(jobs) != 1 || jobs[0].Topic != "case.submitted" {
		t.Fatalf("outbox jobs after concurrent retry = %#v, %v", jobs, err)
	}
	record, err := f.database.Store().IdempotencyRecord(context.Background(), "POST:/v1/cases:user:"+f.liaison.User.ID.String(), input.IdempotencyKey)
	if err != nil || (record.ResourceID != results[0].Case.ID && record.ResourceID != results[1].Case.ID) {
		t.Fatalf("idempotency record = %#v, %v", record, err)
	}

	different := input
	different.Description = "The same key is now being used for a different resident complaint."
	if _, err := gated.SubmitCase(context.Background(), f.liaison, different); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("different payload key reuse error = %v", err)
	}
	page, err = f.database.Store().ListCases(context.Background(), domain.CaseFilter{}, domain.PageRequest{Page: 1, PageSize: 20})
	if err != nil || page.Total != 1 {
		t.Fatalf("different payload changed case count: %d, %v", page.Total, err)
	}

	ordinary, err := gated.SubmitCase(context.Background(), f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID,
		Title: "A separate first complaint", Description: "A separate single submission should still be created once.",
		Priority: 2, IdempotencyKey: "ordinary-case-submit-001",
	})
	if err != nil || ordinary.Replayed {
		t.Fatalf("ordinary submission = %#v, %v", ordinary, err)
	}
}
