package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

func TestVerificationCompletionFailureKeepsWorkflowAtomic(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	planResult, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID,
		Description: "Install a shield on the residential-facing fixture.", CutoffMinute: 1350, ExpectedMaxLux: 8,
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
	round, err := f.service.StartVerification(context.Background(), f.inspector, item.ID)
	if err != nil {
		t.Fatal(err)
	}

	brokenPrincipal := f.officer
	brokenPrincipal.User.ID = "missing-event-actor"
	if _, err := f.service.CompleteVerification(context.Background(), brokenPrincipal, service.CompleteVerificationInput{
		VerificationID: round.ID, ObservedMaxLux: 7.5, ResidentAgreed: true, Notes: "Resident confirmed the completed mitigation."},
	); err == nil {
		t.Fatal("CompleteVerification() unexpectedly succeeded when the completion event actor was missing")
	}

	openRound, err := f.database.Store().VerificationByID(context.Background(), round.ID)
	if err != nil || openRound.Status != domain.VerificationOpen {
		t.Fatalf("failed completion changed verification round: %#v, %v", openRound, err)
	}
	currentCase, err := f.database.Store().CaseByID(context.Background(), item.ID)
	if err != nil || currentCase.Status != domain.CaseVerifying {
		t.Fatalf("failed completion changed complaint state: %#v, %v", currentCase, err)
	}
	events, err := f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "verification.completed" {
			t.Fatalf("failed completion created a case event: %#v", event)
		}
	}
	jobs, err := f.database.Store().ClaimJobs(context.Background(), "verification-atomicity-check", 100, serviceNow.Add(24*time.Hour), serviceNow.Add(25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		if job.Topic == "verification.completed" && job.AggregateID == item.ID {
			t.Fatalf("failed completion created a notification job: %#v", job)
		}
	}

	completed, err := f.service.CompleteVerification(context.Background(), f.officer, service.CompleteVerificationInput{
		VerificationID: round.ID, ObservedMaxLux: 7.5, ResidentAgreed: true, Notes: "Resident confirmed the completed mitigation."},
	)
	if err != nil || completed.Status != domain.VerificationPassed {
		t.Fatalf("retry CompleteVerification() = %#v, %v", completed, err)
	}
	resolved, err := f.database.Store().CaseByID(context.Background(), item.ID)
	if err != nil || resolved.Status != domain.CaseResolved {
		t.Fatalf("successful retry did not resolve complaint: %#v, %v", resolved, err)
	}
	events, err = f.database.Store().ListCaseEvents(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	completionEvents := 0
	for _, event := range events {
		if event.Type == "verification.completed" {
			completionEvents++
		}
	}
	if completionEvents != 1 {
		t.Fatalf("successful retry completion events = %d, want 1", completionEvents)
	}
	jobs, err = f.database.Store().ClaimJobs(context.Background(), "verification-atomicity-check-2", 100, serviceNow.Add(48*time.Hour), serviceNow.Add(49*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	notificationJobs := 0
	for _, job := range jobs {
		if job.Topic == "verification.completed" && job.AggregateID == item.ID {
			notificationJobs++
		}
	}
	if notificationJobs != 1 {
		t.Fatalf("successful retry notification jobs = %d, want 1", notificationJobs)
	}
}
