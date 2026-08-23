package worker

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/clock"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
)

type shutdownDurabilityStore struct {
	mu         sync.Mutex
	jobs       map[domain.ID]domain.OutboxJob
	deliveries map[domain.ID]int
}

func newShutdownDurabilityStore(job domain.OutboxJob) *shutdownDurabilityStore {
	return &shutdownDurabilityStore{
		jobs:       map[domain.ID]domain.OutboxJob{job.ID: job.Clone()},
		deliveries: make(map[domain.ID]int),
	}
}

func (s *shutdownDurabilityStore) EnqueueJob(_ context.Context, job domain.OutboxJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[job.ID]; exists {
		return domain.ErrConflict
	}
	s.jobs[job.ID] = job.Clone()
	return nil
}

func (s *shutdownDurabilityStore) ClaimJobs(ctx context.Context, workerID domain.ID, limit int, now, leaseUntil time.Time) ([]domain.OutboxJob, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	claimed := make([]domain.OutboxJob, 0, limit)
	for id, job := range s.jobs {
		if len(claimed) >= limit || !job.Claimable(now) {
			continue
		}
		owner := workerID
		lease := leaseUntil
		job.Status = domain.JobRunning
		job.WorkerID = &owner
		job.LeaseExpiresAt = &lease
		job.Attempt++
		job.UpdatedAt = now
		s.jobs[id] = job.Clone()
		claimed = append(claimed, job.Clone())
	}
	return claimed, nil
}

func (s *shutdownDurabilityStore) CompleteJob(ctx context.Context, id, workerID domain.ID, now time.Time) error {
	return s.finish(ctx, id, workerID, domain.JobDone, "", now, now)
}

func (s *shutdownDurabilityStore) RetryJob(ctx context.Context, id, workerID domain.ID, message string, availableAt, now time.Time) error {
	return s.finish(ctx, id, workerID, domain.JobPending, message, availableAt, now)
}

func (s *shutdownDurabilityStore) DeadJob(ctx context.Context, id, workerID domain.ID, message string, now time.Time) error {
	return s.finish(ctx, id, workerID, domain.JobDead, message, now, now)
}

func (s *shutdownDurabilityStore) finish(ctx context.Context, id, workerID domain.ID, status domain.JobStatus, message string, availableAt, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, exists := s.jobs[id]
	if !exists || job.Status != domain.JobRunning || job.WorkerID == nil || *job.WorkerID != workerID {
		return domain.ErrLeaseLost
	}
	job.Status, job.WorkerID, job.LeaseExpiresAt = status, nil, nil
	job.LastError, job.AvailableAt, job.UpdatedAt = message, availableAt, now
	s.jobs[id] = job.Clone()
	return nil
}

func (s *shutdownDurabilityStore) snapshot(id domain.ID) domain.OutboxJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id].Clone()
}

func (s *shutdownDurabilityStore) recordDelivery(id domain.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveries[id]++
}

func (s *shutdownDurabilityStore) deliveryCount(id domain.ID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deliveries[id]
}

func shutdownJob() domain.OutboxJob {
	when := time.Date(2026, 8, 20, 13, 0, 0, 0, time.UTC)
	return domain.OutboxJob{
		ID: "job_shutdown", Topic: "measurement.published", AggregateID: "case_shutdown",
		Payload: []byte(`{"case_id":"case_shutdown","measurement_id":"measurement_shutdown","summary_lux":26.5}`),
		Status:  domain.JobPending, AvailableAt: when, MaxAttempts: 3, CreatedAt: when, UpdatedAt: when,
	}
}

func shutdownLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestShutdownCancellationPersistsOutboxOutcome(t *testing.T) {
	t.Run("completed delivery is not replayed after shutdown", func(t *testing.T) {
		job := shutdownJob()
		store := newShutdownDurabilityStore(job)
		manual := clock.NewManual(job.CreatedAt)
		delivered := make(chan struct{})
		var once sync.Once
		var calls int
		var callsMu sync.Mutex
		handler := handlerFunc(func(ctx context.Context, current domain.OutboxJob) error {
			store.recordDelivery(current.ID)
			callsMu.Lock()
			calls++
			first := calls == 1
			callsMu.Unlock()
			once.Do(func() { close(delivered) })
			if first {
				<-ctx.Done()
			}
			return nil
		})
		runner, err := New(store, handler, manual, shutdownLogger(), Config{Lease: time.Second, JobTimeout: 10 * time.Second, BatchSize: 1, Concurrency: 1})
		if err != nil {
			t.Fatal(err)
		}
		parent, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- runner.runBatch(parent) }()
		<-delivered
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		manual.Advance(2 * time.Second)
		if err := runner.runBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		stored := store.snapshot(job.ID)
		if stored.Status != domain.JobDone || stored.WorkerID != nil || stored.LeaseExpiresAt != nil {
			t.Fatalf("shutdown completion left job %#v", stored)
		}
		if got := store.deliveryCount(job.ID); got != 1 {
			t.Fatalf("notification deliveries = %d, want 1", got)
		}
	})

	t.Run("cancelled delivery is retried with backoff", func(t *testing.T) {
		job := shutdownJob()
		store := newShutdownDurabilityStore(job)
		manual := clock.NewManual(job.CreatedAt)
		started := make(chan struct{})
		var once sync.Once
		var calls int
		var callsMu sync.Mutex
		handler := handlerFunc(func(ctx context.Context, current domain.OutboxJob) error {
			callsMu.Lock()
			calls++
			first := calls == 1
			callsMu.Unlock()
			if first {
				once.Do(func() { close(started) })
				<-ctx.Done()
				return ctx.Err()
			}
			store.recordDelivery(current.ID)
			return nil
		})
		runner, err := New(store, handler, manual, shutdownLogger(), Config{Lease: time.Second, JobTimeout: 10 * time.Second, BatchSize: 1, Concurrency: 1})
		if err != nil {
			t.Fatal(err)
		}
		parent, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- runner.runBatch(parent) }()
		<-started
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		stored := store.snapshot(job.ID)
		if stored.Status != domain.JobPending || stored.WorkerID != nil || stored.LeaseExpiresAt != nil {
			t.Fatalf("cancelled delivery state = %#v", stored)
		}
		if stored.LastError != context.Canceled.Error() || !stored.AvailableAt.Equal(job.CreatedAt.Add(time.Second)) {
			t.Fatalf("retry metadata = %#v", stored)
		}
		manual.Advance(time.Second)
		if err := runner.runBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		stored = store.snapshot(job.ID)
		if stored.Status != domain.JobDone || store.deliveryCount(job.ID) != 1 {
			t.Fatalf("recovered delivery = %#v, deliveries=%d", stored, store.deliveryCount(job.ID))
		}
	})

	t.Run("normal delivery completes once", func(t *testing.T) {
		job := shutdownJob()
		store := newShutdownDurabilityStore(job)
		runner, err := New(store, handlerFunc(func(_ context.Context, current domain.OutboxJob) error {
			store.recordDelivery(current.ID)
			return nil
		}), clock.NewManual(job.CreatedAt), shutdownLogger(), Config{BatchSize: 1, Concurrency: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := runner.runBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		stored := store.snapshot(job.ID)
		if stored.Status != domain.JobDone || store.deliveryCount(job.ID) != 1 {
			t.Fatalf("normal delivery = %#v, deliveries=%d", stored, store.deliveryCount(job.ID))
		}
	})
}
