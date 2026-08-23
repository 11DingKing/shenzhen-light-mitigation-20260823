package service_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/clock"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/storage/sqlite"
)

var serviceNow = time.Date(2026, 8, 20, 20, 0, 0, 0, time.FixedZone("CST", 8*60*60))

type serviceFixture struct {
	database  *sqlite.Database
	clock     *clock.Manual
	service   *service.Service
	admin     service.Principal
	officer   service.Principal
	inspector service.Principal
	operator  service.Principal
	liaison   service.Principal
	facility  domain.Facility
	zone      domain.ResidentialZone
	fixtures  []domain.Fixture
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "service.db")
	database, err := sqlite.Open(context.Background(), "file:"+filepath.ToSlash(path)+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	manual := clock.NewManual(serviceNow)
	svc := service.New(database, manual, 12*time.Hour)
	if _, err := svc.EnsureBootstrapAdmin(context.Background(), "admin@example.com", "administrator-password"); err != nil {
		t.Fatal(err)
	}
	fixture := &serviceFixture{database: database, clock: manual, service: svc}
	fixture.admin = fixture.login(t, "admin@example.com", "administrator-password")
	fixture.officer = fixture.registerAndLogin(t, "officer@example.com", "Night Duty Officer", domain.RoleOfficer)
	fixture.inspector = fixture.registerAndLogin(t, "inspector@example.com", "Field Inspector", domain.RoleInspector)
	fixture.operator = fixture.registerAndLogin(t, "operator@example.com", "Facility Operator", domain.RoleOperator)
	fixture.liaison = fixture.registerAndLogin(t, "liaison@example.com", "Resident Liaison", domain.RoleResidentLiaison)
	fixture.facility, err = svc.CreateFacility(context.Background(), fixture.admin, service.CreateFacilityInput{
		Name: "Cuihu Sports Park", OperatorID: fixture.operator.User.ID, Address: "Luohu District, Shenzhen",
		Timezone: "Asia/Shanghai", CutoffMinute: 22*60 + 30, Latitude: 22.57, Longitude: 114.14,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.zone, err = svc.CreateResidentialZone(context.Background(), fixture.admin, service.CreateZoneInput{
		Name: "Lakeview Phase One", Address: "Taoyuan Road, Luohu", ContactUserID: fixture.liaison.User.ID,
		WindowCount: 820, SensitivityLux: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 3; index++ {
		created, err := svc.CreateFixture(context.Background(), fixture.admin, service.CreateFixtureInput{
			FacilityID: fixture.facility.ID, Label: fmt.Sprintf("Residential Row %d", index), RowNumber: index,
			Orientation: "toward residential windows", Angle: -20,
		})
		if err != nil {
			t.Fatal(err)
		}
		fixture.fixtures = append(fixture.fixtures, created)
	}
	return fixture
}

func (f *serviceFixture) login(t *testing.T, email, password string) service.Principal {
	t.Helper()
	result, err := f.service.Login(context.Background(), service.LoginInput{Email: email, Password: password, UserAgent: "service-test", IP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Login(%s) error = %v", email, err)
	}
	principal, err := f.service.Authenticate(context.Background(), result.Token)
	if err != nil {
		t.Fatalf("Authenticate(%s) error = %v", email, err)
	}
	return principal
}

func (f *serviceFixture) registerAndLogin(t *testing.T, email, displayName string, role domain.Role) service.Principal {
	t.Helper()
	password := "role-account-password"
	if _, err := f.service.RegisterUser(context.Background(), f.admin, service.RegisterUserInput{Email: email, DisplayName: displayName, Password: password, Role: role}); err != nil {
		t.Fatalf("RegisterUser(%s) error = %v", role, err)
	}
	return f.login(t, email, password)
}

func (f *serviceFixture) submitAndAssign(t *testing.T) domain.LightCase {
	t.Helper()
	result, err := f.service.SubmitCase(context.Background(), f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Night football lighting reaches homes",
		Description: "Two strong white lighting towers illuminate balconies and bedroom windows every night.", Priority: 4,
		IdempotencyKey: "complaint-request-001",
	})
	if err != nil {
		t.Fatal(err)
	}
	assigned, err := f.service.AssignCase(context.Background(), f.officer, service.AssignCaseInput{CaseID: result.Case.ID, ExpectedVersion: result.Case.Version, OwnerID: f.officer.User.ID})
	if err != nil {
		t.Fatal(err)
	}
	return assigned
}

func (f *serviceFixture) publishMeasurement(t *testing.T, item domain.LightCase) domain.Measurement {
	t.Helper()
	measurement, err := f.service.StartMeasurement(context.Background(), f.inspector, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for index, lux := range []float64{24, 28, 32} {
		if _, err := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{MeasurementID: measurement.ID, Position: fmt.Sprintf("window-%d", index+1), Lux: lux, Sequence: index + 1}); err != nil {
			t.Fatal(err)
		}
	}
	published, err := f.service.PublishMeasurement(context.Background(), f.inspector, measurement.ID)
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func TestCompleteComplaintMitigationWorkflow(t *testing.T) {
	f := newServiceFixture(t)
	submitted, err := f.service.SubmitCase(context.Background(), f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Night football lighting reaches homes",
		Description: "Two strong white lighting towers illuminate balconies and bedroom windows every night.", Priority: 4,
		IdempotencyKey: "complaint-request-001",
	})
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := f.service.SubmitCase(context.Background(), f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Night football lighting reaches homes",
		Description: "Two strong white lighting towers illuminate balconies and bedroom windows every night.", Priority: 4,
		IdempotencyKey: "complaint-request-001",
	})
	if err != nil || !replayed.Replayed || replayed.Case.ID != submitted.Case.ID {
		t.Fatalf("idempotent replay = %#v, %v", replayed, err)
	}
	assigned, err := f.service.AssignCase(context.Background(), f.officer, service.AssignCaseInput{CaseID: submitted.Case.ID, ExpectedVersion: submitted.Case.Version, OwnerID: f.officer.User.ID})
	if err != nil || assigned.Status != domain.CaseTriaged {
		t.Fatalf("AssignCase() = %#v, %v", assigned, err)
	}
	measurement, err := f.service.StartMeasurement(context.Background(), f.inspector, assigned.ID)
	if err != nil {
		t.Fatal(err)
	}
	for index, lux := range []float64{26, 32, 29, 120, 24} {
		reading, err := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{
			MeasurementID: measurement.ID, Position: fmt.Sprintf("building-window-%d", index+1), Lux: lux,
			MeasuredAt: serviceNow.Add(time.Duration(index) * time.Minute).Format(time.RFC3339), Sequence: index + 1,
		})
		if err != nil || reading.Sequence != index+1 {
			t.Fatalf("AddReading(%d) = %#v, %v", index, reading, err)
		}
	}
	published, err := f.service.PublishMeasurement(context.Background(), f.inspector, measurement.ID)
	if err != nil || published.Status != domain.MeasurementPublished || published.SummaryLux != 29 {
		t.Fatalf("PublishMeasurement() = %#v, %v", published, err)
	}
	planResult, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: assigned.ID, MeasurementID: published.ID, Description: "Install shields, lower residential-facing lamps, and disable the second row.",
		CutoffMinute: 22*60 + 30, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{
			{FixtureID: f.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"},
			{FixtureID: f.fixtures[1].ID, Type: domain.ActionAdjustAngle, TargetValue: "-55"},
			{FixtureID: f.fixtures[2].ID, Type: domain.ActionDisableRow, TargetValue: "disabled"},
		},
	})
	if err != nil || len(planResult.Actions) != 3 {
		t.Fatalf("ProposePlan() = %#v, %v", planResult, err)
	}
	accepted, err := f.service.AcceptPlan(context.Background(), f.operator, planResult.Plan.ID)
	if err != nil || accepted.Status != domain.PlanOperatorAccepted {
		t.Fatalf("AcceptPlan() = %#v, %v", accepted, err)
	}
	approved, err := f.service.ApprovePlan(context.Background(), f.officer, planResult.Plan.ID)
	if err != nil || approved.Status != domain.PlanApproved {
		t.Fatalf("ApprovePlan() = %#v, %v", approved, err)
	}
	for _, action := range planResult.Actions {
		claimed, err := f.service.ClaimFixtureAction(context.Background(), f.operator, action.ID)
		if err != nil {
			t.Fatalf("ClaimFixtureAction(%s) error = %v", action.ID, err)
		}
		if err := f.service.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); err != nil {
			t.Fatalf("CompleteFixtureAction(%s) error = %v", claimed.ID, err)
		}
	}
	fixtures, err := f.service.ListFixtures(context.Background(), f.officer, f.facility.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !fixtures[0].Shielded || fixtures[1].AngleDegrees != -55 || fixtures[2].Enabled {
		t.Fatalf("mitigated fixtures = %#v", fixtures)
	}
	round, err := f.service.StartVerification(context.Background(), f.inspector, assigned.ID)
	if err != nil || round.Status != domain.VerificationOpen {
		t.Fatalf("StartVerification() = %#v, %v", round, err)
	}
	completed, err := f.service.CompleteVerification(context.Background(), f.officer, service.CompleteVerificationInput{VerificationID: round.ID, ObservedMaxLux: 7.5, ResidentAgreed: true, Notes: "Professional night survey and resident follow-up passed."})
	if err != nil || completed.Status != domain.VerificationPassed {
		t.Fatalf("CompleteVerification() = %#v, %v", completed, err)
	}
	resolved, err := f.service.GetCase(context.Background(), f.liaison, assigned.ID)
	if err != nil || resolved.Status != domain.CaseResolved || resolved.ReopenUntil == nil {
		t.Fatalf("resolved case = %#v, %v", resolved, err)
	}
	reopened, err := f.service.ReopenCase(context.Background(), f.liaison, service.ReopenCaseInput{CaseID: assigned.ID, IdempotencyKey: "reopen-request-001", Reason: "Strong spill light remains visible from two bedroom windows."})
	if err != nil || reopened.Status != domain.CaseReopened {
		t.Fatalf("ReopenCase() = %#v, %v", reopened, err)
	}
	replayedReopen, err := f.service.ReopenCase(context.Background(), f.liaison, service.ReopenCaseInput{CaseID: assigned.ID, IdempotencyKey: "reopen-request-001", Reason: "Strong spill light remains visible from two bedroom windows."})
	if err != nil || replayedReopen.ID != reopened.ID || replayedReopen.Version != reopened.Version {
		t.Fatalf("replayed reopen = %#v, %v", replayedReopen, err)
	}
}

func TestSubmitCaseRejectsKeyReuseForDifferentRequest(t *testing.T) {
	f := newServiceFixture(t)
	input := service.SubmitCaseInput{FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Original glare report", Description: "Strong light reaches the residential building every evening.", Priority: 4, IdempotencyKey: "same-request-key"}
	if _, err := f.service.SubmitCase(context.Background(), f.liaison, input); err != nil {
		t.Fatal(err)
	}
	input.Description = "A materially different complaint is submitted with the reused key."
	if _, err := f.service.SubmitCase(context.Background(), f.liaison, input); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("key reuse error = %v", err)
	}
}

func TestReopenRejectsKeyReuseForDifferentReason(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	loaded, err := f.database.Store().CaseByID(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Status = domain.CaseResolved
	resolvedAt := f.clock.Now()
	reopenUntil := resolvedAt.Add(14 * 24 * time.Hour)
	loaded.ResolvedAt, loaded.ReopenUntil = &resolvedAt, &reopenUntil
	loaded.Version++
	if err := f.database.Store().UpdateCase(context.Background(), loaded, loaded.Version-1); err != nil {
		t.Fatal(err)
	}
	input := service.ReopenCaseInput{CaseID: item.ID, IdempotencyKey: "reopen-same-key", Reason: "The shield still leaves direct glare at the east bedroom."}
	if _, err := f.service.ReopenCase(context.Background(), f.liaison, input); err != nil {
		t.Fatal(err)
	}
	input.Reason = "The cutoff schedule did not execute on the second field row."
	if _, err := f.service.ReopenCase(context.Background(), f.liaison, input); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reopen key reuse error = %v", err)
	}
}

func TestAuthorizationStopsCrossRoleOperations(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	if _, err := f.service.StartMeasurement(context.Background(), f.operator, item.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator StartMeasurement() error = %v", err)
	}
	if _, err := f.service.AssignCase(context.Background(), f.liaison, service.AssignCaseInput{CaseID: item.ID, ExpectedVersion: item.Version, OwnerID: f.officer.User.ID}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("liaison AssignCase() error = %v", err)
	}
	if _, err := f.service.CreateFixture(context.Background(), f.inspector, service.CreateFixtureInput{FacilityID: f.facility.ID, Label: "Unauthorized Lamp", RowNumber: 9, Orientation: "north", Angle: -20}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("inspector CreateFixture() error = %v", err)
	}
	fixtures, err := f.service.ListFixtures(context.Background(), f.admin, f.facility.ID)
	if err != nil || len(fixtures) != 3 {
		t.Fatalf("unauthorized operation changed fixtures: %#v, %v", fixtures, err)
	}
}

func TestPlanValidationRollsBackAllEntities(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	measurement, err := f.service.StartMeasurement(context.Background(), f.inspector, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 3; index++ {
		if _, err := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{MeasurementID: measurement.ID, Position: fmt.Sprintf("window-%d", index), Lux: float64(20 + index), Sequence: index}); err != nil {
			t.Fatal(err)
		}
	}
	published, err := f.service.PublishMeasurement(context.Background(), f.inspector, measurement.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID, Description: "Attempt a plan containing a fixture from another facility.", CutoffMinute: 1350, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: "fixture_missing", Type: domain.ActionInstallShield, TargetValue: "installed"}},
	})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("ProposePlan() error = %v", err)
	}
	if _, err := f.database.Store().PlanForCase(context.Background(), item.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("rolled-back plan lookup error = %v", err)
	}
}

func TestServicePropagatesCancelledContext(t *testing.T) {
	f := newServiceFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.service.SubmitCase(ctx, f.liaison, service.SubmitCaseInput{FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID, Title: "Cancelled complaint", Description: "This request must not persist after its context is cancelled.", Priority: 3, IdempotencyKey: "cancelled-request"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitCase(cancelled) error = %v", err)
	}
	page, err := f.database.Store().ListCases(context.Background(), domain.CaseFilter{}, domain.PageRequest{Page: 1, PageSize: 10})
	if err != nil || page.Total != 0 {
		t.Fatalf("cancelled request persisted cases: %#v, %v", page, err)
	}
}

func TestLogoutRevokesOnlyCurrentSession(t *testing.T) {
	f := newServiceFixture(t)
	first, err := f.service.Login(context.Background(), service.LoginInput{Email: f.officer.User.Email, Password: "role-account-password"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.service.Login(context.Background(), service.LoginInput{Email: f.officer.User.Email, Password: "role-account-password"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := f.service.Authenticate(context.Background(), first.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Logout(context.Background(), principal); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Authenticate(context.Background(), first.Token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("revoked token error = %v", err)
	}
	if _, err := f.service.Authenticate(context.Background(), second.Token); err != nil {
		t.Fatalf("other session was revoked: %v", err)
	}
}

func TestPublishedMeasurementRejectsLateReadings(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	_, err := f.service.AddReading(context.Background(), f.inspector, service.AddReadingInput{MeasurementID: published.ID, Position: "late-window", Lux: 200, Sequence: 4})
	if !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("late AddReading() error = %v", err)
	}
	readings, err := f.database.Store().ListReadings(context.Background(), published.ID)
	if err != nil || len(readings) != 3 {
		t.Fatalf("late reading persisted: %#v, %v", readings, err)
	}
}

func TestOperatorCannotProposeOrClaimWorkForAnotherFacility(t *testing.T) {
	f := newServiceFixture(t)
	other := f.registerAndLogin(t, "other-operator@example.com", "Other Facility Operator", domain.RoleOperator)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	input := service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID, Description: "Install shielding on the residential-facing lighting tower.", CutoffMinute: 1350, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionInstallShield, TargetValue: "installed"}},
	}
	if _, err := f.service.ProposePlan(context.Background(), other, input); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("other operator ProposePlan() error = %v", err)
	}
	if _, err := f.database.Store().PlanForCase(context.Background(), item.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unauthorized plan persisted: %v", err)
	}
	result, err := f.service.ProposePlan(context.Background(), f.operator, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ClaimFixtureAction(context.Background(), f.operator, result.Actions[0].ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("claim before approval error = %v", err)
	}
	if _, err := f.service.AcceptPlan(context.Background(), f.operator, result.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApprovePlan(context.Background(), f.officer, result.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ClaimFixtureAction(context.Background(), other, result.Actions[0].ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("other operator ClaimFixtureAction() error = %v", err)
	}
	action, err := f.database.Store().ActionByID(context.Background(), result.Actions[0].ID)
	if err != nil || action.Status != domain.ActionPending || action.WorkerID != nil {
		t.Fatalf("unauthorized claim changed action: %#v, %v", action, err)
	}
}

func TestScheduleCutoffActionUpdatesFacilityAtomically(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	result, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID, Description: "Move the automatic field shutdown earlier to protect nearby homes.", CutoffMinute: 22 * 60, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionScheduleCutoff, TargetValue: "1320"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AcceptPlan(context.Background(), f.operator, result.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApprovePlan(context.Background(), f.officer, result.Plan.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.service.ClaimFixtureAction(context.Background(), f.operator, result.Actions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.CompleteFixtureAction(context.Background(), f.operator, claimed.ID, claimed.Version); err != nil {
		t.Fatal(err)
	}
	facility, err := f.database.Store().FacilityByID(context.Background(), f.facility.ID)
	if err != nil || facility.CutoffMinute != 22*60 || facility.Version != f.facility.Version+1 {
		t.Fatalf("updated facility = %#v, %v", facility, err)
	}
	action, err := f.database.Store().ActionByID(context.Background(), claimed.ID)
	if err != nil || action.Status != domain.ActionCompleted {
		t.Fatalf("completed schedule action = %#v, %v", action, err)
	}
}

func TestScheduleCutoffMustMatchPlan(t *testing.T) {
	f := newServiceFixture(t)
	item := f.submitAndAssign(t)
	published := f.publishMeasurement(t, item)
	_, err := f.service.ProposePlan(context.Background(), f.operator, service.ProposePlanInput{
		CaseID: item.ID, MeasurementID: published.ID, Description: "Configure an earlier automatic cutoff for all field lighting.", CutoffMinute: 1320, ExpectedMaxLux: 8,
		Actions: []service.ProposedAction{{FixtureID: f.fixtures[0].ID, Type: domain.ActionScheduleCutoff, TargetValue: "1350"}},
	})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("mismatched cutoff error = %v", err)
	}
}
