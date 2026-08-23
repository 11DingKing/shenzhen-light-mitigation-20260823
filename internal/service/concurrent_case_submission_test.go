package service_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

type idempotencyLookupBarrier struct {
	arrivals int32
	release  chan struct{}
	once     sync.Once
}

func newIdempotencyLookupBarrier() *idempotencyLookupBarrier {
	return &idempotencyLookupBarrier{release: make(chan struct{})}
}

func (b *idempotencyLookupBarrier) wait() {
	if atomic.AddInt32(&b.arrivals, 1) == 2 {
		b.once.Do(func() { close(b.release) })
	}
	<-b.release
}

type barrierStore struct {
	repository.Store
	barrier *idempotencyLookupBarrier
}

func (s *barrierStore) IdempotencyRecord(ctx context.Context, scope, key string) (repository.IdempotencyRecord, error) {
	record, err := s.Store.IdempotencyRecord(ctx, scope, key)
	s.barrier.wait()
	return record, err
}

type barrierUnitOfWork struct {
	repository.UnitOfWork
	store       repository.Store
	lookup      *idempotencyLookupBarrier
	txStarted   int32
	firstTxDone chan struct{}
}

func (u *barrierUnitOfWork) Store() repository.Store {
	return &barrierStore{Store: u.store, barrier: u.lookup}
}

func (u *barrierUnitOfWork) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	first := atomic.AddInt32(&u.txStarted, 1) == 1
	if !first {
		<-u.firstTxDone
	}
	err := u.UnitOfWork.WithinTx(ctx, operation)
	if first {
		close(u.firstTxDone)
	}
	return err
}

func TestConcurrentIdempotentCaseSubmission(t *testing.T) {
	f := newServiceFixture(t)
	lookupBarrier := newIdempotencyLookupBarrier()
	gatedService := service.New(&barrierUnitOfWork{
		UnitOfWork: f.database, store: f.database.Store(), lookup: lookupBarrier, firstTxDone: make(chan struct{}),
	}, f.clock, 12*time.Hour)
	input := service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Night glare reaches the east apartments",
		Description: "Residents report bright field lights through bedroom windows after sunset.", Priority: 4,
		IdempotencyKey: "concurrent-case-key",
	}
	type outcome struct {
		result service.SubmitCaseResult
		err    error
	}
	start := make(chan struct{})
	outcomes := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			result, err := gatedService.SubmitCase(context.Background(), f.liaison, input)
			outcomes <- outcome{result: result, err: err}
		}()
	}
	close(start)
	first, second := <-outcomes, <-outcomes
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent submissions errors: first=%v second=%v", first.err, second.err)
	}
	if first.result.Case.ID == "" || first.result.Case.ID != second.result.Case.ID {
		t.Fatalf("concurrent submissions returned different cases: first=%#v second=%#v", first.result, second.result)
	}
	if first.result.Replayed == second.result.Replayed {
		t.Fatalf("expected one creation and one replay: first=%#v second=%#v", first.result, second.result)
	}
	page, err := f.database.Store().ListCases(context.Background(), domain.CaseFilter{}, domain.PageRequest{Page: 1, PageSize: 20})
	if err != nil || page.Total != 1 {
		t.Fatalf("persisted cases = %#v, %v", page, err)
	}
	events, err := f.database.Store().ListCaseEvents(context.Background(), first.result.Case.ID)
	if err != nil || len(events) != 1 || events[0].Type != "case.submitted" {
		t.Fatalf("case events = %#v, %v", events, err)
	}
	jobs, err := f.database.Store().ClaimJobs(context.Background(), "worker_concurrent", 10, serviceNow, serviceNow.Add(time.Hour))
	if err != nil || len(jobs) != 1 || jobs[0].Topic != "case.submitted" {
		t.Fatalf("outbox jobs = %#v, %v", jobs, err)
	}
	scope := "POST:/v1/cases:user:" + f.liaison.User.ID.String()
	if _, err := f.database.Store().IdempotencyRecord(context.Background(), scope, input.IdempotencyKey); err != nil {
		t.Fatalf("idempotency record missing: %v", err)
	}
	input.Description = "A different complaint must not replay the first request."
	if _, err := f.service.SubmitCase(context.Background(), f.liaison, input); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("different payload reuse error = %v", err)
	}
}
