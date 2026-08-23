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
)

type measurementReadGateStore struct {
	repository.Store
	measurementID domain.ID
	started       chan struct{}
	release       chan struct{}
	once          sync.Once
}

func (s *measurementReadGateStore) MeasurementByID(ctx context.Context, id domain.ID) (domain.Measurement, error) {
	measurement, err := s.Store.MeasurementByID(ctx, id)
	if err == nil && id == s.measurementID && measurement.Status == domain.MeasurementDraft {
		s.once.Do(func() { close(s.started) })
		<-s.release
	}
	return measurement, err
}

type measurementReadGateUOW struct {
	base  repository.UnitOfWork
	store repository.Store
}

func (u *measurementReadGateUOW) Store() repository.Store { return u.store }

func (u *measurementReadGateUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.base.WithinTx(ctx, operation)
}

func TestConcurrentMeasurementPublishKeepsReadingsFrozen(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	measurement, err := f.service.StartMeasurement(context.Background(), f.inspector, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for sequence, lux := range []float64{24, 28, 32} {
		if _, err := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{MeasurementID: measurement.ID, Position: "window-" + string(rune('1'+sequence)), Lux: lux, Sequence: sequence + 1}); err != nil {
			t.Fatal(err)
		}
	}

	gate := &measurementReadGateStore{Store: f.database.Store(), measurementID: measurement.ID, started: make(chan struct{}), release: make(chan struct{})}
	f.service = service.New(&measurementReadGateUOW{base: f.database, store: gate}, f.clock, 12*time.Hour)
	addResult := make(chan error, 1)
	go func() {
		_, addErr := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{MeasurementID: measurement.ID, Position: "window-4", Lux: 40, Sequence: 4})
		addResult <- addErr
	}()
	select {
	case <-gate.started:
	case <-time.After(5 * time.Second):
		t.Fatal("reading request did not reach its draft snapshot")
	}

	published, err := f.service.PublishMeasurement(context.Background(), f.inspector, measurement.ID)
	if err != nil {
		t.Fatalf("PublishMeasurement() error = %v", err)
	}
	if published.Status != domain.MeasurementPublished || published.SummaryLux != 28 {
		t.Fatalf("published measurement = %#v", published)
	}
	close(gate.release)
	if err := <-addResult; !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("late AddReading() error = %v", err)
	}
	readings, err := f.database.Store().ListReadings(context.Background(), measurement.ID)
	if err != nil || len(readings) != 3 {
		t.Fatalf("published reading set = %#v, %v", readings, err)
	}

	ordered := newServiceFixture(t)
	orderedItem := ordered.submitAndAssign(t)
	orderedMeasurement, err := ordered.service.StartMeasurement(context.Background(), ordered.inspector, orderedItem.ID)
	if err != nil {
		t.Fatal(err)
	}
	for sequence, lux := range []float64{24, 28, 32, 40} {
		if _, err := ordered.service.AddReading(context.Background(), ordered.inspector, service.AddReadingInput{MeasurementID: orderedMeasurement.ID, Position: "ordered-window", Lux: lux, Sequence: sequence + 1}); err != nil {
			t.Fatal(err)
		}
	}
	orderedPublished, err := ordered.service.PublishMeasurement(context.Background(), ordered.inspector, orderedMeasurement.ID)
	if err != nil || orderedPublished.SummaryLux != 31 {
		t.Fatalf("ordered publish = %#v, %v", orderedPublished, err)
	}
}
