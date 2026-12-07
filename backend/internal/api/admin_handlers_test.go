package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

func TestHandleAdminDisableTwoFactor_NoContent(t *testing.T) {
	t.Parallel()
	var gotAdminID, gotTargetID string
	bob := "bob@example.org"
	svc := &fakeAuthService{
		AdminDisableTwoFactorFunc: func(adminUserID, targetUserID string) error {
			gotAdminID, gotTargetID = adminUserID, targetUserID
			return nil
		},
		GetUserFunc: func(userID string) (auth.User, error) {
			return auth.User{ID: userID, SignInAddress: &bob}, nil
		},
	}
	activity := &memActivity{}
	handler := withUser(auth.User{ID: "admin-1"}, NewAdminHandlers(svc, activity))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/user-2/2fa/disable", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if gotAdminID != "admin-1" || gotTargetID != "user-2" {
		t.Errorf("AdminDisableTwoFactor got (%q, %q), want (%q, %q)", gotAdminID, gotTargetID, "admin-1", "user-2")
	}
	activity.expect(t, "admin-1 user.disable_2fa bob@example.org")
}

func TestHandleAdminDisableTwoFactor_NotAdministrator_403(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		AdminDisableTwoFactorFunc: func(adminUserID, targetUserID string) error {
			return auth.ErrNotAdministrator
		},
	}
	handler := withUser(auth.User{ID: "not-admin"}, NewAdminHandlers(svc, nil))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/user-2/2fa/disable", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "administrator_required" {
		t.Errorf("error code = %q, want %q", body.Error, "administrator_required")
	}
}

func TestHandleAdminDisableTwoFactor_TargetNotFound_404(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		AdminDisableTwoFactorFunc: func(adminUserID, targetUserID string) error {
			return errNotOwned
		},
	}
	handler := withUser(auth.User{ID: "admin-1"}, NewAdminHandlers(svc, nil))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/no-such-user/2fa/disable", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestHandleAdminDisableTwoFactor_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAdminHandlers(svc, nil) // no withUser wrapper -- no User in context

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/user-2/2fa/disable", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestHandleListRecoveryActions_OK(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	svc := &fakeAuthService{
		ListRecoveryActionsFunc: func(adminUserID string) ([]auth.RecoveryActionRecord, error) {
			if adminUserID != "admin-1" {
				t.Errorf("ListRecoveryActions got adminUserID = %q, want %q", adminUserID, "admin-1")
			}
			return []auth.RecoveryActionRecord{
				{
					ID:                  "rec-1",
					AdministratorUserID: "admin-1",
					AffectedUserID:      "user-2",
					Action:              auth.RecoveryActionDisableTwoFactor,
					CreatedAt:           createdAt,
				},
			}, nil
		},
	}
	handler := withUser(auth.User{ID: "admin-1"}, NewAdminHandlers(svc, nil))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/recovery-actions", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Actions []recoveryActionResponse `json:"actions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.Actions) != 1 {
		t.Fatalf("len(actions) = %d, want 1", len(body.Actions))
	}
	a := body.Actions[0]
	if a.ID != "rec-1" || a.AdministratorUserID != "admin-1" || a.AffectedUserID != "user-2" || a.Action != auth.RecoveryActionDisableTwoFactor {
		t.Errorf("actions[0] = %+v, unexpected", a)
	}
	if !a.CreatedAt.Equal(createdAt) {
		t.Errorf("CreatedAt = %v, want %v", a.CreatedAt, createdAt)
	}
}

func TestHandleListRecoveryActions_NotAdministrator_403(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{
		ListRecoveryActionsFunc: func(adminUserID string) ([]auth.RecoveryActionRecord, error) {
			return nil, auth.ErrNotAdministrator
		},
	}
	handler := withUser(auth.User{ID: "not-admin"}, NewAdminHandlers(svc, nil))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/recovery-actions", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "administrator_required" {
		t.Errorf("error code = %q, want %q", body.Error, "administrator_required")
	}
}

func TestHandleListRecoveryActions_Unauthenticated(t *testing.T) {
	t.Parallel()
	svc := &fakeAuthService{}
	handler := NewAdminHandlers(svc, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/recovery-actions", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}
