package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// NewAdminHandlers builds an http.Handler serving the administrator-only
// account-recovery endpoints from docs/api/accounts.md#administrators:
// POST /api/v1/admin/users/{userID}/2fa/disable and
// GET /api/v1/admin/recovery-actions. Every handler here
// requires an authenticated caller (UserFromContext, set by RequireAccessToken
// -- see cmd/server/main.go's wiring); whether that caller
// is actually an administrator is re-verified inside auth.Service itself
// (ErrNotAdministrator), never trusted from
// the request here -- this handler layer only maps that sentinel to the
// documented 403 administrator_required response.
// Turning someone's two-factor off is written to activity.
func NewAdminHandlers(service auth.Service, activity ActivityLog) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/admin/users/{userID}/2fa/disable", handleAdminDisableTwoFactor(service, activity))
	mux.HandleFunc("GET /api/v1/admin/recovery-actions", handleListRecoveryActions(service))

	return mux
}

func handleAdminDisableTwoFactor(service auth.Service, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		targetUserID := r.PathValue("userID")

		err := service.AdminDisableTwoFactor(r.Context(), caller.ID, targetUserID)
		if err != nil {
			if errors.Is(err, auth.ErrNotAdministrator) {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error":   "administrator_required",
					"message": err.Error(),
				})
				return
			}
			// Any other failure means targetUserID doesn't exist,
			// which the contract answers with 404 Not Found.
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": "user not found",
			})
			return
		}

		// The person's address names them in the activity log; their id
		// stands in if they can't be read back.
		target := targetUserID
		if user, err := service.GetUser(r.Context(), targetUserID); err != nil {
			slog.Default().WarnContext(r.Context(), "admin: reading back the person whose two-factor was turned off failed", "userID", targetUserID, "error", err)
		} else {
			target = user.SignInSubject()
		}
		audit(r, activity, caller.ID, "user.disable_2fa", target, "userID", targetUserID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// recoveryActionResponse mirrors one entry of the
// GET /api/v1/admin/recovery-actions "actions" list shape.
type recoveryActionResponse struct {
	ID                  string    `json:"id"`
	AdministratorUserID string    `json:"administratorUserId"`
	AffectedUserID      string    `json:"affectedUserId"`
	Action              string    `json:"action"`
	CreatedAt           time.Time `json:"createdAt"`
}

func toRecoveryActionResponse(r auth.RecoveryActionRecord) recoveryActionResponse {
	return recoveryActionResponse{
		ID:                  r.ID,
		AdministratorUserID: r.AdministratorUserID,
		AffectedUserID:      r.AffectedUserID,
		Action:              r.Action,
		CreatedAt:           r.CreatedAt,
	}
}

func handleListRecoveryActions(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		records, err := service.ListRecoveryActions(r.Context(), caller.ID)
		if err != nil {
			if errors.Is(err, auth.ErrNotAdministrator) {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error":   "administrator_required",
					"message": err.Error(),
				})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		out := make([]recoveryActionResponse, 0, len(records))
		for _, rec := range records {
			out = append(out, toRecoveryActionResponse(rec))
		}
		writeJSON(w, http.StatusOK, map[string]any{"actions": out})
	}
}
