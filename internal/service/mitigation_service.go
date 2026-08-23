package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
)

type ProposePlanInput struct {
	CaseID         domain.ID
	MeasurementID  domain.ID
	Description    string
	CutoffMinute   int
	ExpectedMaxLux float64
	Actions        []ProposedAction
}

type ProposedAction struct {
	FixtureID   domain.ID
	Type        domain.FixtureActionType
	TargetValue string
}

type PlanResult struct {
	Plan    domain.MitigationPlan
	Actions []domain.FixtureAction
}

func (s *Service) ProposePlan(ctx context.Context, principal Principal, input ProposePlanInput) (PlanResult, error) {
	if err := requireAction(principal, "plan:propose"); err != nil {
		return PlanResult{}, err
	}
	if len(input.Actions) == 0 || len(input.Actions) > 200 {
		return PlanResult{}, domain.FieldError{Field: "actions", Message: "must contain 1 to 200 items"}
	}
	planID, err := domain.NewID("plan")
	if err != nil {
		return PlanResult{}, err
	}
	now := s.clock.Now()
	plan, err := domain.NewMitigationPlan(planID, input.CaseID, input.MeasurementID, principal.User.ID, input.Description, input.CutoffMinute, input.ExpectedMaxLux, now)
	if err != nil {
		return PlanResult{}, err
	}
	actions := make([]domain.FixtureAction, 0, len(input.Actions))
	seen := make(map[string]struct{}, len(input.Actions))
	for index, proposed := range input.Actions {
		key := proposed.FixtureID.String() + ":" + string(proposed.Type)
		if _, exists := seen[key]; exists {
			return PlanResult{}, domain.FieldError{Field: "actions", Message: "contains a duplicate fixture action"}
		}
		seen[key] = struct{}{}
		if err := validateAction(proposed); err != nil {
			return PlanResult{}, fmt.Errorf("actions[%d]: %w", index, err)
		}
		if proposed.Type == domain.ActionScheduleCutoff && strings.TrimSpace(proposed.TargetValue) != strconv.Itoa(input.CutoffMinute) {
			return PlanResult{}, domain.FieldError{Field: "actions", Message: "scheduled cutoff must match the mitigation plan cutoff"}
		}
		id, err := domain.NewID("action")
		if err != nil {
			return PlanResult{}, err
		}
		actions = append(actions, domain.FixtureAction{ID: id, PlanID: plan.ID, FixtureID: proposed.FixtureID, Type: proposed.Type, Status: domain.ActionPending, TargetValue: strings.TrimSpace(proposed.TargetValue), Version: 1, CreatedAt: now, UpdatedAt: now})
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		item, err := store.CaseByID(ctx, input.CaseID)
		if err != nil {
			return err
		}
		if item.Status != domain.CaseMitigationPlanned {
			return domain.TransitionError{Entity: "light_case", From: string(item.Status), To: "plan_proposed"}
		}
		facility, err := store.FacilityByID(ctx, item.FacilityID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleOperator && facility.OperatorID != principal.User.ID {
			return domain.ErrForbidden
		}
		measurement, err := store.MeasurementByID(ctx, input.MeasurementID)
		if err != nil {
			return err
		}
		if measurement.CaseID != item.ID || measurement.Status != domain.MeasurementPublished {
			return domain.ConflictError{Resource: "measurement", Reason: "must be a published measurement for this case"}
		}
		fixtures, err := store.ListFixtures(ctx, item.FacilityID)
		if err != nil {
			return err
		}
		allowedFixtures := make(map[domain.ID]bool, len(fixtures))
		for _, fixture := range fixtures {
			allowedFixtures[fixture.ID] = true
		}
		for _, action := range actions {
			if !allowedFixtures[action.FixtureID] {
				return domain.FieldError{Field: "fixture_id", Message: "does not belong to the case facility"}
			}
		}
		if err := store.CreatePlan(ctx, plan); err != nil {
			return err
		}
		if err := store.CreateActions(ctx, actions); err != nil {
			return err
		}
		event, err := newCaseEvent(item.ID, principal.User.ID, "plan.proposed", map[string]string{"plan_id": plan.ID.String(), "action_count": strconv.Itoa(len(actions))}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendCaseEvent(ctx, event)
	})
	if err != nil {
		return PlanResult{}, err
	}
	return PlanResult{Plan: plan, Actions: append([]domain.FixtureAction(nil), actions...)}, nil
}

func validateAction(action ProposedAction) error {
	if !action.FixtureID.Valid() {
		return domain.FieldError{Field: "fixture_id", Message: "is invalid"}
	}
	switch action.Type {
	case domain.ActionInstallShield:
		if strings.TrimSpace(action.TargetValue) != "installed" {
			return domain.FieldError{Field: "target_value", Message: "must be installed"}
		}
	case domain.ActionAdjustAngle:
		angle, err := strconv.ParseFloat(strings.TrimSpace(action.TargetValue), 64)
		if err != nil || angle < -90 || angle > 0 {
			return domain.FieldError{Field: "target_value", Message: "must be an angle from -90 to 0"}
		}
	case domain.ActionDisableRow:
		if strings.TrimSpace(action.TargetValue) != "disabled" {
			return domain.FieldError{Field: "target_value", Message: "must be disabled"}
		}
	case domain.ActionScheduleCutoff:
		minute, err := strconv.Atoi(strings.TrimSpace(action.TargetValue))
		if err != nil || minute < 0 || minute >= 1440 {
			return domain.FieldError{Field: "target_value", Message: "must be a minute within a day"}
		}
	default:
		return domain.FieldError{Field: "type", Message: "is unsupported"}
	}
	return nil
}

func (s *Service) AcceptPlan(ctx context.Context, principal Principal, planID domain.ID) (domain.MitigationPlan, error) {
	if err := requireAction(principal, "plan:propose"); err != nil {
		return domain.MitigationPlan{}, err
	}
	return s.changePlan(ctx, principal, planID, "plan.operator_accepted", func(plan *domain.MitigationPlan) error {
		return plan.AcceptOperator(s.clock.Now())
	})
}

func (s *Service) ApprovePlan(ctx context.Context, principal Principal, planID domain.ID) (domain.MitigationPlan, error) {
	if err := requireAction(principal, "plan:approve"); err != nil {
		return domain.MitigationPlan{}, err
	}
	return s.changePlan(ctx, principal, planID, "plan.approved", func(plan *domain.MitigationPlan) error {
		return plan.Approve(s.clock.Now())
	})
}

func (s *Service) changePlan(ctx context.Context, principal Principal, planID domain.ID, eventType string, change func(*domain.MitigationPlan) error) (domain.MitigationPlan, error) {
	now := s.clock.Now()
	var updated domain.MitigationPlan
	err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		plan, err := store.PlanByID(ctx, planID)
		if err != nil {
			return err
		}
		item, err := store.CaseByID(ctx, plan.CaseID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleOperator {
			facility, err := store.FacilityByID(ctx, item.FacilityID)
			if err != nil {
				return err
			}
			if facility.OperatorID != principal.User.ID {
				return domain.ErrForbidden
			}
		}
		before := plan.Version
		if err := change(&plan); err != nil {
			return err
		}
		if err := store.UpdatePlan(ctx, plan, before); err != nil {
			return err
		}
		event, err := newCaseEvent(item.ID, principal.User.ID, eventType, map[string]string{"plan_id": plan.ID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		if err := store.AppendCaseEvent(ctx, event); err != nil {
			return err
		}
		if plan.Status == domain.PlanApproved {
			previousCaseVersion := item.Version
			if err := item.Transition(domain.CaseExecuting, now); err != nil {
				return err
			}
			if err := store.UpdateCase(ctx, item, previousCaseVersion); err != nil {
				return err
			}
		}
		updated = plan
		return nil
	})
	return updated, err
}

func (s *Service) ClaimFixtureAction(ctx context.Context, principal Principal, actionID domain.ID) (domain.FixtureAction, error) {
	if err := requireAction(principal, "fixture:complete"); err != nil {
		return domain.FixtureAction{}, err
	}
	now := s.clock.Now()
	var claimed domain.FixtureAction
	err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		action, err := store.ActionByID(ctx, actionID)
		if err != nil {
			return err
		}
		plan, err := store.PlanByID(ctx, action.PlanID)
		if err != nil {
			return err
		}
		if plan.Status != domain.PlanApproved && plan.Status != domain.PlanExecuting {
			return domain.ConflictError{Resource: "mitigation_plan", Reason: "must be approved before fixture work is claimed"}
		}
		item, err := store.CaseByID(ctx, plan.CaseID)
		if err != nil {
			return err
		}
		facility, err := store.FacilityByID(ctx, item.FacilityID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleOperator && facility.OperatorID != principal.User.ID {
			return domain.ErrForbidden
		}
		claimed, err = store.ClaimAction(ctx, actionID, principal.User.ID, now, now.Add(10*time.Minute))
		return err
	})
	return claimed, err
}

func (s *Service) CompleteFixtureAction(ctx context.Context, principal Principal, actionID domain.ID, version int64) error {
	if err := requireAction(principal, "fixture:complete"); err != nil {
		return err
	}
	now := s.clock.Now()
	if err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		action, err := store.ActionByID(ctx, actionID)
		if err != nil {
			return err
		}
		if action.WorkerID == nil || *action.WorkerID != principal.User.ID || !action.LeaseActive(now) {
			return domain.ErrLeaseLost
		}
		if action.Version != version {
			return domain.VersionConflictError{Entity: "fixture_action", Expected: version, Actual: action.Version}
		}
		plan, err := store.PlanByID(ctx, action.PlanID)
		if err != nil {
			return err
		}
		if plan.Status != domain.PlanApproved && plan.Status != domain.PlanExecuting {
			return domain.ConflictError{Resource: "mitigation_plan", Reason: "is not executable"}
		}
		item, err := store.CaseByID(ctx, plan.CaseID)
		if err != nil {
			return err
		}
		facility, err := store.FacilityByID(ctx, item.FacilityID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleOperator && facility.OperatorID != principal.User.ID {
			return domain.ErrForbidden
		}
		fixture, err := store.FixtureByID(ctx, action.FixtureID)
		if err != nil {
			return err
		}
		fixtureVersion := fixture.Version
		facilityVersion := facility.Version
		updateFacility := false
		switch action.Type {
		case domain.ActionInstallShield:
			fixture.Shielded = true
		case domain.ActionAdjustAngle:
			angle, parseErr := strconv.ParseFloat(action.TargetValue, 64)
			if parseErr != nil {
				return fmt.Errorf("parse approved fixture angle: %w", parseErr)
			}
			fixture.AngleDegrees = angle
		case domain.ActionDisableRow:
			fixture.Enabled = false
		case domain.ActionScheduleCutoff:
			minute, parseErr := strconv.Atoi(action.TargetValue)
			if parseErr != nil || minute != plan.CutoffMinute {
				return domain.ConflictError{Resource: "fixture_action", Reason: "cutoff no longer matches its approved plan"}
			}
			if err := facility.SetCutoff(minute, facilityVersion, now); err != nil {
				return err
			}
			updateFacility = true
		default:
			return domain.FieldError{Field: "action_type", Message: "is unsupported"}
		}
		fixture.Version++
		fixture.UpdatedAt = now
		if updateFacility {
			if err := store.UpdateFacility(ctx, facility, facilityVersion); err != nil {
				return err
			}
		}
		if err := store.UpdateFixture(ctx, fixture, fixtureVersion); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	return s.uow.WithinTx(ctx, func(store repository.Store) error {
		action, err := store.ActionByID(ctx, actionID)
		if err != nil {
			return err
		}
		if action.WorkerID == nil || *action.WorkerID != principal.User.ID || !action.LeaseActive(now) {
			return domain.ErrLeaseLost
		}
		if action.Version != version {
			return domain.VersionConflictError{Entity: "fixture_action", Expected: version, Actual: action.Version}
		}
		plan, err := store.PlanByID(ctx, action.PlanID)
		if err != nil {
			return err
		}
		if plan.Status != domain.PlanApproved && plan.Status != domain.PlanExecuting {
			return domain.ConflictError{Resource: "mitigation_plan", Reason: "is not executable"}
		}
		item, err := store.CaseByID(ctx, plan.CaseID)
		if err != nil {
			return err
		}
		facility, err := store.FacilityByID(ctx, item.FacilityID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleOperator && facility.OperatorID != principal.User.ID {
			return domain.ErrForbidden
		}
		if err := store.CompleteAction(ctx, action.ID, principal.User.ID, version, now); err != nil {
			return err
		}
		if plan.Status == domain.PlanApproved {
			before := plan.Version
			if err := plan.BeginExecution(now); err != nil {
				return err
			}
			if err := store.UpdatePlan(ctx, plan, before); err != nil {
				return err
			}
		}
		actions, err := store.ListActions(ctx, plan.ID)
		if err != nil {
			return err
		}
		allCompleted := true
		for _, item := range actions {
			if item.ID != action.ID && item.Status != domain.ActionCompleted {
				allCompleted = false
				break
			}
		}
		if allCompleted {
			current, err := store.PlanByID(ctx, plan.ID)
			if err != nil {
				return err
			}
			before := current.Version
			if err := current.Complete(now); err != nil {
				return err
			}
			if err := store.UpdatePlan(ctx, current, before); err != nil {
				return err
			}
		}
		event, err := newCaseEvent(plan.CaseID, principal.User.ID, "fixture_action.completed", map[string]string{"action_id": action.ID.String(), "fixture_id": action.FixtureID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendCaseEvent(ctx, event)
	})
}
