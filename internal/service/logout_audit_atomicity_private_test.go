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

type logoutAuditFailureStore struct {
	repository.Store
	appendErr error
}

func (s *logoutAuditFailureStore) AppendAudit(ctx context.Context, event domain.AuditEvent) error {
	if s.appendErr != nil {
		return s.appendErr
	}
	return s.Store.AppendAudit(ctx, event)
}

type logoutAuditFailureUOW struct {
	repository.UnitOfWork
	store *logoutAuditFailureStore
}

func (u *logoutAuditFailureUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.UnitOfWork.WithinTx(ctx, func(store repository.Store) error {
		return operation(&logoutAuditFailureStore{Store: store, appendErr: u.store.appendErr})
	})
}

func (u *logoutAuditFailureUOW) Store() repository.Store { return u.store }

func TestLogoutAuditFailurePreservesSessionAndRetry(t *testing.T) {
	f := newServiceFixture(t)
	auditFailure := errors.New("audit persistence temporarily unavailable")
	store := &logoutAuditFailureStore{Store: f.database.Store(), appendErr: auditFailure}
	sut := service.New(&logoutAuditFailureUOW{UnitOfWork: f.database, store: store}, f.clock, 12*time.Hour)
	first, err := f.service.Login(context.Background(), service.LoginInput{
		Email: "admin@example.com", Password: "administrator-password", UserAgent: "logout-test-1", IP: "127.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	firstPrincipal, err := f.service.Authenticate(context.Background(), first.Token)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.service.Login(context.Background(), service.LoginInput{
		Email: "admin@example.com", Password: "administrator-password", UserAgent: "logout-test-2", IP: "127.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Authenticate(context.Background(), second.Token); err != nil {
		t.Fatal(err)
	}

	if err := sut.Logout(context.Background(), firstPrincipal); !errors.Is(err, auditFailure) {
		t.Fatal("Logout() succeeded while audit persistence was rejected")
	}
	if _, err := f.service.Authenticate(context.Background(), first.Token); err != nil {
		t.Fatalf("session after failed logout = %v", err)
	}
	if _, err := f.service.Authenticate(context.Background(), second.Token); err != nil {
		t.Fatalf("other session after failed logout = %v", err)
	}
	events, err := f.database.Store().ListAudit(context.Background(), "session", first.Session.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("audit events after failed logout = %#v", events)
	}

	store.appendErr = nil
	if err := sut.Logout(context.Background(), firstPrincipal); err != nil {
		t.Fatalf("retry Logout() error = %v", err)
	}
	if _, err := f.service.Authenticate(context.Background(), first.Token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("retried session authentication error = %v", err)
	}
	if _, err := f.service.Authenticate(context.Background(), second.Token); err != nil {
		t.Fatalf("other session after successful retry = %v", err)
	}
	events, err = f.database.Store().ListAudit(context.Background(), "session", first.Session.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Action != "session.revoke" || events[0].ObjectID != first.Session.ID || events[0].ActorID != firstPrincipal.User.ID {
		t.Fatalf("retry audit events = %#v", events)
	}
}
