package sqlite

import (
	"context"
	"database/sql"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
)

func (s *store) CreateVerification(ctx context.Context, round domain.VerificationRound) error {
	_, err := s.queryer.ExecContext(ctx, `
		INSERT INTO verification_rounds(id,case_id,plan_id,inspector_id,status,observed_max_lux,resident_agreed,notes,version,created_at,completed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, round.ID, round.CaseID, round.PlanID, round.InspectorID, round.Status, round.ObservedMaxLux, round.ResidentAgreed, round.Notes, round.Version, formatTime(round.CreatedAt), nullableTime(round.CompletedAt))
	return mapError("create verification round", err)
}

func scanVerification(row interface{ Scan(...any) error }) (domain.VerificationRound, error) {
	var round domain.VerificationRound
	var id, caseID, planID, inspectorID, status, created string
	var completed sql.NullString
	if err := row.Scan(&id, &caseID, &planID, &inspectorID, &status, &round.ObservedMaxLux, &round.ResidentAgreed, &round.Notes, &round.Version, &created, &completed); err != nil {
		return domain.VerificationRound{}, err
	}
	round.ID, round.CaseID, round.PlanID, round.InspectorID = domain.ID(id), domain.ID(caseID), domain.ID(planID), domain.ID(inspectorID)
	round.Status = domain.VerificationStatus(status)
	var err error
	if round.CreatedAt, err = parseTime(created); err != nil {
		return domain.VerificationRound{}, err
	}
	if completed.Valid {
		value, parseErr := parseTime(completed.String)
		if parseErr != nil {
			return domain.VerificationRound{}, parseErr
		}
		round.CompletedAt = &value
	}
	return round, nil
}

const selectVerification = `SELECT id,case_id,plan_id,inspector_id,status,observed_max_lux,resident_agreed,notes,version,created_at,completed_at FROM verification_rounds`

func (s *store) VerificationByID(ctx context.Context, id domain.ID) (domain.VerificationRound, error) {
	round, err := scanVerification(s.queryer.QueryRowContext(ctx, selectVerification+` WHERE id=?`, id))
	return round, mapError("get verification round", err)
}

func (s *store) OpenVerificationForCase(ctx context.Context, caseID domain.ID) (domain.VerificationRound, error) {
	round, err := scanVerification(s.queryer.QueryRowContext(ctx, selectVerification+` WHERE case_id=? AND status='open'`, caseID))
	return round, mapError("get open verification round", err)
}

func (s *store) UpdateVerification(ctx context.Context, round domain.VerificationRound, expectedVersion int64) error {
	result, err := s.queryer.ExecContext(ctx, `
		UPDATE verification_rounds SET status=?,observed_max_lux=?,resident_agreed=?,notes=?,version=?,completed_at=? WHERE id=? AND version=?`, round.Status, round.ObservedMaxLux, round.ResidentAgreed, round.Notes, round.Version, nullableTime(round.CompletedAt), round.ID, expectedVersion)
	if err != nil {
		return mapError("update verification round", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return domain.VersionConflictError{Entity: "verification_round", Expected: expectedVersion, Actual: round.Version}
	}
	return nil
}
