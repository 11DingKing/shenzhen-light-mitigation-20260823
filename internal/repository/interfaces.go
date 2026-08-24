package repository

import (
	"context"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
)

type UserRepository interface {
	CreateUser(context.Context, domain.User) error
	UserByID(context.Context, domain.ID) (domain.User, error)
	UserByEmail(context.Context, string) (domain.User, error)
	CreateSession(context.Context, domain.Session) error
	SessionByTokenHash(context.Context, []byte) (domain.Session, error)
	RevokeSession(context.Context, domain.ID, time.Time) error
	DeleteExpiredSessions(context.Context, time.Time, int) (int, error)
}

type FacilityRepository interface {
	CreateFacility(context.Context, domain.Facility) error
	FacilityByID(context.Context, domain.ID) (domain.Facility, error)
	UpdateFacility(context.Context, domain.Facility, int64) error
	CreateZone(context.Context, domain.ResidentialZone) error
	ZoneByID(context.Context, domain.ID) (domain.ResidentialZone, error)
	CreateFixture(context.Context, domain.Fixture) error
	FixtureByID(context.Context, domain.ID) (domain.Fixture, error)
	ListFixtures(context.Context, domain.ID) ([]domain.Fixture, error)
	UpdateFixture(context.Context, domain.Fixture, int64) error
}

type CaseRepository interface {
	CreateCase(context.Context, domain.LightCase) error
	CaseByID(context.Context, domain.ID) (domain.LightCase, error)
	UpdateCase(context.Context, domain.LightCase, int64) error
	AppendCaseEvent(context.Context, domain.CaseEvent) error
	ListCaseEvents(context.Context, domain.ID) ([]domain.CaseEvent, error)
	ListCases(context.Context, domain.CaseFilter, domain.PageRequest) (domain.Page[domain.LightCase], error)
}

type MeasurementRepository interface {
	CreateMeasurement(context.Context, domain.Measurement) error
	MeasurementByID(context.Context, domain.ID) (domain.Measurement, error)
	OpenMeasurementForCase(context.Context, domain.ID) (domain.Measurement, error)
	UpdateMeasurement(context.Context, domain.Measurement, int64) error
	AddReading(context.Context, domain.MeasurementReading) error
	ListReadings(context.Context, domain.ID) ([]domain.MeasurementReading, error)
}

type MitigationRepository interface {
	CreatePlan(context.Context, domain.MitigationPlan) error
	PlanByID(context.Context, domain.ID) (domain.MitigationPlan, error)
	PlanForCase(context.Context, domain.ID) (domain.MitigationPlan, error)
	UpdatePlan(context.Context, domain.MitigationPlan, int64) error
	CreateActions(context.Context, []domain.FixtureAction) error
	ActionByID(context.Context, domain.ID) (domain.FixtureAction, error)
	ListActions(context.Context, domain.ID) ([]domain.FixtureAction, error)
	ClaimAction(context.Context, domain.ID, domain.ID, time.Time, time.Time) (domain.FixtureAction, error)
	CompleteAction(context.Context, domain.ID, domain.ID, int64, time.Time) error
}

type VerificationRepository interface {
	CreateVerification(context.Context, domain.VerificationRound) error
	VerificationByID(context.Context, domain.ID) (domain.VerificationRound, error)
	OpenVerificationForCase(context.Context, domain.ID) (domain.VerificationRound, error)
	UpdateVerification(context.Context, domain.VerificationRound, int64) error
}

type JobRepository interface {
	EnqueueJob(context.Context, domain.OutboxJob) error
	ClaimJobs(context.Context, domain.ID, int, time.Time, time.Time) ([]domain.OutboxJob, error)
	CompleteJob(context.Context, domain.ID, domain.ID, time.Time) error
	RetryJob(context.Context, domain.ID, domain.ID, string, time.Time, time.Time) error
	DeadJob(context.Context, domain.ID, domain.ID, string, time.Time) error
}

type AuditRepository interface {
	AppendAudit(context.Context, domain.AuditEvent) error
	ListAudit(context.Context, string, domain.ID, int) ([]domain.AuditEvent, error)
}

type IdempotencyRecord struct {
	Scope        string
	Key          string
	RequestHash  string
	ResourceID   domain.ID
	ResponseCode int
	ResponseBody []byte
	CreatedAt    time.Time
	ExpiresAt    time.Time
}

type IdempotencyRepository interface {
	IdempotencyRecord(context.Context, string, string) (IdempotencyRecord, error)
	CreateIdempotencyRecord(context.Context, IdempotencyRecord) error
}

type Store interface {
	UserRepository
	FacilityRepository
	CaseRepository
	MeasurementRepository
	MitigationRepository
	VerificationRepository
	JobRepository
	AuditRepository
	IdempotencyRepository
}

type UnitOfWork interface {
	WithinTx(context.Context, func(Store) error) error
	Store() Store
}

type HealthRepository interface {
	Ping(context.Context) error
	SchemaVersion(context.Context) (int, error)
}
