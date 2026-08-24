package domain

import (
	"math"
	"strings"
	"time"
)

type PlanStatus string

const (
	PlanDraft            PlanStatus = "draft"
	PlanOperatorAccepted PlanStatus = "operator_accepted"
	PlanApproved         PlanStatus = "approved"
	PlanExecuting        PlanStatus = "executing"
	PlanCompleted        PlanStatus = "completed"
	PlanRejected         PlanStatus = "rejected"
)

type MitigationPlan struct {
	ID             ID
	CaseID         ID
	MeasurementID  ID
	CreatedBy      ID
	Status         PlanStatus
	Description    string
	CutoffMinute   int
	ExpectedMaxLux float64
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ApprovedAt     *time.Time
}

func NewMitigationPlan(id, caseID, measurementID, createdBy ID, description string, cutoffMinute int, maxLux float64, now time.Time) (MitigationPlan, error) {
	description = strings.TrimSpace(description)
	if len(description) < 12 || len(description) > 4000 {
		return MitigationPlan{}, FieldError{Field: "description", Message: "must contain 12 to 4000 characters"}
	}
	if cutoffMinute < 0 || cutoffMinute >= 24*60 {
		return MitigationPlan{}, FieldError{Field: "cutoff_minute", Message: "must be within a day"}
	}
	if math.IsNaN(maxLux) || math.IsInf(maxLux, 0) || maxLux <= 0 || maxLux > 1000 {
		return MitigationPlan{}, FieldError{Field: "expected_max_lux", Message: "must be between 0 and 1000"}
	}
	now = now.UTC()
	return MitigationPlan{ID: id, CaseID: caseID, MeasurementID: measurementID, CreatedBy: createdBy, Status: PlanDraft, Description: description, CutoffMinute: cutoffMinute, ExpectedMaxLux: maxLux, Version: 1, CreatedAt: now, UpdatedAt: now}, nil
}

func (p *MitigationPlan) AcceptOperator(now time.Time) error {
	if p.Status != PlanDraft {
		return TransitionError{Entity: "mitigation_plan", From: string(p.Status), To: string(PlanOperatorAccepted)}
	}
	p.Status = PlanOperatorAccepted
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *MitigationPlan) Approve(now time.Time) error {
	if p.Status != PlanOperatorAccepted {
		return TransitionError{Entity: "mitigation_plan", From: string(p.Status), To: string(PlanApproved)}
	}
	p.Status = PlanApproved
	p.Version++
	p.UpdatedAt = now.UTC()
	approved := now.UTC()
	p.ApprovedAt = &approved
	return nil
}

func (p *MitigationPlan) BeginExecution(now time.Time) error {
	if p.Status != PlanApproved {
		return TransitionError{Entity: "mitigation_plan", From: string(p.Status), To: string(PlanExecuting)}
	}
	p.Status = PlanExecuting
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *MitigationPlan) Complete(now time.Time) error {
	if p.Status != PlanExecuting && p.Status != PlanApproved {
		return TransitionError{Entity: "mitigation_plan", From: string(p.Status), To: string(PlanCompleted)}
	}
	p.Status = PlanCompleted
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

type FixtureActionType string

const (
	ActionInstallShield  FixtureActionType = "install_shield"
	ActionAdjustAngle    FixtureActionType = "adjust_angle"
	ActionDisableRow     FixtureActionType = "disable_row"
	ActionScheduleCutoff FixtureActionType = "schedule_cutoff"
)

type ActionStatus string

const (
	ActionPending   ActionStatus = "pending"
	ActionClaimed   ActionStatus = "claimed"
	ActionCompleted ActionStatus = "completed"
	ActionFailed    ActionStatus = "failed"
)

type FixtureAction struct {
	ID             ID
	PlanID         ID
	FixtureID      ID
	Type           FixtureActionType
	Status         ActionStatus
	TargetValue    string
	WorkerID       *ID
	LeaseExpiresAt *time.Time
	Attempt        int
	LastError      string
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (a FixtureAction) LeaseActive(now time.Time) bool {
	return a.Status == ActionClaimed && a.LeaseExpiresAt != nil && now.UTC().Before(a.LeaseExpiresAt.UTC())
}

func (a FixtureAction) Clone() FixtureAction {
	copyAction := a
	if a.WorkerID != nil {
		worker := *a.WorkerID
		copyAction.WorkerID = &worker
	}
	if a.LeaseExpiresAt != nil {
		lease := *a.LeaseExpiresAt
		copyAction.LeaseExpiresAt = &lease
	}
	return copyAction
}
