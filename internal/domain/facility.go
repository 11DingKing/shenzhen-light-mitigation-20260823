package domain

import (
	"math"
	"strings"
	"time"
)

type FacilityStatus string

const (
	FacilityActive     FacilityStatus = "active"
	FacilityRestricted FacilityStatus = "restricted"
	FacilitySuspended  FacilityStatus = "suspended"
)

type Facility struct {
	ID           ID
	Name         string
	OperatorID   ID
	Address      string
	Timezone     string
	Status       FacilityStatus
	Latitude     float64
	Longitude    float64
	CutoffMinute int
	Version      int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func NewFacility(id ID, name string, operatorID ID, address, timezone string, cutoffMinute int, now time.Time) (Facility, error) {
	name = strings.TrimSpace(name)
	address = strings.TrimSpace(address)
	if len(name) < 3 || len(name) > 120 {
		return Facility{}, FieldError{Field: "name", Message: "must contain 3 to 120 characters"}
	}
	if address == "" {
		return Facility{}, FieldError{Field: "address", Message: "is required"}
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return Facility{}, FieldError{Field: "timezone", Message: "is invalid"}
	}
	if cutoffMinute < 0 || cutoffMinute >= 24*60 {
		return Facility{}, FieldError{Field: "cutoff_minute", Message: "must be within a day"}
	}
	now = now.UTC()
	return Facility{ID: id, Name: name, OperatorID: operatorID, Address: address, Timezone: timezone, Status: FacilityActive, CutoffMinute: cutoffMinute, Version: 1, CreatedAt: now, UpdatedAt: now}, nil
}

func (f *Facility) SetCutoff(minute int, expectedVersion int64, now time.Time) error {
	if minute < 0 || minute >= 24*60 {
		return FieldError{Field: "cutoff_minute", Message: "must be within a day"}
	}
	if f.Version != expectedVersion {
		return VersionConflictError{Entity: "facility", Expected: expectedVersion, Actual: f.Version}
	}
	f.CutoffMinute = minute
	f.Version++
	f.UpdatedAt = now.UTC()
	return nil
}

type ResidentialZone struct {
	ID             ID
	Name           string
	Address        string
	ContactUserID  ID
	WindowCount    int
	SensitivityLux float64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func NewResidentialZone(id ID, name, address string, contact ID, windowCount int, sensitivityLux float64, now time.Time) (ResidentialZone, error) {
	name = strings.TrimSpace(name)
	address = strings.TrimSpace(address)
	if len(name) < 2 || len(name) > 120 {
		return ResidentialZone{}, FieldError{Field: "name", Message: "must contain 2 to 120 characters"}
	}
	if address == "" {
		return ResidentialZone{}, FieldError{Field: "address", Message: "is required"}
	}
	if windowCount <= 0 {
		return ResidentialZone{}, FieldError{Field: "window_count", Message: "must be positive"}
	}
	if math.IsNaN(sensitivityLux) || math.IsInf(sensitivityLux, 0) || sensitivityLux <= 0 || sensitivityLux > 1000 {
		return ResidentialZone{}, FieldError{Field: "sensitivity_lux", Message: "must be between 0 and 1000"}
	}
	now = now.UTC()
	return ResidentialZone{ID: id, Name: name, Address: address, ContactUserID: contact, WindowCount: windowCount, SensitivityLux: sensitivityLux, CreatedAt: now, UpdatedAt: now}, nil
}

type Fixture struct {
	ID           ID
	FacilityID   ID
	Label        string
	RowNumber    int
	Orientation  string
	Enabled      bool
	Shielded     bool
	AngleDegrees float64
	Version      int64
	UpdatedAt    time.Time
}

func NewFixture(id, facilityID ID, label string, rowNumber int, orientation string, angleDegrees float64, now time.Time) (Fixture, error) {
	label = strings.TrimSpace(label)
	orientation = strings.TrimSpace(orientation)
	if !id.Valid() || !facilityID.Valid() {
		return Fixture{}, FieldError{Field: "id", Message: "fixture and facility identifiers are required"}
	}
	if len(label) < 2 || len(label) > 80 {
		return Fixture{}, FieldError{Field: "label", Message: "must contain 2 to 80 characters"}
	}
	if rowNumber < 1 || rowNumber > 100 {
		return Fixture{}, FieldError{Field: "row_number", Message: "must be between 1 and 100"}
	}
	if len(orientation) < 2 || len(orientation) > 80 {
		return Fixture{}, FieldError{Field: "orientation", Message: "must contain 2 to 80 characters"}
	}
	if math.IsNaN(angleDegrees) || math.IsInf(angleDegrees, 0) || angleDegrees < -90 || angleDegrees > 90 {
		return Fixture{}, FieldError{Field: "angle_degrees", Message: "must be between -90 and 90"}
	}
	now = now.UTC()
	return Fixture{ID: id, FacilityID: facilityID, Label: label, RowNumber: rowNumber, Orientation: orientation, Enabled: true, AngleDegrees: angleDegrees, Version: 1, UpdatedAt: now}, nil
}

func (f Fixture) Clone() Fixture { return f }
