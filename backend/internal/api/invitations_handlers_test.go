package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// invitationService answers the invitation calls and records who made them;
// everything else falls through to fakeAuthService, which panics.
type invitationService struct {
	*fakeAuthService
	mu        sync.Mutex
	inviters  []auth.Inviter
	createErr error
	list      []auth.Invitation
}

func (s *invitationService) record(by auth.Inviter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inviters = append(s.inviters, by)
}

func (s *invitationService) calls() []auth.Inviter {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]auth.Inviter(nil), s.inviters...)
}

func (s *invitationService) InvitationsAvailable(_ context.Context, by auth.Inviter) (bool, error) {
	s.record(by)
	return true, nil
}

func (s *invitationService) ListInvitations(_ context.Context, by auth.Inviter) ([]auth.Invitation, error) {
	s.record(by)
	return s.list, nil
}

func (s *invitationService) CreateInvitation(_ context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error) {
	s.record(by)
	if s.createErr != nil {
		return auth.Invitation{}, s.createErr
	}
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	return auth.Invitation{ID: "inv-1", Address: address, RecoveryAddress: recoveryAddress, CreatedAt: now, ExpiresAt: now.Add(72 * time.Hour), State: auth.InvitationPending}, nil
}

func (s *invitationService) ResendInvitation(_ context.Context, by auth.Inviter, _ string) error {
	s.record(by)
	return nil
}

func newInvitationService() *invitationService {
	return &invitationService{fakeAuthService: &fakeAuthService{}}
}

func serveInvitations(t *testing.T, h http.Handler, method, path, host, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	withUser(auth.User{ID: "admin-1", IsAdministrator: true}, h).ServeHTTP(rec, req)
	return rec
}

// The list carries the domains the form may offer, always as an array, so the
// form never has to tell "none" from "missing".
func TestListInvitations_Domains(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		domains func() []string
		want    string
	}{
		{name: "set up", domains: func() []string { return []string{"example.com", "example.org"} }, want: `["example.com","example.org"]`},
		{name: "none set up", domains: func() []string { return []string{} }, want: `[]`},
		{name: "a nil list", domains: func() []string { return nil }, want: `[]`},
		{name: "no list given", want: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newInvitationService()
			svc.list = []auth.Invitation{{ID: "inv-1", Address: "carol@example.com", State: auth.InvitationPending}}
			rec := serveInvitations(t, NewInvitationHandlers(svc, tc.domains, nil), http.MethodGet, "/api/v1/admin/invitations", "mail.example.net", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Invitations []map[string]any `json:"invitations"`
				Domains     json.RawMessage  `json:"domains"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v; body %s", err, rec.Body.String())
			}
			if string(body.Domains) != tc.want {
				t.Errorf("domains = %s, want %s", body.Domains, tc.want)
			}
			if len(body.Invitations) != 1 || body.Invitations[0]["address"] != "carol@example.com" {
				t.Errorf("invitations = %v", body.Invitations)
			}
		})
	}
}

// An administrator invites from whichever address they are at: the host
// reaches neither the service nor the answer.
func TestCreateInvitation_FromAnyHost(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"mail.example.com", "mail.example.net", ""} {
		t.Run(host, func(t *testing.T) {
			svc := newInvitationService()
			activity := &memActivity{}
			rec := serveInvitations(t, NewInvitationHandlers(svc, nil, activity), http.MethodPost, "/api/v1/admin/invitations", host,
				`{"address":"carol@example.com","recoveryAddress":"carol@example.net"}`)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			activity.expect(t, "admin-1 invitation.add carol@example.com")
			if got := svc.calls(); len(got) != 1 || got[0] != (auth.Inviter{AdminUserID: "admin-1"}) {
				t.Errorf("inviters = %+v", got)
			}
			if strings.Contains(rec.Body.String(), "wrong_address") {
				t.Errorf("body %s", rec.Body.String())
			}
		})
	}
}

// A domain invitations can't reach is still refused by name.
func TestCreateInvitation_DomainNotAllowed(t *testing.T) {
	t.Parallel()
	svc := newInvitationService()
	svc.createErr = auth.ErrDomainNotAllowed
	rec := serveInvitations(t, NewInvitationHandlers(svc, nil, nil), http.MethodPost, "/api/v1/admin/invitations", "mail.example.net",
		`{"address":"carol@example.edu","recoveryAddress":"carol@example.net"}`)
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body %s", err, rec.Body.String())
	}
	if rec.Code != http.StatusUnprocessableEntity || body.Error != "domain_not_allowed" {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestResendInvitation_FromAnyHost(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"mail.example.com", "mail.example.net"} {
		t.Run(host, func(t *testing.T) {
			svc := newInvitationService()
			svc.list = []auth.Invitation{{ID: "inv-1", Address: "carol@example.com"}}
			activity := &memActivity{}
			rec := serveInvitations(t, NewInvitationHandlers(svc, nil, activity), http.MethodPost, "/api/v1/admin/invitations/inv-1/resend", host, "")
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			// The list names the invitation in the activity log, then it is resent.
			if got := svc.calls(); len(got) != 2 || got[0] != (auth.Inviter{AdminUserID: "admin-1"}) || got[1] != got[0] {
				t.Errorf("inviters = %+v", got)
			}
			activity.expect(t, "admin-1 invitation.resend carol@example.com")
		})
	}
}
