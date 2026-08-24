package service_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/clock"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/storage/sqlite"
)

type logoutAuditFailureUnitOfWork struct {
	repository.UnitOfWork
	rejectSessionRevokeAudit bool
	rejection                error
}

func (u *logoutAuditFailureUnitOfWork) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.UnitOfWork.WithinTx(ctx, func(store repository.Store) error {
		return operation(&logoutAuditFailureStore{
			Store:                    store,
			rejectSessionRevokeAudit: u.rejectSessionRevokeAudit,
			rejection:                u.rejection,
		})
	})
}

type logoutAuditFailureStore struct {
	repository.Store
	rejectSessionRevokeAudit bool
	rejection                error
}

func (s *logoutAuditFailureStore) AppendAudit(ctx context.Context, event domain.AuditEvent) error {
	if s.rejectSessionRevokeAudit && event.Action == "session.revoke" {
		return s.rejection
	}
	return s.Store.AppendAudit(ctx, event)
}

func TestLogoutAuditFailureKeepsSessionRetryable(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "logout.db")
	database, err := sqlite.Open(ctx, "file:"+filepath.ToSlash(databasePath)+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	auditUnavailable := errors.New("session revoke audit unavailable")
	failingUnitOfWork := &logoutAuditFailureUnitOfWork{
		UnitOfWork:               database,
		rejectSessionRevokeAudit: true,
		rejection:                auditUnavailable,
	}
	manualClock := clock.NewManual(time.Date(2026, 8, 24, 9, 30, 0, 0, time.FixedZone("CST", 8*60*60)))
	svc := service.New(failingUnitOfWork, manualClock, 12*time.Hour)
	if _, err := svc.EnsureBootstrapAdmin(ctx, "duty@example.com", "duty-officer-password"); err != nil {
		t.Fatal(err)
	}

	first, err := svc.Login(ctx, service.LoginInput{Email: "duty@example.com", Password: "duty-officer-password", UserAgent: "browser-one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Login(ctx, service.LoginInput{Email: "duty@example.com", Password: "duty-officer-password", UserAgent: "browser-two"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := svc.Authenticate(ctx, first.Token)
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.Logout(ctx, principal); !errors.Is(err, auditUnavailable) {
		t.Fatalf("Logout() error = %v, want audit storage failure", err)
	}
	if _, err := svc.Authenticate(ctx, first.Token); err != nil {
		t.Fatalf("failed logout made current token unusable: %v", err)
	}
	firstTokenHash := sha256.Sum256([]byte(first.Token))
	storedSession, err := database.Store().SessionByTokenHash(ctx, firstTokenHash[:])
	if err != nil {
		t.Fatal(err)
	}
	if storedSession.RevokedAt != nil {
		t.Fatalf("failed logout persisted revoked_at = %v", storedSession.RevokedAt)
	}
	audits, err := database.Store().ListAudit(ctx, "session", first.Session.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 0 {
		t.Fatalf("failed logout persisted session.revoke audits = %#v", audits)
	}
	if _, err := svc.Authenticate(ctx, second.Token); err != nil {
		t.Fatalf("failed logout affected another active session: %v", err)
	}

	failingUnitOfWork.rejectSessionRevokeAudit = false
	if err := svc.Logout(ctx, principal); err != nil {
		t.Fatalf("Logout() retry error = %v", err)
	}
	if _, err := svc.Authenticate(ctx, first.Token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("successfully revoked token error = %v", err)
	}
	if _, err := svc.Authenticate(ctx, second.Token); err != nil {
		t.Fatalf("successful logout revoked another session: %v", err)
	}
	storedSession, err = database.Store().SessionByTokenHash(ctx, firstTokenHash[:])
	if err != nil {
		t.Fatal(err)
	}
	if storedSession.RevokedAt == nil {
		t.Fatal("successful logout did not persist revoked_at")
	}
	audits, err = database.Store().ListAudit(ctx, "session", first.Session.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 1 || audits[0].Action != "session.revoke" || audits[0].ObjectID != first.Session.ID {
		t.Fatalf("successful logout audits = %#v", audits)
	}
}
