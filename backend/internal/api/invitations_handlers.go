package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// NewInvitationHandlers serves administrators' invitations. The service checks
// the administrator role on every call. domains returns the domains the form
// may offer, sorted; the operator configuration decides them. Every change is
// written to activity.
func NewInvitationHandlers(service auth.Service, domains func() []string, activity ActivityLog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/invitations", handleListInvitations(service, domains))
	mux.HandleFunc("POST /api/v1/admin/invitations", handleCreateInvitation(service, activity))
	mux.HandleFunc("POST /api/v1/admin/invitations/{id}/resend", handleInvitationAction(service, service.ResendInvitation, "invitation.resend", activity))
	mux.HandleFunc("DELETE /api/v1/admin/invitations/{id}", handleInvitationAction(service, service.CancelInvitation, "invitation.remove", activity))
	return mux
}

func invitationJSON(i auth.Invitation) map[string]any {
	return map[string]any{
		"id": i.ID, "address": i.Address, "recoveryAddress": i.RecoveryAddress,
		"createdAt": i.CreatedAt.Format(time.RFC3339), "expiresAt": i.ExpiresAt.Format(time.RFC3339), "state": i.State,
	}
}

func handleListInvitations(service auth.Service, domains func() []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		available, err := service.InvitationsAvailable(r.Context(), inviter(caller))
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		if !available {
			writeInvitationError(w, auth.ErrInvitationsOff)
			return
		}
		list, err := service.ListInvitations(r.Context(), inviter(caller))
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, i := range list {
			out = append(out, invitationJSON(i))
		}
		offered := []string{}
		if domains != nil {
			offered = append(offered, domains()...)
		}
		writeJSON(w, http.StatusOK, map[string]any{"invitations": out, "domains": offered})
	}
}

type createInvitationBody struct {
	Address         string `json:"address"`
	RecoveryAddress string `json:"recoveryAddress"`
}

func handleCreateInvitation(service auth.Service, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req createInvitationBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		invitation, err := service.CreateInvitation(r.Context(), inviter(caller), req.Address, req.RecoveryAddress)
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		audit(r, activity, caller.ID, "invitation.add", invitation.Address)
		writeJSON(w, http.StatusCreated, invitationJSON(invitation))
	}
}

// handleInvitationAction runs action on the path's invitation and writes
// activityAction, naming the invitation by its address, read first since
// removing it takes it away.
func handleInvitationAction(service auth.Service, action func(ctx context.Context, by auth.Inviter, id string) error, activityAction string, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		id := r.PathValue("id")
		invitations, err := service.ListInvitations(r.Context(), inviter(caller))
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		target := id
		for _, i := range invitations {
			if i.ID == id {
				target = i.Address
			}
		}
		if err := action(r.Context(), inviter(caller), id); err != nil {
			writeInvitationError(w, err)
			return
		}
		audit(r, activity, caller.ID, activityAction, target)
		w.WriteHeader(http.StatusNoContent)
	}
}

type acceptInvitationBody struct {
	Token    string `json:"token"`    // never logged
	Password string `json:"password"` // never logged
}

func handleAcceptInvitation(service auth.Service, secureCookies bool, trustProxy []netip.Prefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req acceptInvitationBody
		if !decodeJSON(w, r, &req, invalidRequestBody) {
			return
		}
		result, err := service.AcceptInvitation(r.Context(), req.Token, req.Password, ClientIP(r, trustProxy))
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		writeLoginOutcome(w, result, nil, secureCookies)
	}
}

// inviter is the signed-in administrator; where the request came to doesn't
// matter, since an administrator may invite for any domain from any address.
func inviter(caller auth.User) auth.Inviter {
	return auth.Inviter{AdminUserID: caller.ID}
}

func writeInvitationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrNotAdministrator):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "administrator_required", "message": "administrators only"})
	case errors.Is(err, auth.ErrInvitationsOff):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "not set up on this server"})
	case errors.Is(err, auth.ErrAddressTaken), errors.Is(err, mailadmin.ErrAddressTaken):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "address_taken", "message": "That address already exists."})
	case errors.Is(err, auth.ErrDomainNotAllowed):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "domain_not_allowed", "message": "Invitations can't create mailboxes there."})
	case errors.Is(err, mailadmin.ErrForbidden), errors.Is(err, auth.ErrMailAdminKeyTooPowerful):
		// The operator's key is wrong; the log says how.
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error", "message": err.Error()})
	default:
		writeAccountAccessError(w, err)
	}
}
