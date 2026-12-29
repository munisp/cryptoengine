package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
)

type passkeyBeginResponse struct {
	ChallengeID string `json:"challengeId"`
	UserID      string `json:"userId,omitempty"`
	Options     any    `json:"options"`
}

func (s *Server) beginPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	id, options, err := s.passkeys.BeginRegistration(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey_registration_failed", "Could not start passkey registration")
		return
	}
	writeJSON(w, http.StatusOK, passkeyBeginResponse{ChallengeID: id, Options: options})
}

func (s *Server) finishPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ChallengeID string          `json:"challengeId"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := decodeJSON(w, r, &input); err != nil || len(input.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid passkey registration")
		return
	}
	credential, err := s.passkeys.FinishRegistration(r.Context(), currentUser(r).ID, input.ChallengeID, input.Name, input.Credential)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey_registration_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, credential)
}

func (s *Server) beginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "An account email is required")
		return
	}
	id, userID, options, err := s.passkeys.BeginLogin(r.Context(), input.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "passkey_login_failed", "Passkey login is unavailable for this account")
		return
	}
	writeJSON(w, http.StatusOK, passkeyBeginResponse{ChallengeID: id, UserID: userID, Options: options})
}

func (s *Server) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ChallengeID string          `json:"challengeId"`
		UserID      string          `json:"userId"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := decodeJSON(w, r, &input); err != nil || len(input.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid passkey assertion")
		return
	}
	session, err := s.passkeys.FinishLogin(r.Context(), input.UserID, input.ChallengeID, input.Credential)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "passkey_login_failed", "Passkey verification failed")
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (s *Server) passkeyCredentials(w http.ResponseWriter, r *http.Request) {
	items, err := s.passkeys.List(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "passkeys_failed", "Could not load passkeys")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) revokePasskey(w http.ResponseWriter, r *http.Request) {
	if err := s.passkeys.Revoke(r.Context(), currentUser(r).ID, chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusNotFound, "passkey_not_found", "Passkey not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}
