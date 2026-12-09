package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// PeopleAdminAuth is what the admin app's people routes need from the auth
// service.
type PeopleAdminAuth interface {
	RequireAdministrator(ctx context.Context, userID string) error
	ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error)
	SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (auth.User, error)
	GetUser(ctx context.Context, userID string) (auth.User, error)
	EndSessions(ctx context.Context, userID string) error
	ListSessions(ctx context.Context, userID, currentSession string) ([]auth.LiveSession, error)
	EndSession(ctx context.Context, userID, sessionID, currentSession string) error
}

// PeopleAdmin is what the admin app's routes that don't need the mail server
// act on: who may administer, the activity log, and the app itself.
type PeopleAdmin struct {
	Auth     PeopleAdminAuth
	Activity ActivityLog
	// Webmail is the default webmail address in force, "" for none; nil
	// for none.
	Webmail func() string
	// Server is the bundled mail server, for its version; nil without one.
	Server *mailadmin.Mox
	// PublicAddresses are the server's own public addresses; nil for none.
	PublicAddresses func(ctx context.Context) publicaddr.Addresses
}

// publicAddresses answers get's addresses, none when get is nil.
func publicAddresses(ctx context.Context, get func(ctx context.Context) publicaddr.Addresses) publicaddr.Addresses {
	if get == nil {
		return publicaddr.Addresses{}
	}
	return get(ctx)
}

// PeopleAdminRoutes are the patterns NewPeopleAdminHandlers serves.
var PeopleAdminRoutes = []string{
	"GET /api/v1/admin/users",
	"PUT /api/v1/admin/users/{id}/administrator",
	"POST /api/v1/admin/users/{id}/sign-out",
	"GET /api/v1/admin/activity",
	"GET /api/v1/admin/app",
	"GET /api/v1/admin/users/{id}/sessions",
	"DELETE /api/v1/admin/users/{id}/sessions/{sid}",
}

// NewPeopleAdminHandlers serves the administrators, the activity log and the
// app's own settings. These work whether or not the mail server answers.
func NewPeopleAdminHandlers(d PeopleAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(PeopleAdminRoutes[0], adminOnly(d.Auth, d.listUsers))
	mux.Handle(PeopleAdminRoutes[1], adminOnly(d.Auth, d.setAdministrator))
	mux.Handle(PeopleAdminRoutes[2], adminOnly(d.Auth, d.signOut))
	mux.Handle(PeopleAdminRoutes[3], adminOnly(d.Auth, listActivity(d.Activity)))
	mux.Handle(PeopleAdminRoutes[4], adminOnly(d.Auth, d.app))
	mux.Handle(PeopleAdminRoutes[5], adminOnly(d.Auth, d.listSessions))
	mux.Handle(PeopleAdminRoutes[6], adminOnly(d.Auth, d.endSession))
	return mux
}

func (d PeopleAdmin) listUsers(w http.ResponseWriter, r *http.Request, adminID string) {
	users, err := d.Auth.ListUsers(r.Context(), adminID)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		out = append(out, map[string]any{
			"id": u.ID, "address": u.Address, "administrator": u.IsAdministrator,
			"twoFactor": u.TwoFactor, "createdAt": rfc3339(u.CreatedAt),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func writeUserNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "user not found"})
}

func (d PeopleAdmin) setAdministrator(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Administrator *bool `json:"administrator"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Administrator == nil {
		writeInvalid(w, "administrator", "administrator is required")
		return
	}
	target, err := d.Auth.SetAdministrator(r.Context(), adminID, r.PathValue("id"), *body.Administrator)
	switch {
	case errors.Is(err, auth.ErrLastAdministrator):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_administrator", "message": "Someone else must be an administrator first."})
		return
	case errors.Is(err, auth.ErrUserNotFound):
		writeUserNotFound(w)
		return
	case err != nil:
		writeMailAdminError(w, r, err)
		return
	}
	action := "user.revoke_admin"
	if *body.Administrator {
		action = "user.grant_admin"
	}
	audit(r, d.Activity, adminID, action, target.SignInSubject(), "userID", target.ID)
	w.WriteHeader(http.StatusNoContent)
}

// signOut ends every session of the person, the caller's own too when it is
// them, and closes the mail connections kept open for them.
func (d PeopleAdmin) signOut(w http.ResponseWriter, r *http.Request, adminID string) {
	target, ok := d.targetUser(w, r)
	if !ok {
		return
	}
	if err := d.Auth.EndSessions(r.Context(), target.ID); err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "user.sign_out", target.SignInSubject(), "userID", target.ID)
	w.WriteHeader(http.StatusNoContent)
}

// targetUser answers 404 for a person who isn't there, and returns them
// when they are.
func (d PeopleAdmin) targetUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	target, err := d.Auth.GetUser(r.Context(), r.PathValue("id"))
	if errors.Is(err, auth.ErrUserNotFound) {
		writeUserNotFound(w)
		return auth.User{}, false
	}
	if err != nil {
		writeInternalError(w, r, err)
		return auth.User{}, false
	}
	return target, true
}

// listSessions lists what the person has signed in now; the
// administrator's own session is marked current when the person is them.
func (d PeopleAdmin) listSessions(w http.ResponseWriter, r *http.Request, _ string) {
	target, ok := d.targetUser(w, r)
	if !ok {
		return
	}
	list, err := d.Auth.ListSessions(r.Context(), target.ID, sessionCookie(r))
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, liveSessionsJSON(list))
}

// endSession signs out one of the person's sessions; the administrator's
// own session is refused, as signing out ends that.
func (d PeopleAdmin) endSession(w http.ResponseWriter, r *http.Request, adminID string) {
	target, ok := d.targetUser(w, r)
	if !ok {
		return
	}
	if !writeEndSessionError(w, r, d.Auth.EndSession(r.Context(), target.ID, r.PathValue("sid"), sessionCookie(r))) {
		return
	}
	audit(r, d.Activity, adminID, "user.end_session", target.SignInSubject(), "userID", target.ID)
	w.WriteHeader(http.StatusNoContent)
}

// versionWait bounds how long the app's settings wait for the mail server's
// version: the app shows without it.
const versionWait = 3 * time.Second

// app answers what the admin app's frame needs: where the webmail is, the
// mail server's version (null when there is no mail server or it doesn't
// answer), whether Eigenpost installed that server, and the server's public
// addresses for the records an admin host needs.
func (d PeopleAdmin) app(w http.ResponseWriter, r *http.Request, _ string) {
	var version any
	if d.Server != nil {
		ctx, cancel := context.WithTimeout(r.Context(), versionWait)
		v, err := d.Server.Version(ctx)
		cancel()
		if err != nil {
			slog.Default().WarnContext(r.Context(), "admin: the mail server's version is unknown", "error", err)
		} else {
			version = v
		}
	}
	webmail := ""
	if d.Webmail != nil {
		webmail = d.Webmail()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"webmailUrl": orNull(webmail), "version": version, "bundled": d.Server != nil,
		"publicAddresses": publicAddresses(r.Context(), d.PublicAddresses),
	})
}
