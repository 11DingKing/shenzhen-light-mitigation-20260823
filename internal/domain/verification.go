package domain

import (
	"math"
	"strings"
	"time"
)

type VerificationStatus string

const (
	VerificationOpen   VerificationStatus = "open"
	VerificationPassed VerificationStatus = "passed"
	VerificationFailed VerificationStatus = "failed"
)

type VerificationRound struct {
	ID             ID
	CaseID         ID
	PlanID         ID
	InspectorID    ID
	Status         VerificationStatus
	ObservedMaxLux float64
	ResidentAgreed bool
	Notes          string
	Version        int64
	CreatedAt      time.Time
	CompletedAt    *time.Time
}

func NewVerification(id, caseID, planID, inspectorID ID, now time.Time) VerificationRound {
	return VerificationRound{ID: id, CaseID: caseID, PlanID: planID, InspectorID: inspectorID, Status: VerificationOpen, Version: 1, CreatedAt: now.UTC()}
}

func (v *VerificationRound) Complete(threshold, observed float64, residentAgreed bool, notes string, now time.Time) error {
	if v.Status != VerificationOpen {
		return TransitionError{Entity: "verification_round", From: string(v.Status), To: "completed"}
	}
	if math.IsNaN(observed) || math.IsInf(observed, 0) || observed < 0 || observed > 200000 {
		return FieldError{Field: "observed_max_lux", Message: "is outside the supported range"}
	}
	notes = strings.TrimSpace(notes)
	if len(notes) > 4000 {
		return FieldError{Field: "notes", Message: "must not exceed 4000 characters"}
	}
	v.ObservedMaxLux = observed
	v.ResidentAgreed = residentAgreed
	v.Notes = notes
	if observed <= threshold && residentAgreed {
		v.Status = VerificationPassed
	} else {
		v.Status = VerificationFailed
	}
	v.Version++
	completed := now.UTC()
	v.CompletedAt = &completed
	return nil
}

func (v VerificationRound) Clone() VerificationRound {
	copyRound := v
	if v.CompletedAt != nil {
		completed := *v.CompletedAt
		copyRound.CompletedAt = &completed
	}
	return copyRound
}
