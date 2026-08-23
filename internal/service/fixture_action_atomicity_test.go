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

type fixtureCompletionFailStore struct {
	repository.Store
	fail bool
}

func (s fixtureCompletionFailStore) AppendCaseEvent(ctx context.Context, event domain.CaseEvent) error {
	if s.fail && event.Type == "fixture_action.completed" {
		return errors.New("injected fixture completion event failure")
	}
	return s.Store.AppendCaseEvent(ctx, event)
}

type fixtureCompletionFailUOW struct {
	base repository.UnitOfWork
	fail bool
}

func (u fixtureCompletionFailUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.base.WithinTx(ctx, func(store repository.Store) error {
		return operation(fixtureCompletionFailStore{Store: store, fail: u.fail})
	})
}

func (u fixtureCompletionFailUOW) Store() repository.Store { return u.base.Store() }

func TestFixtureActionFailureRollsBackPhysicalAndWorkflowState(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	planned, err := f.service.ProposePlan(ctx, f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID,
		Description:  "Shield one lamp and move the field shutdown earlier to protect nearby homes.",
		CutoffMinute: 22 * 60, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{
			{FixtureID: f.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"},
			{FixtureID: f.fixtures[1].ID, Type: domain.ActionScheduleCutoff, TargetValue: "1320"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AcceptPlan(ctx, f.operator, planned.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApprovePlan(ctx, f.officer, planned.Plan.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.service.ClaimFixtureAction(ctx, f.operator, planned.Actions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeFixture, err := f.database.Store().FixtureByID(ctx, f.fixtures[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeFacility, err := f.database.Store().FacilityByID(ctx, f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	failing := service.New(fixtureCompletionFailUOW{base: f.database, fail: true}, f.clock, 12*time.Hour)
	if err := failing.CompleteFixtureAction(ctx, f.operator, claimed.ID, claimed.Version); err == nil {
		t.Fatal("CompleteFixtureAction() succeeded despite completion event failure")
	}

	action, err := f.database.Store().ActionByID(ctx, claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if action.Status != domain.ActionClaimed || action.WorkerID == nil || *action.WorkerID != f.operator.User.ID || action.LeaseExpiresAt == nil {
		t.Fatalf("failed completion changed lease state: %#v", action)
	}
	plan, err := f.database.Store().PlanByID(ctx, planned.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Status != domain.PlanApproved {
		t.Fatalf("failed completion changed plan status to %q", plan.Status)
	}
	fixture, err := f.database.Store().FixtureByID(ctx, f.fixtures[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.Shielded != beforeFixture.Shielded || fixture.Version != beforeFixture.Version {
		t.Fatalf("failed completion changed fixture: before=%#v after=%#v", beforeFixture, fixture)
	}
	facility, err := f.database.Store().FacilityByID(ctx, f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	if facility.CutoffMinute != beforeFacility.CutoffMinute || facility.Version != beforeFacility.Version {
		t.Fatalf("failed completion changed facility: before=%#v after=%#v", beforeFacility, facility)
	}
	events, err := f.database.Store().ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "fixture_action.completed" {
			t.Fatalf("failed completion persisted event: %#v", event)
		}
	}

	if err := f.service.CompleteFixtureAction(ctx, f.operator, claimed.ID, claimed.Version); err != nil {
		t.Fatalf("retry CompleteFixtureAction() error = %v", err)
	}
	fixture, err = f.database.Store().FixtureByID(ctx, f.fixtures[0].ID)
	if err != nil || !fixture.Shielded {
		t.Fatalf("successful fixture completion = %#v, %v", fixture, err)
	}
	completed, err := f.database.Store().ActionByID(ctx, claimed.ID)
	if err != nil || completed.Status != domain.ActionCompleted || completed.WorkerID != nil {
		t.Fatalf("successful action completion = %#v, %v", completed, err)
	}

	second, err := f.service.ClaimFixtureAction(ctx, f.operator, planned.Actions[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := failing.CompleteFixtureAction(ctx, f.operator, second.ID, second.Version); err == nil {
		t.Fatal("schedule cutoff completion succeeded despite completion event failure")
	}
	failedSecond, err := f.database.Store().ActionByID(ctx, second.ID)
	if err != nil || failedSecond.Status != domain.ActionClaimed || failedSecond.WorkerID == nil {
		t.Fatalf("failed cutoff completion changed action = %#v, %v", failedSecond, err)
	}
	facility, err = f.database.Store().FacilityByID(ctx, f.facility.ID)
	if err != nil || facility.CutoffMinute != beforeFacility.CutoffMinute || facility.Version != beforeFacility.Version {
		t.Fatalf("failed cutoff completion changed facility = %#v, %v", facility, err)
	}
	if err := f.service.CompleteFixtureAction(ctx, f.operator, second.ID, second.Version); err != nil {
		t.Fatalf("schedule cutoff completion error = %v", err)
	}
	facility, err = f.database.Store().FacilityByID(ctx, f.facility.ID)
	if err != nil || facility.CutoffMinute != 22*60 || facility.Version != beforeFacility.Version+1 {
		t.Fatalf("successful cutoff completion = %#v, %v", facility, err)
	}
	plan, err = f.database.Store().PlanByID(ctx, planned.Plan.ID)
	if err != nil || plan.Status != domain.PlanCompleted {
		t.Fatalf("multi-action plan completion = %#v, %v", plan, err)
	}
	events, err = f.database.Store().ListCaseEvents(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	completedEvents := 0
	for _, event := range events {
		if event.Type == "fixture_action.completed" {
			completedEvents++
		}
	}
	if completedEvents != 2 {
		t.Fatalf("fixture completion event count = %d, want 2", completedEvents)
	}
}
