package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

func TestExpiredFixtureLeaseCannotMutateFixture(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	planResult, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID,
		Description:  "Install a shield on the lighting row facing the residential windows.",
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

	f.clock.Advance(11 * time.Minute)
	if err := f.service.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("expired completion error = %v", err)
	}

	afterFixture, err := f.database.Store().FixtureByID(context.Background(), claimed.FixtureID)
	if err != nil {
		t.Fatal(err)
	}
	afterFacility, err := f.database.Store().FacilityByID(context.Background(), f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	afterAction, err := f.database.Store().ActionByID(context.Background(), claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	afterPlan, err := f.database.Store().PlanByID(context.Background(), planResult.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	afterEvents, err := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterFixture != beforeFixture {
		t.Fatalf("expired completion changed fixture: before=%#v after=%#v", beforeFixture, afterFixture)
	}
	if afterFacility != beforeFacility {
		t.Fatalf("expired completion changed facility: before=%#v after=%#v", beforeFacility, afterFacility)
	}
	if afterAction.Status != beforeAction.Status || afterAction.Version != beforeAction.Version || afterAction.WorkerID == nil || *afterAction.WorkerID != *beforeAction.WorkerID {
		t.Fatalf("expired completion changed action ownership: before=%#v after=%#v", beforeAction, afterAction)
	}
	if afterPlan.Status != beforePlan.Status || afterPlan.Version != beforePlan.Version {
		t.Fatalf("expired completion changed plan: before=%#v after=%#v", beforePlan, afterPlan)
	}
	if len(afterEvents) != len(beforeEvents) {
		t.Fatalf("expired completion appended an event: before=%d after=%d", len(beforeEvents), len(afterEvents))
	}

	reclaimed, err := f.service.ClaimFixtureAction(context.Background(), f.operator, claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.CompleteFixtureAction(context.Background(), f.operator, reclaimed.ID, reclaimed.Version); err != nil {
		t.Fatalf("current holder completion error = %v", err)
	}
	completedFixture, err := f.database.Store().FixtureByID(context.Background(), claimed.FixtureID)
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
	if !completedFixture.Shielded {
		t.Fatalf("current holder did not apply shield: %#v", completedFixture)
	}
	if completedAction.Status != domain.ActionCompleted || completedAction.WorkerID != nil {
		t.Fatalf("current holder action = %#v", completedAction)
	}
	if completedPlan.Status != domain.PlanCompleted {
		t.Fatalf("current holder plan = %#v", completedPlan)
	}
	completionEvents := 0
	for _, event := range completedEvents {
		if event.Type == "fixture_action.completed" {
			completionEvents++
		}
	}
	if completionEvents != 1 {
		t.Fatalf("completion event count = %d, events=%#v", completionEvents, completedEvents)
	}
}
