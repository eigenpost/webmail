package main

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/i18n"
	"github.com/imapio/webmail/backend/internal/push"
	"github.com/imapio/webmail/backend/internal/secrets"
)

// pushKeys reads the install's VAPID key pair, making it on the first start
// that needs one.
func pushKeys(ctx context.Context, store *push.Store, keyring *secrets.Keyring) (*push.Keys, error) {
	pub, priv, err := store.GetOrCreateKeys(ctx, keyring, func() ([]byte, []byte, error) {
		k, err := push.GenerateKeys()
		if err != nil {
			return nil, nil, err
		}
		priv, err := k.PrivateBytes()
		if err != nil {
			return nil, nil, err
		}
		return k.Public, priv, nil
	})
	if err != nil {
		return nil, err
	}
	return push.ParseKeys(priv, pub)
}

// pushPreferences reads, for each push, the language it is worded in (the
// person's choice, else their address's brand language, else English) and
// their notifyDetail choice.
func pushPreferences(store auth.Store, brandFor func(domain string) *config.Brand) push.PreferencesFunc {
	return func(ctx context.Context, userID string) (string, string, error) {
		prefs, _, err := store.GetPreferences(ctx, userID)
		if err != nil {
			return "", "", err
		}
		lang := preferenceString(prefs, "language")
		detail := preferenceString(prefs, "notifyDetail")
		if _, ok := i18n.Match(lang); ok {
			return lang, detail, nil
		}
		user, err := store.GetUserByID(ctx, userID)
		if err != nil {
			return "", "", err
		}
		brandLanguage := ""
		if _, domain, ok := strings.Cut(user.SignInSubject(), "@"); ok {
			if b := brandFor(domain); b != nil {
				brandLanguage = b.Language
			}
		}
		return i18n.Choose(lang, brandLanguage), detail, nil
	}
}

// preferenceString is a string preference, "" when absent or not a string
// (unknown values are stored as sent).
func preferenceString(prefs auth.Preferences, key string) string {
	raw, ok := prefs[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// pushOrigin is the webmail address a browser subscribed at: the configured
// address served at the request's host, else that host over https. Push
// services only use it as the sender's contact.
func pushOrigin(operator *config.Config) func(host string) string {
	return func(host string) string {
		if address, ok := operator.WebmailAtHost(host); ok {
			if _, h, ok := strings.Cut(address, "://"); ok {
				return "https://" + h
			}
		}
		return "https://" + strings.ToLower(host)
	}
}

// pushNotifier is what credentialStatuses tells about a refused password
// and one that works again; *push.Manager in production.
type pushNotifier interface {
	Reauth(userID, accountID, address string)
	Restored(accountID string)
}
