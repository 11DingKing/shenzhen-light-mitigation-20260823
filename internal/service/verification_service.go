package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
)

func (s *Service) StartVerification(ctx context.Context, principal Principal, caseID domain.ID) (domain.VerificationRound, error) {
	if err := requireAction(principal, "verification:measure"); err != nil {
		return domain.VerificationRound{}, err
	}
	id, err := domain.NewID("verify")
	if err != nil {
		return domain.VerificationRound{}, err
	}
	now := s.clock.Now()
	var round domain.VerificationRound
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		item, err := store.CaseByID(ctx, caseID)
		if err != nil {
			return err
		}
		if item.Status != domain.CaseExecuting {
			return domain.TransitionError{Entity: "light_case", From: string(item.Status), To: string(domain.CaseVerifying)}
		}
		plan, err := store.PlanForCase(ctx, caseID)
		if err != nil {
			return err
		}
		if plan.Status != domain.PlanApproved && plan.Status != domain.PlanExecuting && plan.Status != domain.PlanCompleted {
			return domain.ConflictError{Resource: "mitigation_plan", Reason: "is not approved for execution"}
		}
		actions, err := store.ListActions(ctx, plan.ID)
		if err != nil {
			return err
		}
		if len(actions) == 0 {
			return domain.ConflictError{Resource: "fixture_actions", Reason: "are missing"}
		}
		for _, action := range actions {
			if action.Status != domain.ActionCompleted {
				return domain.ConflictError{Resource: "fixture_actions", Reason: "all actions must be completed"}
			}
		}
		round = domain.NewVerification(id, caseID, plan.ID, principal.User.ID, now)
		if err := store.CreateVerification(ctx, round); err != nil {
			return err
		}
		before := item.Version
		if err := item.Transition(domain.CaseVerifying, now); err != nil {
			return err
		}
		if err := store.UpdateCase(ctx, item, before); err != nil {
			return err
		}
		event, err := newCaseEvent(caseID, principal.User.ID, "verification.started", map[string]string{"verification_id": round.ID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendCaseEvent(ctx, event)
	})
	return round, err
}

type CompleteVerificationInput struct {
	VerificationID domain.ID
	ObservedMaxLux float64
	ResidentAgreed bool
	Notes          string
}

func (s *Service) CompleteVerification(ctx context.Context, principal Principal, input CompleteVerificationInput) (domain.VerificationRound, error) {
	if err := requireAction(principal, "verification:close"); err != nil {
		return domain.VerificationRound{}, err
	}
	now := s.clock.Now()
	var completed domain.VerificationRound
	err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		round, err := store.VerificationByID(ctx, input.VerificationID)
		if err != nil {
			return err
		}
		plan, err := store.PlanByID(ctx, round.PlanID)
		if err != nil {
			return err
		}
		previousRoundVersion := round.Version
		if err := round.Complete(plan.ExpectedMaxLux, input.ObservedMaxLux, input.ResidentAgreed, input.Notes, now); err != nil {
			return err
		}
		if err := store.UpdateVerification(ctx, round, previousRoundVersion); err != nil {
			return err
		}
		completed = round.Clone()
		return nil
	})
	if err != nil {
		return domain.VerificationRound{}, err
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		item, err := store.CaseByID(ctx, completed.CaseID)
		if err != nil {
			return err
		}
		if item.Status != domain.CaseVerifying {
			return domain.TransitionError{Entity: "light_case", From: string(item.Status), To: "verification_completed"}
		}
		next := domain.CaseReopened
		if completed.Status == domain.VerificationPassed {
			next = domain.CaseResolved
		}
		previousCaseVersion := item.Version
		if err := item.Transition(next, now); err != nil {
			return err
		}
		if err := store.UpdateCase(ctx, item, previousCaseVersion); err != nil {
			return err
		}
		event, err := newCaseEvent(item.ID, principal.User.ID, "verification.completed", map[string]string{"verification_id": completed.ID.String(), "result": string(completed.Status)}, requestID(ctx), now)
		if err != nil {
			return err
		}
		if err := store.AppendCaseEvent(ctx, event); err != nil {
			return err
		}
		job, err := newJob("verification.completed", item.ID, map[string]any{"case_id": item.ID, "verification_id": completed.ID, "result": completed.Status}, now)
		if err != nil {
			return err
		}
		if err := store.EnqueueJob(ctx, job); err != nil {
			return err
		}
		return nil
	})
	return completed, err
}

type ReopenCaseInput struct {
	CaseID         domain.ID
	IdempotencyKey string
	Reason         string
}

func (s *Service) ReopenCase(ctx context.Context, principal Principal, input ReopenCaseInput) (domain.LightCase, error) {
	if err := requireAction(principal, "case:create"); err != nil {
		return domain.LightCase{}, err
	}
	now := s.clock.Now()
	scope := "POST:/v1/cases/" + input.CaseID.String() + "/reopen:user:" + principal.User.ID.String()
	input.IdempotencyKey = strings.TrimSpace(input.IdempotencyKey)
	input.Reason = strings.TrimSpace(input.Reason)
	if len(input.IdempotencyKey) < 8 || len(input.IdempotencyKey) > 128 {
		return domain.LightCase{}, domain.FieldError{Field: "idempotency_key", Message: "must contain 8 to 128 characters"}
	}
	if len(input.Reason) < 12 || len(input.Reason) > 1000 {
		return domain.LightCase{}, domain.FieldError{Field: "reason", Message: "must contain 12 to 1000 characters"}
	}
	requestHash := reopenRequestHash(input.Reason)
	if record, err := s.uow.Store().IdempotencyRecord(ctx, scope, input.IdempotencyKey); err == nil {
		if record.RequestHash != requestHash {
			return domain.LightCase{}, domain.ConflictError{Resource: "idempotency_key", Reason: "was used for another request"}
		}
		return s.uow.Store().CaseByID(ctx, record.ResourceID)
	} else if !errors.Is(err, domain.ErrNotFound) {
		return domain.LightCase{}, err
	}
	var reopened domain.LightCase
	err := s.uow.WithinTx(ctx, func(store repository.Store) error {
		item, err := store.CaseByID(ctx, input.CaseID)
		if err != nil {
			return err
		}
		zone, err := store.ZoneByID(ctx, item.ResidentialZoneID)
		if err != nil {
			return err
		}
		if principal.User.Role == domain.RoleResidentLiaison && zone.ContactUserID != principal.User.ID {
			return domain.ErrForbidden
		}
		if !item.CanReopen(now) {
			return domain.ConflictError{Resource: "light_case", Reason: "is outside the resident feedback window"}
		}
		before := item.Version
		if err := item.Transition(domain.CaseReopened, now); err != nil {
			return err
		}
		if err := store.UpdateCase(ctx, item, before); err != nil {
			return err
		}
		event, err := newCaseEvent(item.ID, principal.User.ID, "case.reopened", map[string]string{"reason": truncate(input.Reason, 500)}, requestID(ctx), now)
		if err != nil {
			return err
		}
		if err := store.AppendCaseEvent(ctx, event); err != nil {
			return err
		}
		if err := store.CreateIdempotencyRecord(ctx, repository.IdempotencyRecord{Scope: scope, Key: input.IdempotencyKey, RequestHash: requestHash, ResourceID: item.ID, ResponseCode: 200, ResponseBody: []byte(item.ID), CreatedAt: now, ExpiresAt: now.Add(30 * 24 * time.Hour)}); err != nil {
			return err
		}
		reopened = item.Clone()
		return nil
	})
	if err != nil {
		if record, replayErr := s.uow.Store().IdempotencyRecord(ctx, scope, input.IdempotencyKey); replayErr == nil {
			if record.RequestHash != requestHash {
				return domain.LightCase{}, domain.ConflictError{Resource: "idempotency_key", Reason: "was used for another request"}
			}
			return s.uow.Store().CaseByID(ctx, record.ResourceID)
		}
		return domain.LightCase{}, fmt.Errorf("reopen case: %w", err)
	}
	return reopened, nil
}

func reopenRequestHash(reason string) string {
	hash := sha256.Sum256([]byte(strings.TrimSpace(reason)))
	return hex.EncodeToString(hash[:])
}
