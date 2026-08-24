package httpapi

import (
	"net/http"

	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/domain"
	"github.com/11DingKing/shenzhen-light-mitigation-20260823/internal/service"
)

func (a *API) startMeasurement(w http.ResponseWriter, r *http.Request) {
	caseID, err := pathID(r, "caseID")
	if err != nil {
		writeError(w, err)
		return
	}
	measurement, err := a.service.StartMeasurement(r.Context(), principalFrom(r.Context()), caseID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, measurement)
}

type readingRequest struct {
	Position   string  `json:"position"`
	Lux        float64 `json:"lux"`
	MeasuredAt string  `json:"measured_at"`
	Sequence   int     `json:"sequence"`
}

func (a *API) addReading(w http.ResponseWriter, r *http.Request) {
	measurementID, err := pathID(r, "measurementID")
	if err != nil {
		writeError(w, err)
		return
	}
	var input readingRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	reading, err := a.service.AddReading(r.Context(), principalFrom(r.Context()), service.AddReadingInput{MeasurementID: measurementID, Position: input.Position, Lux: input.Lux, MeasuredAt: input.MeasuredAt, Sequence: input.Sequence})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, reading)
}

func (a *API) publishMeasurement(w http.ResponseWriter, r *http.Request) {
	measurementID, err := pathID(r, "measurementID")
	if err != nil {
		writeError(w, err)
		return
	}
	measurement, err := a.service.PublishMeasurement(r.Context(), principalFrom(r.Context()), measurementID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, measurement)
}

type proposedActionRequest struct {
	FixtureID   domain.ID                `json:"fixture_id"`
	Type        domain.FixtureActionType `json:"type"`
	TargetValue string                   `json:"target_value"`
}

type planRequest struct {
	CaseID         domain.ID               `json:"case_id"`
	MeasurementID  domain.ID               `json:"measurement_id"`
	Description    string                  `json:"description"`
	CutoffMinute   int                     `json:"cutoff_minute"`
	ExpectedMaxLux float64                 `json:"expected_max_lux"`
	Actions        []proposedActionRequest `json:"actions"`
}

func (a *API) proposePlan(w http.ResponseWriter, r *http.Request) {
	var input planRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	actions := make([]service.ProposedAction, 0, len(input.Actions))
	for _, item := range input.Actions {
		actions = append(actions, service.ProposedAction{FixtureID: item.FixtureID, Type: item.Type, TargetValue: item.TargetValue})
	}
	result, err := a.service.ProposePlan(r.Context(), principalFrom(r.Context()), service.ProposePlanInput{
		CaseID: input.CaseID, MeasurementID: input.MeasurementID, Description: input.Description,
		CutoffMinute: input.CutoffMinute, ExpectedMaxLux: input.ExpectedMaxLux, Actions: actions,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (a *API) acceptPlan(w http.ResponseWriter, r *http.Request) {
	planID, err := pathID(r, "planID")
	if err != nil {
		writeError(w, err)
		return
	}
	plan, err := a.service.AcceptPlan(r.Context(), principalFrom(r.Context()), planID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (a *API) approvePlan(w http.ResponseWriter, r *http.Request) {
	planID, err := pathID(r, "planID")
	if err != nil {
		writeError(w, err)
		return
	}
	plan, err := a.service.ApprovePlan(r.Context(), principalFrom(r.Context()), planID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (a *API) claimAction(w http.ResponseWriter, r *http.Request) {
	actionID, err := pathID(r, "actionID")
	if err != nil {
		writeError(w, err)
		return
	}
	action, err := a.service.ClaimFixtureAction(r.Context(), principalFrom(r.Context()), actionID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, action)
}

type completeActionRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
}

func (a *API) completeAction(w http.ResponseWriter, r *http.Request) {
	actionID, err := pathID(r, "actionID")
	if err != nil {
		writeError(w, err)
		return
	}
	var input completeActionRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	if err := a.service.CompleteFixtureAction(r.Context(), principalFrom(r.Context()), actionID, input.ExpectedVersion); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) startVerification(w http.ResponseWriter, r *http.Request) {
	caseID, err := pathID(r, "caseID")
	if err != nil {
		writeError(w, err)
		return
	}
	round, err := a.service.StartVerification(r.Context(), principalFrom(r.Context()), caseID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, round)
}

type verificationRequest struct {
	ObservedMaxLux float64 `json:"observed_max_lux"`
	ResidentAgreed bool    `json:"resident_agreed"`
	Notes          string  `json:"notes"`
}

func (a *API) completeVerification(w http.ResponseWriter, r *http.Request) {
	verificationID, err := pathID(r, "verificationID")
	if err != nil {
		writeError(w, err)
		return
	}
	var input verificationRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	round, err := a.service.CompleteVerification(r.Context(), principalFrom(r.Context()), service.CompleteVerificationInput{VerificationID: verificationID, ObservedMaxLux: input.ObservedMaxLux, ResidentAgreed: input.ResidentAgreed, Notes: input.Notes})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, round)
}

type reopenRequest struct {
	Reason string `json:"reason"`
}

func (a *API) reopenCase(w http.ResponseWriter, r *http.Request) {
	caseID, err := pathID(r, "caseID")
	if err != nil {
		writeError(w, err)
		return
	}
	var input reopenRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	item, err := a.service.ReopenCase(r.Context(), principalFrom(r.Context()), service.ReopenCaseInput{CaseID: caseID, IdempotencyKey: r.Header.Get("Idempotency-Key"), Reason: input.Reason})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
