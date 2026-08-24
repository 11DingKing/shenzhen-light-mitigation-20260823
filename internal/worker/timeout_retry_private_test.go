package worker

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/clock"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/storage/sqlite"
)

func TestTimedOutNotificationReleasesLeaseForRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.db")
	database, err := sqlite.Open(context.Background(), "file:"+filepath.ToSlash(path)+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	store := database.Store()
	created := time.Now().UTC()
	jobs := []domain.OutboxJob{
		{ID: "job_dead", Topic: "case.submitted", AggregateID: "case_dead", Payload: []byte(`{"case_id":"case_dead","zone_id":"zone_001"}`), Status: domain.JobPending, AvailableAt: created, MaxAttempts: 3, CreatedAt: created, UpdatedAt: created},
		{ID: "job_success", Topic: "case.submitted", AggregateID: "case_success", Payload: []byte(`{"case_id":"case_success","zone_id":"zone_001"}`), Status: domain.JobPending, AvailableAt: created, MaxAttempts: 3, CreatedAt: created, UpdatedAt: created},
		{ID: "job_timeout", Topic: "case.submitted", AggregateID: "case_timeout", Payload: []byte(`{"case_id":"case_timeout","zone_id":"zone_001"}`), Status: domain.JobPending, AvailableAt: created, MaxAttempts: 3, CreatedAt: created, UpdatedAt: created},
	}
	for _, job := range jobs {
		if err := store.EnqueueJob(context.Background(), job); err != nil {
			t.Fatal(err)
		}
	}

	runner, err := New(store, handlerFunc(func(ctx context.Context, job domain.OutboxJob) error {
		switch job.ID {
		case "job_dead":
			return PermanentError{Cause: context.Canceled}
		case "job_timeout":
			<-ctx.Done()
			return ctx.Err()
		default:
			return nil
		}
	}), clock.System{}, discardLogger(), Config{BatchSize: 3, Concurrency: 1, Lease: 400 * time.Millisecond, JobTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.runBatch(context.Background()); err != nil {
		t.Fatal(err)
	}

	probeAt := time.Now().UTC().Add(600 * time.Millisecond)
	claimed, err := store.ClaimJobs(context.Background(), "probe", 10, probeAt, probeAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("completed or dead jobs, or timed-out job before backoff, were claimable: %#v", claimed)
	}

	retryProbe := time.Now().UTC().Add(700 * time.Millisecond)
	claimed, err = store.ClaimJobs(context.Background(), "probe", 10, retryProbe, retryProbe.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].ID != "job_timeout" || claimed[0].Attempt != 2 || claimed[0].LastError != context.DeadlineExceeded.Error() {
		t.Fatalf("timed-out notification retry = %#v", claimed)
	}
}
