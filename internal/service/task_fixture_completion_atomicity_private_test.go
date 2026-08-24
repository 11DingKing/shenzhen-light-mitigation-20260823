package service_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

type fixtureCompletionFailingStore struct {
	repository.Store
	failEvents *bool
}

func (s *fixtureCompletionFailingStore) AppendCaseEvent(ctx context.Context, event domain.CaseEvent) error {
	if *s.failEvents {
		return errors.New("case event storage unavailable")
	}
	return s.Store.AppendCaseEvent(ctx, event)
}

type fixtureCompletionFailingUOW struct {
	repository.UnitOfWork
	failEvents bool
}

func (u *fixtureCompletionFailingUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.UnitOfWork.WithinTx(ctx, func(store repository.Store) error {
		return operation(&fixtureCompletionFailingStore{Store: store, failEvents: &u.failEvents})
	})
}

func (u *fixtureCompletionFailingUOW) Store() repository.Store {
	return &fixtureCompletionFailingStore{Store: u.UnitOfWork.Store(), failEvents: &u.failEvents}
}

func TestFixtureCompletionRollsBackWhenEventWriteFails(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	measurement := f.publishMeasurement(t, item)
	planResult, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: measurement.ID, Description: "Move the facility cutoff earlier after the approved light review.",
		CutoffMinute: 22 * 60, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionScheduleCutoff, TargetValue: "1320"}},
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

	beforeFixture, err := f.database.Store().FixtureByID(context.Background(), claimed.FixtureID)
	if err != nil {
		t.Fatal(err)
	}
	beforeFacility, err := f.database.Store().FacilityByID(context.Background(), f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeAction, err := f.database.Store().ActionByID(context.Background(), claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforePlan, err := f.database.Store().PlanByID(context.Background(), planResult.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeEvents, err := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}

	failingService := service.New(&fixtureCompletionFailingUOW{UnitOfWork: f.database, failEvents: true}, f.clock, 12*time.Hour)
	if err := failingService.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); err == nil {
		t.Fatal("CompleteFixtureAction succeeded while case event storage was failing")
	}

	afterFixture, _ := f.database.Store().FixtureByID(context.Background(), claimed.FixtureID)
	afterFacility, _ := f.database.Store().FacilityByID(context.Background(), f.facility.ID)
	afterAction, _ := f.database.Store().ActionByID(context.Background(), claimed.ID)
	afterPlan, _ := f.database.Store().PlanByID(context.Background(), planResult.Plan.ID)
	afterEvents, _ := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if !reflect.DeepEqual(afterFixture, beforeFixture) || !reflect.DeepEqual(afterFacility, beforeFacility) || !reflect.DeepEqual(afterAction, beforeAction) || !reflect.DeepEqual(afterPlan, beforePlan) || !reflect.DeepEqual(afterEvents, beforeEvents) {
		t.Fatalf("failed completion changed persisted state: fixture=%#v facility=%#v action=%#v plan=%#v events=%d", afterFixture, afterFacility, afterAction, afterPlan, len(afterEvents))
	}

	if err := f.service.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); err != nil {
		t.Fatalf("retry CompleteFixtureAction() error = %v", err)
	}
	completedFixture, err := f.database.Store().FixtureByID(context.Background(), claimed.FixtureID)
	if err != nil {
		t.Fatal(err)
	}
	completedFacility, err := f.database.Store().FacilityByID(context.Background(), f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	completedAction, err := f.database.Store().ActionByID(context.Background(), claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	completedPlan, err := f.database.Store().PlanByID(context.Background(), planResult.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	completedEvents, err := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	completedEventCount := 0
	for _, event := range completedEvents {
		if event.Type == "fixture_action.completed" && event.Payload["action_id"] == claimed.ID.String() {
			completedEventCount++
		}
	}
	if completedFixture.Version != beforeFixture.Version+1 || completedFacility.CutoffMinute != 22*60 || completedAction.Status != domain.ActionCompleted || completedAction.WorkerID != nil || completedPlan.Status != domain.PlanCompleted || len(completedEvents) != len(beforeEvents)+1 || completedEventCount != 1 {
		t.Fatalf("retry did not complete atomically: fixture=%#v action=%#v plan=%#v events=%#v", completedFixture, completedAction, completedPlan, completedEvents)
	}

	ordered := newServiceFixture(t)
	orderedCase := ordered.submitAndAssign(t)
	orderedMeasurement := ordered.publishMeasurement(t, orderedCase)
	orderedPlan, err := ordered.service.ProposePlan(context.Background(), ordered.operator, service.ProposePlanInput{
		CaseID: orderedCase.ID, MeasurementID: orderedMeasurement.ID, Description: "Apply two approved fixture changes in order.",
		CutoffMinute: ordered.facility.CutoffMinute, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{
			{FixtureID: ordered.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"},
			{FixtureID: ordered.fixtures[1].ID, Type: domain.ActionAdjustAngle, TargetValue: "-45"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ordered.service.AcceptPlan(context.Background(), ordered.operator, orderedPlan.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ordered.service.ApprovePlan(context.Background(), ordered.officer, orderedPlan.Plan.ID); err != nil {
		t.Fatal(err)
	}
	for _, action := range orderedPlan.Actions {
		claimedAction, err := ordered.service.ClaimFixtureAction(context.Background(), ordered.operator, action.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := ordered.service.CompleteFixtureAction(context.Background(), ordered.operator, claimedAction.ID, claimedAction.Version); err != nil {
			t.Fatalf("ordered CompleteFixtureAction(%s) error = %v", claimedAction.ID, err)
		}
	}
	orderedFixtures, err := ordered.service.ListFixtures(context.Background(), ordered.officer, ordered.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !orderedFixtures[0].Shielded || orderedFixtures[1].AngleDegrees != -45 {
		t.Fatalf("ordered fixture changes = %#v", orderedFixtures)
	}
}
