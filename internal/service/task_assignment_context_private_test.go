package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

type assignmentCancelUOW struct {
	inner   repository.UnitOfWork
	reached chan struct{}
	release chan struct{}
}

func (u *assignmentCancelUOW) Store() repository.Store { return u.inner.Store() }

func (u *assignmentCancelUOW) WithinTx(ctx context.Context, operation func(repository.Store) error) error {
	return u.inner.WithinTx(ctx, func(store repository.Store) error {
		return operation(&assignmentCancelStore{Store: store, reached: u.reached, release: u.release})
	})
}

type assignmentCancelStore struct {
	repository.Store
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *assignmentCancelStore) UpdateCase(ctx context.Context, item domain.LightCase, expectedVersion int64) error {
	err := s.Store.UpdateCase(ctx, item, expectedVersion)
	s.once.Do(func() { close(s.reached) })
	<-s.release
	return err
}

func TestCancelledCaseAssignmentLeavesNoState(t *testing.T) {
	f := newServiceFixture(t)
	submitted, err := f.service.SubmitCase(context.Background(), f.liaison, service.SubmitCaseInput{
		FacilityID: f.facility.ID, ResidentialZoneID: f.zone.ID,
		Title: "Dispatch assignment cancellation", Description: "The browser disconnects while the duty officer claims the case.",
		Priority: 3, IdempotencyKey: "assignment-cancel-001",
	})
	if err != nil {
		t.Fatal(err)
	}
	reached := make(chan struct{})
	release := make(chan struct{})
	cancelUOW := &assignmentCancelUOW{inner: f.database, reached: reached, release: release}
	cancelService := service.New(cancelUOW, f.clock, 12*time.Hour)
	requestCtx, cancel := context.WithCancel(context.Background())
	resultCh := make(chan error, 1)
	go func() {
		_, assignErr := cancelService.AssignCase(requestCtx, f.officer, service.AssignCaseInput{
			CaseID: submitted.Case.ID, ExpectedVersion: submitted.Case.Version, OwnerID: f.officer.User.ID,
		})
		resultCh <- assignErr
	}()
	<-reached
	cancel()
	close(release)
	if err := <-resultCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled AssignCase() error = %v, want context.Canceled", err)
	}

	after, err := f.service.GetCase(context.Background(), f.liaison, submitted.Case.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != domain.CaseSubmitted || after.OwnerID != nil || after.Version != submitted.Case.Version {
		t.Fatalf("case after cancelled assignment = %#v, want submitted with no owner and unchanged version", after)
	}
	events, err := f.database.Store().ListCaseEvents(context.Background(), submitted.Case.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "case.assigned" {
			t.Fatal("case.assigned event persisted after cancelled assignment")
		}
	}
	audits, err := f.database.Store().ListAudit(context.Background(), "light_case", submitted.Case.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, audit := range audits {
		if audit.Action == "case.assign" {
			t.Fatal("case.assign audit persisted after cancelled assignment")
		}
	}

	assigned, err := f.service.AssignCase(context.Background(), f.officer, service.AssignCaseInput{
		CaseID: submitted.Case.ID, ExpectedVersion: submitted.Case.Version, OwnerID: f.officer.User.ID,
	})
	if err != nil || assigned.Status != domain.CaseTriaged || assigned.OwnerID == nil || *assigned.OwnerID != f.officer.User.ID {
		t.Fatalf("retry AssignCase() = %#v, %v", assigned, err)
	}
	events, err = f.database.Store().ListCaseEvents(context.Background(), submitted.Case.ID)
	if err != nil {
		t.Fatal(err)
	}
	assignedEvents := 0
	for _, event := range events {
		if event.Type == "case.assigned" {
			assignedEvents++
		}
	}
	if assignedEvents != 1 {
		t.Fatalf("case.assigned events after retry = %d, want 1", assignedEvents)
	}
	audits, err = f.database.Store().ListAudit(context.Background(), "light_case", submitted.Case.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	assignedAudits := 0
	for _, audit := range audits {
		if audit.Action == "case.assign" {
			assignedAudits++
		}
	}
	if assignedAudits != 1 {
		t.Fatalf("case.assign audits after retry = %d, want 1", assignedAudits)
	}
}
