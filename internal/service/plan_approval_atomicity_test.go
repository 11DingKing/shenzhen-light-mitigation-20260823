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

type approvalEventFailStore struct {
	repository.Store
	fail bool
}

func (s approvalEventFailStore) AppendCaseEvent(ctx context.Context, event domain.CaseEvent) error {
	if s.fail && event.Type == "plan.approved" {
		return errors.New("injected approval event failure")
	}
	return s.Store.AppendCaseEvent(ctx, event)
}

type approvalEventFailUOW struct {
	base repository.UnitOfWork
	fail bool
}

func (u approvalEventFailUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.base.WithinTx(ctx, func(store repository.Store) error {
		return operation(approvalEventFailStore{Store: store, fail: u.fail})
	})
}

func (u approvalEventFailUOW) Store() repository.Store { return u.base.Store() }

func TestPlanApprovalFailureDoesNotSplitLifecycle(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	submitted, err := f.service.SubmitCase(ctx, f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID,
		Title:       "Night football lighting reaches homes",
		Description: "Two strong white lighting towers illuminate balconies and bedroom windows every night.",
		Priority:    4, IdempotencyKey: "approval-atomicity-case",
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.service.AssignCase(ctx, f.officer, service.AssignCaseInput{
		CaseID: submitted.Case.ID, ExpectedVersion: submitted.Case.Version, OwnerID: f.officer.User.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	measurement, err := f.service.StartMeasurement(ctx, f.inspector, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	positions := []string{"approval-window-one", "approval-window-two", "approval-window-three"}
	for sequence, lux := range []float64{24, 28, 32} {
		if _, err := f.service.AddReading(ctx, f.inspector, service.AddReadingInput{
			MeasurementID: measurement.ID, Position: positions[sequence], Lux: lux, Sequence: sequence + 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	published, err := f.service.PublishMeasurement(ctx, f.inspector, measurement.ID)
	if err != nil {
		t.Fatal(err)
	}
	proposed, err := f.service.ProposePlan(ctx, f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID, Description: "Install shielding before the evening cutoff to protect nearby homes.",
		CutoffMinute: 22*60 + 30, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AcceptPlan(ctx, f.operator, proposed.Plan.ID); err != nil {
		t.Fatal(err)
	}
	failing := service.New(approvalEventFailUOW{base: f.database, fail: true}, f.clock, 12*time.Hour)
	if _, err := failing.ApprovePlan(ctx, f.officer, proposed.Plan.ID); err == nil {
		t.Fatal("ApprovePlan() succeeded despite approval event failure")
	}

	plan, err := f.database.Store().PlanByID(ctx, proposed.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Status != domain.PlanOperatorAccepted {
		t.Fatalf("failed approval changed plan status to %q", plan.Status)
	}
	storedCase, err := f.database.Store().CaseByID(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedCase.Status != domain.CaseMitigationPlanned {
		t.Fatalf("failed approval changed case status to %q", storedCase.Status)
	}
	events, err := f.database.Store().ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "plan.approved" {
			t.Fatalf("failed approval persisted an approval event: %#v", event)
		}
	}

	approved, err := f.service.ApprovePlan(ctx, f.officer, proposed.Plan.ID)
	if err != nil || approved.Status != domain.PlanApproved {
		t.Fatalf("retry approval = %#v, %v", approved, err)
	}
	storedCase, err = f.database.Store().CaseByID(ctx, item.ID)
	if err != nil || storedCase.Status != domain.CaseExecuting {
		t.Fatalf("successful approval case = %#v, %v", storedCase, err)
	}
	events, err = f.database.Store().ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	approvalEvents := 0
	for _, event := range events {
		if event.Type == "plan.approved" {
			approvalEvents++
		}
	}
	if approvalEvents != 1 {
		t.Fatalf("approval event count = %d, want 1", approvalEvents)
	}
}
