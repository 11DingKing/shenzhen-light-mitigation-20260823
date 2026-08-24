package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

type verificationEventFailureUOW struct {
	inner repository.UnitOfWork
}

func (u verificationEventFailureUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.inner.WithinTx(ctx, func(store repository.Store) error {
		return operation(verificationEventFailureStore{Store: store})
	})
}

func (u verificationEventFailureUOW) Store() repository.Store { return u.inner.Store() }

type verificationEventFailureStore struct {
	repository.Store
}

func (verificationEventFailureStore) AppendCaseEvent(context.Context, domain.CaseEvent) error {
	return errors.New("timeline persistence unavailable")
}

func prepareVerificationCase(t *testing.T, f *serviceFixture) domain.LightCase {
	t.Helper()
	item := f.submitAndAssign(t)
	measurement := f.publishMeasurement(t, item)
	planResult, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: measurement.ID, Description: "Install a shield on the residential-facing fixture.",
		CutoffMinute: 22*60 + 30, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AcceptPlan(context.Background(), f.operator, planResult.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApprovePlan(context.Background(), f.officer, planResult.Plan.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.service.ClaimFixtureAction(context.Background(), f.operator, planResult.Actions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); err != nil {
		t.Fatal(err)
	}
	item, err = f.service.GetCase(context.Background(), f.liaison, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != domain.CaseExecuting {
		t.Fatalf("prepared case status = %s, want executing", item.Status)
	}
	return item
}

func TestVerificationStartEventFailureRollsBackRound(t *testing.T) {
	f := newServiceFixture(t)
	item := prepareVerificationCase(t, f)
	failingService := service.New(verificationEventFailureUOW{inner: f.database}, f.clock, 12*time.Hour)
	if _, err := failingService.StartVerification(context.Background(), f.inspector, item.ID); err == nil {
		t.Fatal("StartVerification() error = nil, want timeline persistence error")
	}
	after, err := f.service.GetCase(context.Background(), f.liaison, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != domain.CaseExecuting {
		t.Fatalf("case status after failed start = %s, want executing", after.Status)
	}
	if _, err := f.database.Store().OpenVerificationForCase(context.Background(), item.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("open verification after failed start = %v, want not found", err)
	}
	events, err := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "verification.started" {
			t.Fatal("verification.started event persisted after failed start")
		}
	}

	round, err := f.service.StartVerification(context.Background(), f.inspector, item.ID)
	if err != nil || round.Status != domain.VerificationOpen {
		t.Fatalf("normal StartVerification() = %#v, %v", round, err)
	}
	open, err := f.database.Store().OpenVerificationForCase(context.Background(), item.ID)
	if err != nil || open.ID != round.ID {
		t.Fatalf("open verification = %#v, %v", open, err)
	}
	updated, err := f.service.GetCase(context.Background(), f.liaison, item.ID)
	if err != nil || updated.Status != domain.CaseVerifying {
		t.Fatalf("case after normal start = %#v, %v", updated, err)
	}
	events, err = f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	started := 0
	for _, event := range events {
		if event.Type == "verification.started" {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("verification.started events = %d, want 1", started)
	}
	completed, err := f.service.CompleteVerification(context.Background(), f.officer, service.CompleteVerificationInput{
		VerificationID: round.ID, ObservedMaxLux: 7.5, ResidentAgreed: true,
		Notes: "Night verification and resident confirmation completed successfully.",
	})
	if err != nil || completed.Status != domain.VerificationPassed {
		t.Fatalf("CompleteVerification() = %#v, %v", completed, err)
	}
}
