package service

import (
	"context"
	"fmt"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
)

func (s *Service) StartMeasurement(ctx context.Context, principal Principal, caseID domain.ID) (domain.Measurement, error) {
	if err := requireAction(principal, "measurement:create"); err != nil {
		return domain.Measurement{}, err
	}
	id, err := domain.NewID("measure")
	if err != nil {
		return domain.Measurement{}, err
	}
	now := s.clock.Now()
	measurement := domain.NewMeasurement(id, caseID, principal.User.ID, now)
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		item, err := store.CaseByID(ctx, caseID)
		if err != nil {
			return err
		}
		if item.Status != domain.CaseTriaged && item.Status != domain.CaseReopened {
			return domain.TransitionError{Entity: "light_case", From: string(item.Status), To: string(domain.CaseSurveying)}
		}
		if err := store.CreateMeasurement(ctx, measurement); err != nil {
			return err
		}
		before := item.Version
		if err := item.Transition(domain.CaseSurveying, now); err != nil {
			return err
		}
		if err := store.UpdateCase(ctx, item, before); err != nil {
			return err
		}
		event, err := newCaseEvent(caseID, principal.User.ID, "measurement.started", map[string]string{"measurement_id": measurement.ID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendCaseEvent(ctx, event)
	})
	return measurement, err
}

type AddReadingInput struct {
	MeasurementID domain.ID
	Position      string
	Lux           float64
	MeasuredAt    string
	Sequence      int
}

func (s *Service) AddReading(ctx context.Context, principal Principal, input AddReadingInput) (domain.MeasurementReading, error) {
	if err := requireAction(principal, "measurement:create"); err != nil {
		return domain.MeasurementReading{}, err
	}
	measuredAt := s.clock.Now()
	if input.MeasuredAt != "" {
		parsed, parseErr := time.Parse(time.RFC3339, input.MeasuredAt)
		if parseErr != nil {
			return domain.MeasurementReading{}, domain.FieldError{Field: "measured_at", Message: "must be RFC3339"}
		}
		measuredAt = parsed
	}
	id, err := domain.NewID("reading")
	if err != nil {
		return domain.MeasurementReading{}, err
	}
	reading, err := domain.NewReading(id, input.MeasurementID, input.Position, input.Lux, measuredAt, input.Sequence)
	if err != nil {
		return domain.MeasurementReading{}, err
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		measurement, err := store.MeasurementByID(ctx, input.MeasurementID)
		if err != nil {
			return err
		}
		if measurement.InspectorID != principal.User.ID && principal.User.Role != domain.RoleAdmin {
			return domain.ErrForbidden
		}
		if measurement.Status != domain.MeasurementDraft {
			return domain.TransitionError{Entity: "measurement", From: string(measurement.Status), To: "reading_added"}
		}
		return store.AddReading(ctx, reading)
	})
	return reading, err
}

func (s *Service) PublishMeasurement(ctx context.Context, principal Principal, measurementID domain.ID) (domain.Measurement, error) {
	if err := requireAction(principal, "measurement:publish"); err != nil {
		return domain.Measurement{}, err
	}
	now := s.clock.Now()
	var published domain.Measurement
	var event domain.CaseEvent
	var job domain.OutboxJob
	err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		measurement, err := store.MeasurementByID(ctx, measurementID)
		if err != nil {
			return err
		}
		if measurement.InspectorID != principal.User.ID && principal.User.Role != domain.RoleAdmin {
			return domain.ErrForbidden
		}
		readings, err := store.ListReadings(ctx, measurementID)
		if err != nil {
			return err
		}
		previousMeasurementVersion := measurement.Version
		if err := measurement.Publish(readings, now); err != nil {
			return err
		}
		if err := store.UpdateMeasurement(ctx, measurement, previousMeasurementVersion); err != nil {
			return err
		}
		item, err := store.CaseByID(ctx, measurement.CaseID)
		if err != nil {
			return err
		}
		if item.Status != domain.CaseSurveying {
			return domain.TransitionError{Entity: "light_case", From: string(item.Status), To: string(domain.CaseMitigationPlanned)}
		}
		previousCaseVersion := item.Version
		if err := item.Transition(domain.CaseMitigationPlanned, now); err != nil {
			return err
		}
		if err := store.UpdateCase(ctx, item, previousCaseVersion); err != nil {
			return err
		}
		event, err = newCaseEvent(item.ID, principal.User.ID, "measurement.published", map[string]string{"measurement_id": measurement.ID.String(), "summary_lux": fmt.Sprintf("%.2f", measurement.SummaryLux)}, requestID(ctx), now)
		if err != nil {
			return err
		}
		job, err = newJob("measurement.published", item.ID, map[string]any{"case_id": item.ID, "measurement_id": measurement.ID, "summary_lux": measurement.SummaryLux}, now)
		if err != nil {
			return err
		}
		published = measurement
		return nil
	})
	if err != nil {
		return published, err
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		if err := store.AppendCaseEvent(ctx, event); err != nil {
			return err
		}
		return store.EnqueueJob(ctx, job)
	})
	return published, err
}
