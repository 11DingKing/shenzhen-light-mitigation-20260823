package domain

import (
	"math"
	"sort"
	"strings"
	"time"
)

type MeasurementStatus string

const (
	MeasurementDraft     MeasurementStatus = "draft"
	MeasurementPublished MeasurementStatus = "published"
	MeasurementCancelled MeasurementStatus = "cancelled"
)

type Measurement struct {
	ID          ID
	CaseID      ID
	InspectorID ID
	Status      MeasurementStatus
	StartedAt   time.Time
	PublishedAt *time.Time
	SummaryLux  float64
	Version     int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type MeasurementReading struct {
	ID            ID
	MeasurementID ID
	Position      string
	Lux           float64
	MeasuredAt    time.Time
	Sequence      int
}

func NewMeasurement(id, caseID, inspectorID ID, now time.Time) Measurement {
	now = now.UTC()
	return Measurement{ID: id, CaseID: caseID, InspectorID: inspectorID, Status: MeasurementDraft, StartedAt: now, Version: 1, CreatedAt: now, UpdatedAt: now}
}

func NewReading(id, measurementID ID, position string, lux float64, measuredAt time.Time, sequence int) (MeasurementReading, error) {
	position = strings.TrimSpace(position)
	if len(position) < 2 || len(position) > 160 {
		return MeasurementReading{}, FieldError{Field: "position", Message: "must contain 2 to 160 characters"}
	}
	if math.IsNaN(lux) || math.IsInf(lux, 0) || lux < 0 || lux > 200000 {
		return MeasurementReading{}, FieldError{Field: "lux", Message: "is outside the supported range"}
	}
	if sequence <= 0 {
		return MeasurementReading{}, FieldError{Field: "sequence", Message: "must be positive"}
	}
	return MeasurementReading{ID: id, MeasurementID: measurementID, Position: position, Lux: lux, MeasuredAt: measuredAt.UTC(), Sequence: sequence}, nil
}

func (m *Measurement) Publish(readings []MeasurementReading, now time.Time) error {
	if m.Status != MeasurementDraft {
		return TransitionError{Entity: "measurement", From: string(m.Status), To: string(MeasurementPublished)}
	}
	if len(readings) < 3 {
		return FieldError{Field: "readings", Message: "at least three readings are required"}
	}
	seen := make(map[int]struct{}, len(readings))
	values := make([]float64, 0, len(readings))
	for _, reading := range readings {
		if reading.MeasurementID != m.ID {
			return FieldError{Field: "readings", Message: "contains another measurement"}
		}
		if _, exists := seen[reading.Sequence]; exists {
			return ConflictError{Resource: "measurement_reading", Reason: "duplicate sequence"}
		}
		seen[reading.Sequence] = struct{}{}
		values = append(values, reading.Lux)
	}
	sort.Float64s(values)
	trim := 0
	if len(values) >= 5 {
		trim = 1
	}
	var total float64
	for _, value := range values[trim : len(values)-trim] {
		total += value
	}
	m.SummaryLux = total / float64(len(values)-2*trim)
	m.Status = MeasurementPublished
	published := now.UTC()
	m.PublishedAt = &published
	m.Version++
	m.UpdatedAt = published
	return nil
}

func CloneReadings(readings []MeasurementReading) []MeasurementReading {
	return append([]MeasurementReading(nil), readings...)
}
