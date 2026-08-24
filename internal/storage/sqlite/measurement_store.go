package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
)

func (s *store) CreateMeasurement(ctx context.Context, measurement domain.Measurement) error {
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO measurements(id,case_id,inspector_id,status,started_at,published_at,summary_lux,version,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, measurement.ID, measurement.CaseID, measurement.InspectorID, measurement.Status, formatTime(measurement.StartedAt), nullableTime(measurement.PublishedAt), measurement.SummaryLux, measurement.Version, formatTime(measurement.CreatedAt), formatTime(measurement.UpdatedAt))
	return mapError("create measurement", err)
}

func scanMeasurement(row interface{ Scan(...any) error }) (domain.Measurement, error) {
	var measurement domain.Measurement
	var id, caseID, inspectorID, status, started, created, updated string
	var published sql.NullString
	if err := row.Scan(&id, &caseID, &inspectorID, &status, &started, &published, &measurement.SummaryLux, &measurement.Version, &created, &updated); err != nil {
		return domain.Measurement{}, err
	}
	measurement.ID = domain.ID(id)
	measurement.CaseID = domain.ID(caseID)
	measurement.InspectorID = domain.ID(inspectorID)
	measurement.Status = domain.MeasurementStatus(status)
	var err error
	if measurement.StartedAt, err = parseTime(started); err != nil {
		return domain.Measurement{}, err
	}
	if measurement.CreatedAt, err = parseTime(created); err != nil {
		return domain.Measurement{}, err
	}
	if measurement.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Measurement{}, err
	}
	if published.Valid {
		value, parseErr := parseTime(published.String)
		if parseErr != nil {
			return domain.Measurement{}, parseErr
		}
		measurement.PublishedAt = &value
	}
	return measurement, nil
}

const selectMeasurement = `SELECT id,case_id,inspector_id,status,started_at,published_at,summary_lux,version,created_at,updated_at FROM measurements`

func (s *store) MeasurementByID(ctx context.Context, id domain.ID) (domain.Measurement, error) {
	measurement, err := scanMeasurement(s.queryer.QueryRowContext(ctx, selectMeasurement+` WHERE id=?`, id))
	return measurement, mapError("get measurement", err)
}

func (s *store) OpenMeasurementForCase(ctx context.Context, caseID domain.ID) (domain.Measurement, error) {
	measurement, err := scanMeasurement(s.queryer.QueryRowContext(ctx, selectMeasurement+` WHERE case_id=? AND status='draft'`, caseID))
	return measurement, mapError("get open measurement", err)
}

func (s *store) UpdateMeasurement(ctx context.Context, measurement domain.Measurement, expectedVersion int64) error {
	result, err := s.queryer.ExecContext(ctx, `
		UPDATE measurements SET status=?,published_at=?,summary_lux=?,version=?,updated_at=?
		WHERE id=? AND version=?`, measurement.Status, nullableTime(measurement.PublishedAt), measurement.SummaryLux, measurement.Version, formatTime(measurement.UpdatedAt), measurement.ID, expectedVersion)
	if err != nil {
		return mapError("update measurement", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return domain.VersionConflictError{Entity: "measurement", Expected: expectedVersion, Actual: measurement.Version}
	}
	return nil
}

func (s *store) AddReading(ctx context.Context, reading domain.MeasurementReading) error {
	var status string
	if err := s.queryer.QueryRowContext(ctx, `SELECT status FROM measurements WHERE id=?`, reading.MeasurementID).Scan(&status); err != nil {
		return mapError("check measurement before reading", err)
	}
	if status != string(domain.MeasurementDraft) {
		return domain.TransitionError{Entity: "measurement", From: status, To: "add_reading"}
	}
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO measurement_readings(id,measurement_id,position,lux,measured_at,sequence)
		VALUES(?,?,?,?,?,?)`, reading.ID, reading.MeasurementID, reading.Position, reading.Lux, formatTime(reading.MeasuredAt), reading.Sequence)
	return mapError("add measurement reading", err)
}

func (s *store) ListReadings(ctx context.Context, measurementID domain.ID) ([]domain.MeasurementReading, error) {
	rows, err := s.queryer.QueryContext(ctx, `
		SELECT id,measurement_id,position,lux,measured_at,sequence
		FROM measurement_readings WHERE measurement_id=? ORDER BY sequence,id`, measurementID)
	if err != nil {
		return nil, mapError("list measurement readings", err)
	}
	defer rows.Close()
	readings := make([]domain.MeasurementReading, 0)
	for rows.Next() {
		var reading domain.MeasurementReading
		var id, ownerID, measured string
		if err := rows.Scan(&id, &ownerID, &reading.Position, &reading.Lux, &measured, &reading.Sequence); err != nil {
			return nil, fmt.Errorf("scan measurement reading: %w", err)
		}
		reading.ID, reading.MeasurementID = domain.ID(id), domain.ID(ownerID)
		reading.MeasuredAt, err = parseTime(measured)
		if err != nil {
			return nil, err
		}
		readings = append(readings, reading)
	}
	return domain.CloneReadings(readings), rows.Err()
}
