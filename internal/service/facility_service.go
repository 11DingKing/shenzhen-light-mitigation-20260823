package service

import (
	"context"
	"fmt"
	"math"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/repository"
)

type CreateFacilityInput struct {
	Name         string
	OperatorID   domain.ID
	Address      string
	Timezone     string
	CutoffMinute int
	Latitude     float64
	Longitude    float64
}

func (s *Service) CreateFacility(ctx context.Context, principal Principal, input CreateFacilityInput) (domain.Facility, error) {
	if err := requireAction(principal, "admin:manage"); err != nil {
		return domain.Facility{}, err
	}
	operator, err := s.uow.Store().UserByID(ctx, input.OperatorID)
	if err != nil {
		return domain.Facility{}, fmt.Errorf("operator: %w", err)
	}
	if !operator.Active || (operator.Role != domain.RoleOperator && operator.Role != domain.RoleAdmin) {
		return domain.Facility{}, domain.FieldError{Field: "operator_id", Message: "must reference an active operator"}
	}
	id, err := domain.NewID("facility")
	if err != nil {
		return domain.Facility{}, err
	}
	now := s.clock.Now()
	facility, err := domain.NewFacility(id, input.Name, input.OperatorID, input.Address, input.Timezone, input.CutoffMinute, now)
	if err != nil {
		return domain.Facility{}, err
	}
	if math.IsNaN(input.Latitude) || math.IsInf(input.Latitude, 0) || math.IsNaN(input.Longitude) || math.IsInf(input.Longitude, 0) || input.Latitude < -90 || input.Latitude > 90 || input.Longitude < -180 || input.Longitude > 180 {
		return domain.Facility{}, domain.FieldError{Field: "coordinates", Message: "are outside geographic bounds"}
	}
	facility.Latitude = input.Latitude
	facility.Longitude = input.Longitude
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		if err := store.CreateFacility(ctx, facility); err != nil {
			return err
		}
		audit, err := newAudit(principal.User.ID, "facility.create", "facility", facility.ID, "success", map[string]string{"operator_id": input.OperatorID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendAudit(ctx, audit)
	})
	return facility, err
}

type CreateZoneInput struct {
	Name           string
	Address        string
	ContactUserID  domain.ID
	WindowCount    int
	SensitivityLux float64
}

func (s *Service) CreateResidentialZone(ctx context.Context, principal Principal, input CreateZoneInput) (domain.ResidentialZone, error) {
	if err := requireAction(principal, "admin:manage"); err != nil {
		return domain.ResidentialZone{}, err
	}
	contact, err := s.uow.Store().UserByID(ctx, input.ContactUserID)
	if err != nil {
		return domain.ResidentialZone{}, fmt.Errorf("contact: %w", err)
	}
	if !contact.Active || (contact.Role != domain.RoleResidentLiaison && contact.Role != domain.RoleAdmin) {
		return domain.ResidentialZone{}, domain.FieldError{Field: "contact_user_id", Message: "must reference an active resident liaison"}
	}
	id, err := domain.NewID("zone")
	if err != nil {
		return domain.ResidentialZone{}, err
	}
	now := s.clock.Now()
	zone, err := domain.NewResidentialZone(id, input.Name, input.Address, input.ContactUserID, input.WindowCount, input.SensitivityLux, now)
	if err != nil {
		return domain.ResidentialZone{}, err
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		if err := store.CreateZone(ctx, zone); err != nil {
			return err
		}
		audit, err := newAudit(principal.User.ID, "zone.create", "residential_zone", zone.ID, "success", map[string]string{"contact_user_id": contact.ID.String()}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendAudit(ctx, audit)
	})
	return zone, err
}

type CreateFixtureInput struct {
	FacilityID  domain.ID
	Label       string
	RowNumber   int
	Orientation string
	Angle       float64
}

func (s *Service) CreateFixture(ctx context.Context, principal Principal, input CreateFixtureInput) (domain.Fixture, error) {
	if err := requireAction(principal, "admin:manage"); err != nil {
		return domain.Fixture{}, err
	}
	if _, err := s.uow.Store().FacilityByID(ctx, input.FacilityID); err != nil {
		return domain.Fixture{}, fmt.Errorf("facility: %w", err)
	}
	id, err := domain.NewID("fixture")
	if err != nil {
		return domain.Fixture{}, err
	}
	now := s.clock.Now()
	fixture, err := domain.NewFixture(id, input.FacilityID, input.Label, input.RowNumber, input.Orientation, input.Angle, now)
	if err != nil {
		return domain.Fixture{}, err
	}
	err = s.uow.WithinTx(ctx, func(store repository.Store) error {
		if err := store.CreateFixture(ctx, fixture); err != nil {
			return err
		}
		audit, err := newAudit(principal.User.ID, "fixture.create", "fixture", fixture.ID, "success", map[string]string{"facility_id": fixture.FacilityID.String(), "row": fmt.Sprint(fixture.RowNumber)}, requestID(ctx), now)
		if err != nil {
			return err
		}
		return store.AppendAudit(ctx, audit)
	})
	return fixture, err
}

func (s *Service) ListFixtures(ctx context.Context, principal Principal, facilityID domain.ID) ([]domain.Fixture, error) {
	if err := requireAction(principal, "case:view"); err != nil {
		return nil, err
	}
	items, err := s.uow.Store().ListFixtures(ctx, facilityID)
	if err != nil {
		return nil, err
	}
	result := make([]domain.Fixture, len(items))
	copy(result, items)
	return result, nil
}
