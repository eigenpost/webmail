package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// assertNoServerName is the check in docs/api/errors.md#test-vectors-no-server-names: no response body
// names the mail server, in any field.
func assertNoServerName(t *testing.T, body string) {
	t.Helper()
	for _, name := range []string{"example.net", "192.0.2.7"} {
		if strings.Contains(body, name) {
			t.Errorf("body names the mail server (%s): %s", name, body)
		}
	}
}

// §6's underlying errors, which only the log may see.
var (
	errDialHost   = errors.New("dial tcp mail.example.net:993: i/o timeout")
	errDialIP     = errors.New("dial tcp 192.0.2.7:4190: connection refused")
	errAuthFailed = errors.New("NO [AUTHENTICATIONFAILED] mail.example.net rejected")
)

// serverErrors is every shape those errors reach a writer in.
func serverErrors() map[string]error {
	wrapped := func(err error) error { return fmt.Errorf("imap: list: %w", err) }
	out := map[string]error{
		"dial host, unavailable": &imap.ErrUnavailable{Err: errDialHost},
		"dial ip, unavailable":   &imap.ErrUnavailable{Err: errDialIP},
		"dial host, wrapped":     wrapped(&imap.ErrUnavailable{Err: errDialHost}),
		"dial host, plain":       errDialHost,
		"dial ip, plain":         errDialIP,
		"sign-in refused":        &imap.ErrReauthRequired{Err: errAuthFailed},
		"sign-in refused, smtp":  &smtp.ErrReauthRequired{Err: errAuthFailed},
		"sign-in refused, sieve": &sieve.ErrReauthRequired{Err: errAuthFailed},
		"sign-in text, plain":    errAuthFailed,
		"unsupported":            &imap.ErrUnsupported{Capability: "MOVE at mail.example.net"},
		"not found":              &imap.ErrNotFound{Folder: "mail.example.net", Err: errAuthFailed},
		"folder gone":            fmt.Errorf("%w: at mail.example.net", imap.ErrFolderGone),
		"protected":              &imap.ErrProtectedFolder{Folder: "mail.example.net"},
		"stale":                  &imap.ErrUIDValidityChanged{},
		"uid unknown":            &imap.ErrUIDUnknown{Folder: "Drafts", Err: errDialHost},
		"draft gone":             &imap.ErrDraftGone{UID: 7},
		"send rejected":          &smtp.SendRejected{Rejected: map[string]string{"bob@example.com": "550 mail.example.net says no"}, Err: errAuthFailed},
		"send refused":           &smtp.SendRejected{Err: errAuthFailed},
		"script refused":         &sieve.ScriptRejected{Name: "x", Reason: "mail.example.net: no", Err: errAuthFailed},
		"no script":              &sieve.ScriptRejected{Name: "x", Reason: "mail.example.net: gone", Code: "NONEXISTENT"},
		"context deadline":       fmt.Errorf("%w at 192.0.2.7", context.DeadlineExceeded),
	}
	invalid := make(map[string]error, len(out))
	for name, err := range out {
		invalid["invalid account: "+name] = &auth.ErrInvalidAccount{Err: err}
	}
	maps.Copy(out, invalid)
	return out
}

// TestErrorWriters_NeverNameTheServer runs every error writer with §6's
// inputs. The one thing kept is a refused script's reason on the script
// routes, which §6 keeps so the person can fix the script: that pair isn't
// run here (TestWriteSieveError_KeepsTheScriptsReason covers it).
func TestErrorWriters_NeverNameTheServer(t *testing.T) {
	t.Parallel()
	writers := map[string]func(http.ResponseWriter, *http.Request, error){
		"writeImapError":           writeImapError,
		"writeFolderMutationError": writeFolderMutationError,
		"writeJunkFolderError":     writeJunkFolderError,
		"writeDraftError":          writeDraftError,
		"writeSmtpError":           writeSmtpError,
		"writeAddAccountError":     writeAddAccountError,
		"writeAutoReplyError":      writeAutoReplyError,
		"writeInternalError":       writeInternalError,
		"writeSieveError": func(w http.ResponseWriter, r *http.Request, err error) {
			writeSieveError(w, r, err, false)
		},
		"writeSieveError, GET": func(w http.ResponseWriter, r *http.Request, err error) {
			writeSieveError(w, r, err, true)
		},
		"writePreferencesError": func(w http.ResponseWriter, r *http.Request, err error) {
			writePreferencesError(w, r, "patch", err)
		},
		"writeTrustedSendersError": func(w http.ResponseWriter, r *http.Request, err error) {
			writeTrustedSendersError(w, r, "add", err)
		},
		"writeSignaturesError": func(w http.ResponseWriter, r *http.Request, err error) {
			writeSignaturesError(w, r, "add", err)
		},
	}
	for writer, write := range writers {
		for input, err := range serverErrors() {
			if writer == "writeSieveError" && strings.HasSuffix(input, "script refused") {
				continue
			}
			t.Run(writer+"/"+input, func(t *testing.T) {
				rec := httptest.NewRecorder()
				write(rec, httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/x", nil), err)
				if rec.Code < 400 {
					t.Fatalf("status = %d, want an error", rec.Code)
				}
				if decodeBody(t, rec)["error"] == nil {
					t.Errorf("body has no error code: %s", rec.Body.String())
				}
				assertNoServerName(t, rec.Body.String())
			})
		}
	}
}

// TestBulkTargetError: a bulk target's error is its code or a fixed message.
func TestBulkTargetError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"dial host", &imap.ErrUnavailable{Err: errDialHost}, msgMailUnavailable},
		{"dial ip", &imap.ErrUnavailable{Err: errDialIP}, msgMailUnavailable},
		{"sign-in", &imap.ErrReauthRequired{Err: errAuthFailed}, msgMailSignIn},
		{"unsupported", &imap.ErrUnsupported{Capability: "MOVE"}, msgMailUnsupported},
		{"refused", errAuthFailed, msgMailRefused},
		{"stale", fmt.Errorf("imap: bulk: %w", &imap.ErrUIDValidityChanged{}), "uid_validity_changed: " + uidValidityChangedMessage},
		{"already there", fmt.Errorf("x: %w", &imap.ErrAlreadyThere{Folder: "Junk"}), "already_there"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := bulkTargetError(tt.err); got != tt.want {
				t.Fatalf("bulkTargetError = %q, want %q", got, tt.want)
			}
		})
	}
	for input, err := range serverErrors() {
		t.Run("no name/"+input, func(t *testing.T) {
			assertNoServerName(t, bulkTargetError(err))
		})
	}
}

// TestPublicMailMessage_Vectors is §6's first table, on the writers whose
// status lets the fixed message through (invalid_account and bulk targets;
// a 5xx carries the generic message, TestErrorMessages).
func TestPublicMailMessage_Vectors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"dial tcp mail.example.net:993: i/o timeout", &imap.ErrUnavailable{Err: errDialHost}, "Mail server did not respond"},
		{"dial tcp 192.0.2.7:4190: connection refused", &sieve.ErrUnavailable{Err: errDialIP}, "Mail server did not respond"},
		{"NO [AUTHENTICATIONFAILED] mail.example.net rejected", &imap.ErrReauthRequired{Err: errAuthFailed}, "Sign-in to the mail server failed"},
		{"smtp sign-in", &smtp.ErrReauthRequired{Err: errAuthFailed}, "Sign-in to the mail server failed"},
		{"sieve sign-in", &sieve.ErrReauthRequired{Err: errAuthFailed}, "Sign-in to the mail server failed"},
		{"imap unsupported", &imap.ErrUnsupported{Capability: "IDLE"}, "Not supported by the mail server"},
		{"smtp unsupported", &smtp.ErrUnsupported{Capability: "AUTH"}, "Not supported by the mail server"},
		{"sieve unsupported", &sieve.ErrUnsupported{Capability: "ManageSieve"}, "Not supported by the mail server"},
		{"anything else", errors.New("NO mail.example.net says no"), "Refused by the mail server"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := publicMailMessage(tt.err); got != tt.want {
				t.Fatalf("publicMailMessage = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestErrorMessages is §6's second table: each code's fixed message.
func TestErrorMessages(t *testing.T) {
	t.Parallel()
	folderMutation := writeFolderMutationError
	sieveGet := func(w http.ResponseWriter, r *http.Request, err error) { writeSieveError(w, r, err, true) }
	sievePut := func(w http.ResponseWriter, r *http.Request, err error) { writeSieveError(w, r, err, false) }
	tests := []struct {
		name       string
		write      func(http.ResponseWriter, *http.Request, error)
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{"imap: reauth_required", writeImapError, &imap.ErrReauthRequired{Err: errAuthFailed}, 409, "reauth_required", "Sign-in to the mail server failed"},
		{"smtp: reauth_required", writeSmtpError, &smtp.ErrReauthRequired{Err: errAuthFailed}, 409, "reauth_required", "Sign-in to the mail server failed"},
		{"sieve: reauth_required", sievePut, &sieve.ErrReauthRequired{Err: errAuthFailed}, 409, "reauth_required", "Sign-in to the mail server failed"},
		{"imap: unsupported_extension", writeImapError, &imap.ErrUnsupported{Capability: "MOVE"}, 404, "unsupported_extension", "Not supported by the mail server"},
		{"smtp: unsupported_extension", writeSmtpError, &smtp.ErrUnsupported{Capability: "AUTH"}, 404, "unsupported_extension", "Not supported by the mail server"},
		{"sieve: unsupported_extension", sievePut, &sieve.ErrUnsupported{Capability: "ManageSieve"}, 404, "unsupported_extension", "Not supported by the mail server"},
		{"imap: not_found", writeImapError, &imap.ErrNotFound{Folder: "x", Err: errAuthFailed}, 404, "not_found", "Not found"},
		{"imap: folder gone", writeImapError, imap.ErrFolderGone, 404, "not_found", "Not found"},
		{"sieve: not_found", sieveGet, &sieve.ScriptRejected{Name: "x", Reason: "no such script at mail.example.net"}, 404, "not_found", "Not found"},
		{"imap: protected_folder", writeImapError, &imap.ErrProtectedFolder{Folder: "INBOX"}, 409, "protected_folder", "System folders can't be changed"},
		{"imap: conflict", folderMutation, errors.New("NO [ALREADYEXISTS] mail.example.net"), 409, "conflict", "The mail server refused this name"},
		{"imap: draft_gone", writeDraftError, &imap.ErrDraftGone{UID: 7}, 409, "draft_gone", "Draft no longer exists"},
		{"invalid_account: did not respond", writeAddAccountError, &auth.ErrInvalidAccount{Err: &imap.ErrUnavailable{Err: errDialHost}}, 422, "invalid_account", "Mail server did not respond"},
		{"invalid_account: sign-in failed", writeAddAccountError, &auth.ErrInvalidAccount{Err: &imap.ErrReauthRequired{Err: errAuthFailed}}, 422, "invalid_account", "Sign-in to the mail server failed"},
		{"invalid_account: not supported", writeAddAccountError, &auth.ErrInvalidAccount{Err: &sieve.ErrUnsupported{Capability: "ManageSieve"}}, 422, "invalid_account", "Not supported by the mail server"},
		{"invalid_account: refused", writeAddAccountError, &auth.ErrInvalidAccount{Err: errAuthFailed}, 422, "invalid_account", "Refused by the mail server"},
		{"send_rejected", writeSmtpError, &smtp.SendRejected{Err: errAuthFailed}, 422, "send_rejected", "Refused by the mail server"},
		// Any 5xx: the generic message, whatever the writer wrote.
		{"imap 502", writeImapError, &imap.ErrUnavailable{Err: errDialHost}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"smtp 502", writeSmtpError, &smtp.ErrUnavailable{Err: errDialIP}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"sieve 502", sievePut, &sieve.ErrUnavailable{Err: errDialIP}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"auto-reply 502", writeAutoReplyError, &sieve.ErrUnavailable{Err: errDialIP}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"draft uid unknown 502", writeDraftError, &imap.ErrUIDUnknown{Folder: "Drafts", Err: errDialHost}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"imap 500", writeImapError, errDialHost, 500, "internal_error", internalErrorMessage},
		{"add account 500", writeAddAccountError, errDialIP, 500, "internal_error", internalErrorMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.write(rec, httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/x", nil), tt.err)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			got := decodeBody(t, rec)
			if got["error"] != tt.wantCode || got["message"] != tt.wantMsg {
				t.Fatalf("body = %v, want %q / %q", got, tt.wantCode, tt.wantMsg)
			}
			assertNoServerName(t, rec.Body.String())
		})
	}
}

// TestWriteSieveError_KeepsTheScriptsReason: `script_rejected` keeps the
// server's reason about the script; the filter editor shows it.
func TestWriteSieveError_KeepsTheScriptsReason(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	err := fmt.Errorf("sieve: put: %w", &sieve.ScriptRejected{Name: "x", Reason: "line 3: unknown test", Err: errors.New("NO at mail.example.net")})
	writeSieveError(rec, httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct1/sieve/scripts/x", nil), err, false)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	if got["error"] != "script_rejected" || got["message"] != `sieve: script "x" rejected: line 3: unknown test` {
		t.Fatalf("body = %v", got)
	}
	assertNoServerName(t, rec.Body.String())
}

// TestSend_ErrorBodies runs the send route: `rejected` keeps the addresses
// and never the reasons, whether nothing or only part was delivered, and a
// failed copy to Sent says only that.
func TestSend_ErrorBodies(t *testing.T) {
	t.Parallel()
	const reason = "550 5.1.1 mail.example.net: no such user at 192.0.2.7"
	const send = "/api/v1/accounts/acct1/messages"

	t.Run("nothing delivered", func(t *testing.T) {
		sender := &fakeSender{SendFunc: func(smtp.SMTPConfig, smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{}, &smtp.SendRejected{Rejected: map[string]string{"to@example.com": reason}}
		}}
		resolve := func(context.Context, string) (imap.Engine, error) { return &fakeEngine{}, nil }
		rec := doDraftRequest(t, sendHandler(sender, resolve), http.MethodPost, send, sendWithBccJSON)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody(t, rec)
		rejected, _ := got["rejected"].(map[string]any)
		if got["error"] != "send_rejected" || got["message"] != msgMailRefused || rejected["to@example.com"] != msgMailRefused {
			t.Fatalf("body = %v", got)
		}
		assertNoServerName(t, rec.Body.String())
	})

	t.Run("partly delivered", func(t *testing.T) {
		sender := &fakeSender{SendFunc: func(_ smtp.SMTPConfig, msg smtp.OutgoingMessage) (smtp.SendResult, error) {
			return smtp.SendResult{Accepted: []string{"to@example.com"}, Rejected: map[string]string{"hidden@example.com": reason}, MessageID: msg.MessageID}, nil
		}}
		engine := serverFilingEngine()
		rec := doDraftRequest(t, sendHandler(sender, fixedImapResolver(engine)), http.MethodPost, send, sendWithBccJSON)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		rejected, _ := decodeBody(t, rec)["rejected"].(map[string]any)
		if rejected["hidden@example.com"] != msgMailRefused {
			t.Fatalf("rejected = %v", rejected)
		}
		assertNoServerName(t, rec.Body.String())
	})

	appendFailed := errors.New("imap: save sent copy: NO APPEND failed at imap.example.net (192.0.2.7)")
	sentCopyCases := map[string]ImapResolver{
		"APPEND to Sent fails": fixedImapResolver(&fakeEngine{
			ServerFilesSentMailFunc: func() (bool, error) { return false, nil },
			SaveSentCopyFunc:        func([]byte) error { return appendFailed },
		}),
		"checking how Sent works fails": fixedImapResolver(&fakeEngine{
			ServerFilesSentMailFunc: func() (bool, error) { return false, appendFailed },
		}),
		"no IMAP connection after sending": func(context.Context, string) (imap.Engine, error) {
			return nil, &imap.ErrUnavailable{Err: errDialHost}
		},
	}
	for name, resolve := range sentCopyCases {
		t.Run(name, func(t *testing.T) {
			rec := doDraftRequest(t, sendHandler(acceptingSender(), resolve), http.MethodPost, send, sendWithBccJSON)
			got := decodeBody(t, rec)
			if rec.Code != http.StatusOK || got["sentCopy"] != "failed" || got["sentCopyError"] != "Sent, but not saved to Sent" {
				t.Fatalf("status %d body %v", rec.Code, got)
			}
			assertNoServerName(t, rec.Body.String())
		})
	}
}

// TestAccountRoutes_ErrorBodies: add-account, the credentials update and
// sign-in, through their routes.
func TestAccountRoutes_ErrorBodies(t *testing.T) {
	t.Parallel()
	for input, err := range serverErrors() {
		t.Run("update credentials/"+input, func(t *testing.T) {
			svc := &fakeAuthService{UpdateCredentialsFunc: func(string, string, auth.AccountConfig) error { return err }}
			handler := withUser(auth.User{ID: "user-1"}, NewAccountsHandlers(svc))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/accounts/acct2/credentials", strings.NewReader(addAccountRequestJSON())))
			if rec.Code < 400 {
				t.Fatalf("status = %d", rec.Code)
			}
			assertNoServerName(t, rec.Body.String())
		})
		t.Run("sign-in/"+input, func(t *testing.T) {
			svc := &fakeAuthService{LoginFunc: func(auth.LoginRequest) (auth.LoginResult, error) { return auth.LoginResult{}, err }}
			rec := httptest.NewRecorder()
			NewAuthHandlers(svc, true).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON())))
			if rec.Code < 400 {
				t.Fatalf("status = %d", rec.Code)
			}
			assertNoServerName(t, rec.Body.String())
		})
	}
}

// TestImapRoutes_ErrorBodies: the resolver's failure and an engine's, through
// a read route and a bulk action's per-target error.
func TestImapRoutes_ErrorBodies(t *testing.T) {
	t.Parallel()
	for input, err := range serverErrors() {
		t.Run("resolver/"+input, func(t *testing.T) {
			resolve := func(context.Context, string) (imap.Engine, error) { return nil, err }
			rec := doDraftRequest(t, NewImapHandlers(resolve), http.MethodGet, "/api/v1/accounts/acct1/folders", "")
			if rec.Code < 400 {
				t.Fatalf("status = %d", rec.Code)
			}
			assertNoServerName(t, rec.Body.String())
		})
		t.Run("bulk target/"+input, func(t *testing.T) {
			engine := &fakeEngine{BulkMoveFunc: func(targets []imap.BulkTarget, _ string) []imap.BulkResult {
				return []imap.BulkResult{{Folder: targets[0].Folder, UID: targets[0].UID, Err: err}}
			}}
			rec := doDraftRequest(t, NewImapHandlers(fixedImapResolver(engine)), http.MethodPost, "/api/v1/accounts/acct1/messages/bulk",
				`{"action":"move","destFolder":"Work","targets":[{"folder":"INBOX","uid":1,"uidValidity":1}]}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			assertNoServerName(t, rec.Body.String())
		})
	}
}
