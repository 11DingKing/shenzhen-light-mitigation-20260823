package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/clock"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

func TestMeasurementPublishFailureKeepsWorkflowAtomic(t *testing.T) {
	database, _ := openTestDatabase(t)
	set := seedFixtureSet(t, database)
	ctx := context.Background()
	store := database.Store()

	item := makeCase(t, "case_measurement_atomicity", set, storageNow, 4)
	if err := store.CreateCase(ctx, item); err != nil {
		t.Fatal(err)
	}
	previousCaseVersion := item.Version
	if err := item.Assign(set.officer.ID, previousCaseVersion, storageNow); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateCase(ctx, item, previousCaseVersion); err != nil {
		t.Fatal(err)
	}
	previousCaseVersion = item.Version
	if err := item.Transition(domain.CaseSurveying, storageNow); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateCase(ctx, item, previousCaseVersion); err != nil {
		t.Fatal(err)
	}

	measurement := domain.NewMeasurement("measurement_atomicity", item.ID, set.inspector.ID, storageNow)
	if err := store.CreateMeasurement(ctx, measurement); err != nil {
		t.Fatal(err)
	}
	readingIDs := []domain.ID{"reading_atomicity_1", "reading_atomicity_2", "reading_atomicity_3"}
	positions := []string{"north window", "east window", "south window"}
	for sequence, lux := range []float64{12, 20, 28} {
		reading, err := domain.NewReading(
			readingIDs[sequence],
			measurement.ID,
			positions[sequence],
			lux,
			storageNow.Add(time.Duration(sequence)*time.Minute),
			sequence+1,
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AddReading(ctx, reading); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := database.db.ExecContext(ctx, `
		CREATE TRIGGER reject_measurement_publish_event
		BEFORE INSERT ON case_events
		WHEN NEW.event_type = 'measurement.published'
		BEGIN
			SELECT RAISE(ABORT, 'measurement publication event unavailable');
		END`); err != nil {
		t.Fatal(err)
	}

	manual := clock.NewManual(storageNow)
	svc := service.New(database, manual, time.Hour)
	principal := service.Principal{User: set.inspector}
	if _, err := svc.PublishMeasurement(ctx, principal, measurement.ID); err == nil {
		t.Fatal("PublishMeasurement succeeded while event persistence was rejected")
	}

	failedMeasurement, err := store.MeasurementByID(ctx, measurement.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failedMeasurement.Status != domain.MeasurementDraft || failedMeasurement.SummaryLux != 0 {
		t.Fatalf("failed publication changed measurement: %#v", failedMeasurement)
	}
	failedCase, err := store.CaseByID(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failedCase.Status != domain.CaseSurveying {
		t.Fatalf("failed publication changed case status: %#v", failedCase)
	}
	failedEvents, err := store.ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(failedEvents) != 0 {
		t.Fatalf("failed publication left case events: %#v", failedEvents)
	}
	var failedJobs int
	if err := database.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_jobs WHERE topic=? AND aggregate_id=?`, "measurement.published", item.ID).Scan(&failedJobs); err != nil {
		t.Fatal(err)
	}
	if failedJobs != 0 {
		t.Fatalf("failed publication left notification jobs: %d", failedJobs)
	}

	if _, err := database.db.ExecContext(ctx, `DROP TRIGGER reject_measurement_publish_event`); err != nil {
		t.Fatal(err)
	}
	published, err := svc.PublishMeasurement(ctx, principal, measurement.ID)
	if err != nil {
		t.Fatalf("retry PublishMeasurement() error = %v", err)
	}
	if published.Status != domain.MeasurementPublished || published.SummaryLux != 20 {
		t.Fatalf("retry publication = %#v", published)
	}
	retriedMeasurement, err := store.MeasurementByID(ctx, measurement.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retriedMeasurement.Status != domain.MeasurementPublished || retriedMeasurement.SummaryLux != 20 {
		t.Fatalf("stored retry measurement = %#v", retriedMeasurement)
	}
	retriedCase, err := store.CaseByID(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retriedCase.Status != domain.CaseMitigationPlanned {
		t.Fatalf("stored retry case = %#v", retriedCase)
	}
	retriedEvents, err := store.ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(retriedEvents) != 1 || retriedEvents[0].Type != "measurement.published" {
		t.Fatalf("retry case events = %#v", retriedEvents)
	}
	var retryJobs int
	if err := database.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_jobs WHERE topic=? AND aggregate_id=?`, "measurement.published", item.ID).Scan(&retryJobs); err != nil {
		t.Fatal(err)
	}
	if retryJobs != 1 {
		t.Fatalf("retry notification jobs = %d", retryJobs)
	}
}
