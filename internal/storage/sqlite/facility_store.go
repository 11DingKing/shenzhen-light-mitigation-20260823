package sqlite

import (
	"context"
	"fmt"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
)

func (s *store) CreateFacility(ctx context.Context, facility domain.Facility) error {
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO facilities(id,name,operator_id,address,timezone,status,latitude,longitude,cutoff_minute,version,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, facility.ID, facility.Name, facility.OperatorID, facility.Address, facility.Timezone, facility.Status, facility.Latitude, facility.Longitude, facility.CutoffMinute, facility.Version, formatTime(facility.CreatedAt), formatTime(facility.UpdatedAt))
	return mapError("create facility", err)
}

func scanFacility(row interface{ Scan(...any) error }) (domain.Facility, error) {
	var facility domain.Facility
	var id, operatorID, status, created, updated string
	if err := row.Scan(&id, &facility.Name, &operatorID, &facility.Address, &facility.Timezone, &status, &facility.Latitude, &facility.Longitude, &facility.CutoffMinute, &facility.Version, &created, &updated); err != nil {
		return domain.Facility{}, err
	}
	facility.ID = domain.ID(id)
	facility.OperatorID = domain.ID(operatorID)
	facility.Status = domain.FacilityStatus(status)
	var err error
	if facility.CreatedAt, err = parseTime(created); err != nil {
		return domain.Facility{}, fmt.Errorf("parse facility created_at: %w", err)
	}
	if facility.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Facility{}, fmt.Errorf("parse facility updated_at: %w", err)
	}
	return facility, nil
}

func (s *store) FacilityByID(ctx context.Context, id domain.ID) (domain.Facility, error) {
	facility, err := scanFacility(s.queryer.QueryRowContext(ctx, `
		SELECT id,name,operator_id,address,timezone,status,latitude,longitude,cutoff_minute,version,created_at,updated_at
		FROM facilities WHERE id=?`, id))
	return facility, mapError("get facility", err)
}

func (s *store) UpdateFacility(ctx context.Context, facility domain.Facility, expectedVersion int64) error {
	result, err := s.queryer.ExecContext(ctx, `
		UPDATE facilities SET status=?,latitude=?,longitude=?,cutoff_minute=?,version=?,updated_at=?
		WHERE id=? AND version=?`, facility.Status, facility.Latitude, facility.Longitude, facility.CutoffMinute, facility.Version, formatTime(facility.UpdatedAt), facility.ID, expectedVersion)
	if err != nil {
		return mapError("update facility", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update facility rows: %w", err)
	}
	if rows != 1 {
		return domain.VersionConflictError{Entity: "facility", Expected: expectedVersion, Actual: facility.Version}
	}
	return nil
}

func (s *store) CreateZone(ctx context.Context, zone domain.ResidentialZone) error {
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO residential_zones(id,name,address,contact_user_id,window_count,sensitivity_lux,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)`, zone.ID, zone.Name, zone.Address, zone.ContactUserID, zone.WindowCount, zone.SensitivityLux, formatTime(zone.CreatedAt), formatTime(zone.UpdatedAt))
	return mapError("create residential zone", err)
}

func scanZone(row interface{ Scan(...any) error }) (domain.ResidentialZone, error) {
	var zone domain.ResidentialZone
	var id, contactID, created, updated string
	if err := row.Scan(&id, &zone.Name, &zone.Address, &contactID, &zone.WindowCount, &zone.SensitivityLux, &created, &updated); err != nil {
		return domain.ResidentialZone{}, err
	}
	zone.ID = domain.ID(id)
	zone.ContactUserID = domain.ID(contactID)
	var err error
	if zone.CreatedAt, err = parseTime(created); err != nil {
		return domain.ResidentialZone{}, fmt.Errorf("parse zone created_at: %w", err)
	}
	if zone.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.ResidentialZone{}, fmt.Errorf("parse zone updated_at: %w", err)
	}
	return zone, nil
}

func (s *store) ZoneByID(ctx context.Context, id domain.ID) (domain.ResidentialZone, error) {
	zone, err := scanZone(s.queryer.QueryRowContext(ctx, `
		SELECT id,name,address,contact_user_id,window_count,sensitivity_lux,created_at,updated_at
		FROM residential_zones WHERE id=?`, id))
	return zone, mapError("get residential zone", err)
}

func scanFixture(row interface{ Scan(...any) error }) (domain.Fixture, error) {
	var fixture domain.Fixture
	var id, facilityID, updated string
	if err := row.Scan(&id, &facilityID, &fixture.Label, &fixture.RowNumber, &fixture.Orientation, &fixture.Enabled, &fixture.Shielded, &fixture.AngleDegrees, &fixture.Version, &updated); err != nil {
		return domain.Fixture{}, err
	}
	fixture.ID = domain.ID(id)
	fixture.FacilityID = domain.ID(facilityID)
	var err error
	fixture.UpdatedAt, err = parseTime(updated)
	return fixture, err
}

func (s *store) CreateFixture(ctx context.Context, fixture domain.Fixture) error {
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO fixtures(id,facility_id,label,row_number,orientation,enabled,shielded,angle_degrees,version,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, fixture.ID, fixture.FacilityID, fixture.Label, fixture.RowNumber, fixture.Orientation, fixture.Enabled, fixture.Shielded, fixture.AngleDegrees, fixture.Version, formatTime(fixture.UpdatedAt))
	return mapError("create fixture", err)
}

func (s *store) FixtureByID(ctx context.Context, id domain.ID) (domain.Fixture, error) {
	fixture, err := scanFixture(s.queryer.QueryRowContext(ctx, `
		SELECT id,facility_id,label,row_number,orientation,enabled,shielded,angle_degrees,version,updated_at
		FROM fixtures WHERE id=?`, id))
	return fixture, mapError("get fixture", err)
}

func (s *store) ListFixtures(ctx context.Context, facilityID domain.ID) ([]domain.Fixture, error) {
	rows, err := s.queryer.QueryContext(ctx, `
		SELECT id,facility_id,label,row_number,orientation,enabled,shielded,angle_degrees,version,updated_at
		FROM fixtures WHERE facility_id=? ORDER BY row_number,label`, facilityID)
	if err != nil {
		return nil, mapError("list fixtures", err)
	}
	defer rows.Close()
	fixtures := make([]domain.Fixture, 0)
	for rows.Next() {
		fixture, scanErr := scanFixture(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan fixture: %w", scanErr)
		}
		fixtures = append(fixtures, fixture)
	}
	return fixtures, rows.Err()
}

func (s *store) UpdateFixture(ctx context.Context, fixture domain.Fixture, expectedVersion int64) error {
	result, err := s.queryer.ExecContext(ctx, `
		UPDATE fixtures SET enabled=?,shielded=?,angle_degrees=?,version=version+1,updated_at=?
		WHERE id=? AND version=?`, fixture.Enabled, fixture.Shielded, fixture.AngleDegrees, formatTime(fixture.UpdatedAt), fixture.ID, expectedVersion)
	if err != nil {
		return mapError("update fixture", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return domain.VersionConflictError{Entity: "fixture", Expected: expectedVersion, Actual: fixture.Version}
	}
	return nil
}
