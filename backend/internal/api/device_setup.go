package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/devicesetup"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

// The device setup routes. The link is made for a signed-in person and opened on an iPhone,
// iPad or Mac that isn't signed in, so its token is the proof, and it lives outside /api,
// on the webmail's own address.
const (
	AppleLinkRoute   = "POST " + accountSourcePrefix + "/app-passwords/apple-link"
	DeviceSetupRoute = "GET /device-setup/{token}"
)

// deviceTokenBytes is the length of a device setup token: a link's whole proof.
const deviceTokenBytes = 32

// DeviceProfiles makes an app password inside a configuration profile at the bundled
// server's identity service, and removes one again. *identity.Tokens is one.
type DeviceProfiles interface {
	CreateAppPasswordProfile(ctx context.Context, userID, accountID, name, scope, fullName, description string) (identity.AppPassword, []byte, bool, error)
	RemoveAppPassword(ctx context.Context, userID, accountID string, id int64) error
}

// DeviceLinks keeps device setup links by the SHA-256 of their token. *devicesetup.Store is
// one.
type DeviceLinks interface {
	Create(ctx context.Context, tokenHash []byte, l devicesetup.Link) error
	Get(ctx context.Context, tokenHash []byte) (devicesetup.Link, error)
	MarkDownloaded(ctx context.Context, tokenHash []byte, at time.Time) error
}

// DeviceSetup serves AppleLinkRoute and DeviceSetupRoute.
type DeviceSetup struct {
	// Service is nil when the bundled server's identity service isn't set up.
	Service DeviceProfiles
	Grants  AppPasswordGrants
	Links   DeviceLinks
	// Sealer seals the profile, which holds the app password, while its link is open.
	// *secrets.Keyring implements it.
	Sealer Sealer
	// Origin is the webmail's public address the request came to, without a trailing slash.
	Origin func(r *http.Request) string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

func (s DeviceSetup) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NewAppleLinkHandler serves AppleLinkRoute. Mount it behind RequireAccessToken and
// RequireAccountOwnership.
func NewAppleLinkHandler(s DeviceSetup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(AppleLinkRoute, s.appleLink)
	return mux
}

// NewDeviceSetupHandler serves DeviceSetupRoute, with no sign-in: the token is the proof.
func NewDeviceSetupHandler(s DeviceSetup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(DeviceSetupRoute, s.download)
	return mux
}

// deviceProfileAD binds a sealed profile to its link, so no other value sealed with the
// install's keys passes for one, nor one link's profile for another's.
func deviceProfileAD(tokenHash []byte) []byte {
	return []byte("device_setup:profile:" + hex.EncodeToString(tokenHash))
}

// appleLink makes an app password inside a profile, given a grant for app_password, and
// answers a link to it. The answer holds neither the value nor the profile, and neither is
// ever logged: the errors written here hold neither.
func (s DeviceSetup) appleLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	account, userID, ok := AppPasswords{}.account(w, r)
	if !ok {
		return
	}
	if !account.SignsInWithTokens() {
		writeAppPasswordsUnsupported(w)
		return
	}
	body, ok := readNewAppPassword(w, r)
	if !ok {
		return
	}
	body.Description = strings.TrimSpace(body.Description)
	if body.Description != "" && !validKeyName(body.Description, appPasswordNameMax) {
		writeInvalid(w, "description", "Enter an inbox name of up to 64 characters.")
		return
	}
	if s.Service == nil {
		writeAppPasswordError(w, r, errIdentityOff)
		return
	}

	token := make([]byte, deviceTokenBytes)
	if _, err := rand.Read(token); err != nil {
		writeInternalError(w, r, err)
		return
	}
	hash := sha256.Sum256(token)
	created := s.now().UTC().Truncate(time.Second)
	var made identity.AppPassword
	var signed bool
	err := s.Grants.WithGrant(r.Context(), userID, body.Grant, auth.ActionAppPassword, func(ctx context.Context) error {
		var profile []byte
		var err error
		made, profile, signed, err = s.Service.CreateAppPasswordProfile(ctx, userID, account.ID, body.Name, body.Scope, "", body.Description)
		if err != nil {
			return err
		}
		if err := s.keep(ctx, hash[:], account, userID, made.ID, profile, created); err != nil {
			// Nobody can reach the profile now, so its app password goes too, and the
			// grant stays for another try with the same name.
			s.removeOrphan(ctx, userID, account.ID, made.ID)
			return err
		}
		return nil
	})
	if err != nil {
		writeAppPasswordError(w, r, err)
		return
	}
	out := appPasswordJSON(made.ID, made.Name, made.Scope, made.Created, made.LastUsed, made.LastAddress)
	out["url"] = s.Origin(r) + "/device-setup/" + base64.RawURLEncoding.EncodeToString(token)
	out["expiresAt"] = created.Add(devicesetup.LinkOpen)
	out["signed"] = signed
	writeJSON(w, http.StatusCreated, out)
}

// keep seals profile and stores the link under hash.
func (s DeviceSetup) keep(ctx context.Context, hash []byte, account auth.MailAccount, userID string, appPasswordID int64, profile []byte, created time.Time) error {
	sealed, err := s.Sealer.Seal(profile, deviceProfileAD(hash))
	if err != nil {
		return err
	}
	return s.Links.Create(ctx, hash, devicesetup.Link{
		UserID: userID, AccountID: account.ID, AppPasswordID: appPasswordID,
		ProfileSealed: sealed, Domain: profileDomain(account), CreatedAt: created,
	})
}

// removeOrphan removes an app password whose link couldn't be kept, even when the request
// was cancelled meanwhile; a failure is logged, and the app password stays in the person's
// list to remove by hand.
func (s DeviceSetup) removeOrphan(ctx context.Context, userID, accountID string, id int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.Service.RemoveAppPassword(ctx, userID, accountID, id); err != nil {
		slog.Default().ErrorContext(ctx, "api: removing the app password of a device link that wasn't kept", "accountID", accountID, "appPasswordID", id, "error", err)
	}
}

// profileDomain names the profile's file after the mailbox's domain, kept to the
// characters a domain has, so it is safe in a header.
func profileDomain(account auth.MailAccount) string {
	domain := account.IMAPHost
	if at := strings.LastIndexByte(account.IMAPUsername, '@'); at >= 0 {
		domain = account.IMAPUsername[at+1:]
	}
	domain = strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '-':
			return c
		case c >= 'A' && c <= 'Z':
			return c + ('a' - 'A')
		}
		return -1
	}, domain)
	domain = strings.Trim(domain, ".-")
	if domain == "" {
		return "mail"
	}
	return domain
}

// download implements GET /device-setup/{token}: the profile, while the link opens.
func (s DeviceSetup) download(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, err := base64.RawURLEncoding.DecodeString(r.PathValue("token"))
	if err != nil || len(token) != deviceTokenBytes {
		writeSetupGone(w, r)
		return
	}
	sum := sha256.Sum256(token)
	hash := sum[:]
	link, err := s.Links.Get(r.Context(), hash)
	if errors.Is(err, devicesetup.ErrNotFound) {
		writeSetupGone(w, r)
		return
	}
	if err != nil {
		writeDeviceSetupFailure(w, r, err)
		return
	}
	now := s.now()
	if !link.OpenAt(now) {
		writeSetupGone(w, r)
		return
	}
	profile, err := s.Sealer.Open(link.ProfileSealed, deviceProfileAD(hash))
	if err != nil {
		// Sealed with a key no longer in the keyring, or altered in the database.
		slog.Default().WarnContext(r.Context(), "api: a device setup profile doesn't open", "accountID", link.AccountID, "error", err)
		writeSetupGone(w, r)
		return
	}
	if link.FirstDownloadAt.IsZero() {
		// Recorded before the profile goes out, so a failure here can't leave a link
		// open past its two minutes.
		if err := s.Links.MarkDownloaded(r.Context(), hash, now); err != nil {
			writeDeviceSetupFailure(w, r, err)
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="`+link.Domain+`.mobileconfig"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(profile); err != nil {
		logMailError(r, "profile_write", err)
	}
}

// writeDeviceSetupFailure answers a link that couldn't be read now, as a plain page: the
// person is on a device's browser, not in the app.
func writeDeviceSetupFailure(w http.ResponseWriter, r *http.Request, err error) {
	slog.Default().ErrorContext(r.Context(), "api: device setup", "route", r.Pattern, "error", err)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	if _, err := w.Write([]byte(internalErrorMessage + "\n")); err != nil {
		logMailError(r, "setup_write", err)
	}
}
