package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// fakeStore is an in-memory Store implementation used by this package's
// unit tests, mirroring the fake-server precedent from
// internal/imap/internal/smtp/internal/sieve (there, an in-process fake
// protocol server; here, an in-process fake of the storage interface,
// deliberately rather than a SQL-mocking library). Every method reproduces the owner-scoping
// discipline the real postgres_store.go enforces at the query level, so
// tests written against fakeStore genuinely exercise the same isolation
// contract Service depends on.
type fakeStore struct {
	mu sync.Mutex

	users         map[string]User
	mailAccounts  map[string]MailAccount         // by account ID
	twoFactor     map[string]TwoFactorCredential // by user ID
	recoveryCodes map[string][]RecoveryCode      // by user ID
	sessions      map[string]Session             // by token
	recoveryLog   []RecoveryActionRecord
	trusted       map[string]map[string]time.Time // user ID -> address -> created
	prefs         map[string]fakePreferences      // by user ID
	signatures    []fakeSignature                 // oldest first
	recovery      map[string]string               // user ID -> confirmed address
	links         map[string]AccountLink          // by token
	handoffs      map[string]Handoff              // by token hash
	nextLink      int
	passwordAt    map[string]time.Time
	assistants    fakeAssistantData
	signIns       []SignIn // oldest first
	touches       int      // TouchSession calls
}

type fakeSignature struct {
	userID string
	sig    Signature
}

type fakePreferences struct {
	doc     Preferences
	updated time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:         make(map[string]User),
		mailAccounts:  make(map[string]MailAccount),
		twoFactor:     make(map[string]TwoFactorCredential),
		recoveryCodes: make(map[string][]RecoveryCode),
		sessions:      make(map[string]Session),
		trusted:       make(map[string]map[string]time.Time),
		prefs:         make(map[string]fakePreferences),
		recovery:      make(map[string]string),
		links:         make(map[string]AccountLink),
		handoffs:      make(map[string]Handoff),
	}
}

func (f *fakeStore) PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at, ok := f.passwordAt[userID]
	if !ok {
		return nil, nil
	}
	return &at, nil
}

func (f *fakeStore) SetPasswordChangedAt(ctx context.Context, userID string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.passwordAt == nil {
		f.passwordAt = make(map[string]time.Time)
	}
	f.passwordAt[userID] = at
	return nil
}

func (f *fakeStore) GetRecoveryAddress(ctx context.Context, userID string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	address, ok := f.recovery[userID]
	return address, ok, nil
}

func (f *fakeStore) SetRecoveryAddress(ctx context.Context, userID, address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recovery[userID] = address
	return nil
}

func (f *fakeStore) CreateAccountLink(ctx context.Context, token string, link AccountLink) (AccountLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for t, old := range f.links {
		same := old.Kind == link.Kind && old.UsedAt == nil &&
			((link.UserID != "" && old.UserID == link.UserID) || (link.UserID == "" && old.UserID == "" && old.Address == link.Address))
		if same {
			delete(f.links, t)
		}
	}
	f.nextLink++
	link.ID = fmt.Sprintf("link-%d", f.nextLink)
	link.CreatedAt = time.Now()
	f.links[token] = link
	return link, nil
}

func (f *fakeStore) FindAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[token]
	if !ok || l.Kind != kind || l.UsedAt != nil || !l.ExpiresAt.After(now) {
		return AccountLink{}, ErrLinkInvalid
	}
	return l, nil
}

func (f *fakeStore) UseAccountLink(ctx context.Context, token string, kind LinkKind, now time.Time) (AccountLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[token]
	if !ok || l.Kind != kind || l.UsedAt != nil || !l.ExpiresAt.After(now) {
		return AccountLink{}, ErrLinkInvalid
	}
	used := now
	l.UsedAt = &used
	f.links[token] = l
	return l, nil
}

func (f *fakeStore) ListAccountLinks(ctx context.Context, kind LinkKind) ([]AccountLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []AccountLink
	for _, l := range f.links {
		if l.Kind == kind {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeStore) GetAccountLink(ctx context.Context, id string, kind LinkKind) (AccountLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.ID == id && l.Kind == kind {
			return l, nil
		}
	}
	return AccountLink{}, ErrLinkInvalid
}

func (f *fakeStore) DeleteAccountLink(ctx context.Context, id string, kind LinkKind) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for token, l := range f.links {
		if l.ID == id && l.Kind == kind {
			delete(f.links, token)
			return nil
		}
	}
	return ErrLinkInvalid
}

func (f *fakeStore) PendingRecoveryAddress(ctx context.Context, userID string, now time.Time) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.links {
		if l.Kind == LinkConfirmRecovery && l.UserID == userID && l.UsedAt == nil && l.ExpiresAt.After(now) {
			return l.Address, true, nil
		}
	}
	return "", false, nil
}

func (f *fakeStore) CancelPendingRecoveryAddress(ctx context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for token, l := range f.links {
		if l.Kind == LinkConfirmRecovery && l.UserID == userID && l.UsedAt == nil {
			delete(f.links, token)
		}
	}
	return nil
}

func (f *fakeStore) UsersHoldingMailbox(ctx context.Context, imapHost, username string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.mailAccounts {
		if normalHost(a.IMAPHost) == normalHost(imapHost) && strings.EqualFold(a.IMAPUsername, username) && !slices.Contains(out, a.OwnerUserID) {
			out = append(out, a.OwnerUserID)
		}
	}
	return out, nil
}

var _ Store = (*fakeStore)(nil)

// fakeID generates a short random hex identifier -- fakeStore's stand-in
// for the database's UUID generation, not required to be a real UUID.
func fakeID() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (f *fakeStore) CreateUserWithPrimaryAccount(ctx context.Context, account MailAccount) (User, MailAccount, error) {
	return f.createUser(ctx, account, nil)
}

func (f *fakeStore) CreateSignedInUser(ctx context.Context, account MailAccount, address string) (User, MailAccount, error) {
	return f.createUser(ctx, account, &address)
}

func (f *fakeStore) createUser(ctx context.Context, account MailAccount, signInAddress *string) (User, MailAccount, error) {
	if err := ctx.Err(); err != nil {
		return User{}, MailAccount{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if signInAddress != nil {
		for _, other := range f.users {
			if other.SignInAddress != nil && *other.SignInAddress == *signInAddress {
				return User{}, MailAccount{}, fmt.Errorf("auth: fakeStore: create user: %w", ErrSignInAddressTaken)
			}
		}
	}

	userID := fakeID()
	accountID := account.ID
	if accountID == "" {
		accountID = fakeID()
	}

	account.ID = accountID
	account.OwnerUserID = userID
	account.IsPrimary = true
	if account.CredentialStatus == "" {
		account.CredentialStatus = CredentialStatusOK
	}
	if account.SignInKind == "" {
		account.SignInKind = SignInPassword
	}

	user := User{
		ID:               userID,
		PrimaryAccountID: accountID,
		IsAdministrator:  false,
	}
	if signInAddress != nil {
		stored := *signInAddress
		user.SignInAddress = &stored
	}

	f.users[userID] = user
	f.mailAccounts[accountID] = account

	return f.withPrimary(user), account, nil
}

// withPrimary fills the fields a Store loads with the User from its primary
// account (User.PrimaryIMAPUsername), as PostgresStore's join does. f.mu
// must be held.
func (f *fakeStore) withPrimary(u User) User {
	if a, ok := f.mailAccounts[u.PrimaryAccountID]; ok {
		u.PrimaryIMAPUsername = a.IMAPUsername
	}
	return u
}

func (f *fakeStore) GetUserByID(ctx context.Context, id string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	u, ok := f.users[id]
	if !ok {
		return User{}, fmt.Errorf("auth: fakeStore: user %q not found: %w", id, ErrUserNotFound)
	}
	return f.withPrimary(u), nil
}

func (f *fakeStore) FindUserByPrimaryIMAP(ctx context.Context, imapHost, imapUsername string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, u := range f.users {
		account, ok := f.mailAccounts[u.PrimaryAccountID]
		if !ok {
			continue
		}
		if account.IMAPHost == imapHost && account.IMAPUsername == imapUsername {
			return f.withPrimary(u), nil
		}
	}
	return User{}, fmt.Errorf("auth: fakeStore: no user with primary IMAP account %s@%s: %w", imapUsername, imapHost, ErrUserNotFound)
}

func (f *fakeStore) FindUserBySignInAddress(ctx context.Context, address string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, u := range f.users {
		if u.SignInAddress != nil && *u.SignInAddress == address {
			return f.withPrimary(u), nil
		}
	}
	return User{}, fmt.Errorf("auth: fakeStore: no user with sign-in address %s: %w", address, ErrUserNotFound)
}

// SetSignInAddress mirrors the unique index on users.sign_in_address: an
// address another User holds is refused, the User's own is a no-op.
func (f *fakeStore) SetSignInAddress(ctx context.Context, userID string, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	u, ok := f.users[userID]
	if !ok {
		return fmt.Errorf("auth: fakeStore: set sign-in address: user %q not found: %w", userID, ErrUserNotFound)
	}
	for id, other := range f.users {
		if id != userID && other.SignInAddress != nil && *other.SignInAddress == address {
			return fmt.Errorf("auth: fakeStore: set sign-in address for user %q: %w", userID, ErrSignInAddressTaken)
		}
	}
	stored := address
	u.SignInAddress = &stored
	f.users[userID] = u
	return nil
}

func (f *fakeStore) ListMailAccounts(ctx context.Context, ownerUserID string) ([]MailAccount, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	var accounts []MailAccount
	for _, a := range f.mailAccounts {
		if a.OwnerUserID == ownerUserID {
			accounts = append(accounts, a)
		}
	}
	return accounts, nil
}

func (f *fakeStore) GetMailAccount(ctx context.Context, ownerUserID string, accountID string) (MailAccount, error) {
	if err := ctx.Err(); err != nil {
		return MailAccount{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	a, ok := f.mailAccounts[accountID]
	if !ok || a.OwnerUserID != ownerUserID {
		return MailAccount{}, fmt.Errorf("auth: fakeStore: mail account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return a, nil
}

func (f *fakeStore) InsertMailAccount(ctx context.Context, account MailAccount) (MailAccount, error) {
	if err := ctx.Err(); err != nil {
		return MailAccount{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if account.ID == "" {
		account.ID = fakeID()
	}
	account.IsPrimary = false
	if account.CredentialStatus == "" {
		account.CredentialStatus = CredentialStatusOK
	}
	if account.SignInKind == "" {
		account.SignInKind = SignInPassword
	}
	f.mailAccounts[account.ID] = account
	return account, nil
}

func (f *fakeStore) DeleteMailAccount(ctx context.Context, ownerUserID string, accountID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	a, ok := f.mailAccounts[accountID]
	if !ok || a.OwnerUserID != ownerUserID {
		return fmt.Errorf("auth: fakeStore: mail account %q not found for user %q", accountID, ownerUserID)
	}
	if a.IsPrimary {
		return fmt.Errorf("auth: fakeStore: cannot delete primary mail account %q", accountID)
	}
	delete(f.mailAccounts, accountID)
	f.assistants.dropAccount(accountID)
	return nil
}

func (f *fakeStore) UpdateMailAccountCredentials(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID {
		return fmt.Errorf("auth: fakeStore: mail account %q not found for user %q", accountID, ownerUserID)
	}

	existing.IMAPSecretEncrypted = account.IMAPSecretEncrypted
	// Nil keeps the stored secret, matching PostgresStore's COALESCE.
	if account.SMTPSecretEncrypted != nil {
		existing.SMTPSecretEncrypted = account.SMTPSecretEncrypted
	}
	if account.SieveSecretEncrypted != nil {
		existing.SieveSecretEncrypted = account.SieveSecretEncrypted
	}
	if account.CredentialStatus != "" {
		existing.CredentialStatus = account.CredentialStatus
	} else {
		existing.CredentialStatus = CredentialStatusOK
	}
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) UpdateMailAccountServers(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkSMTPSettings(account); err != nil {
		return fmt.Errorf("auth: fakeStore: update mail account servers: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID {
		return fmt.Errorf("auth: fakeStore: mail account %q not found for user %q", accountID, ownerUserID)
	}
	existing.IMAPHost = account.IMAPHost
	existing.IMAPPort = account.IMAPPort
	existing.IMAPTLSMode = account.IMAPTLSMode
	existing.IMAPUsername = account.IMAPUsername
	if account.SMTPHost != nil {
		existing.SMTPHost = account.SMTPHost
		existing.SMTPPort = account.SMTPPort
		existing.SMTPTLSMode = account.SMTPTLSMode
		existing.SMTPUsername = account.SMTPUsername
		// Nil keeps the stored secret, matching PostgresStore's COALESCE.
		if account.SMTPSecretEncrypted != nil {
			existing.SMTPSecretEncrypted = account.SMTPSecretEncrypted
		}
	}
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SetMailAccountSignatureDefaults(ctx context.Context, ownerUserID string, accountID string, newID *string, replyID *string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID {
		return ErrMailAccountNotFound
	}
	existing.NewSignatureID = newID
	existing.ReplySignatureID = replyID
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) ListSignatures(ctx context.Context, userID string) ([]Signature, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Signature{}
	for _, s := range f.signatures {
		if s.userID == userID {
			out = append(out, s.sig)
		}
	}
	return out, nil
}

func (f *fakeStore) CreateSignature(ctx context.Context, userID string, name string, html string, max int) (Signature, error) {
	if err := ctx.Err(); err != nil {
		return Signature{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, s := range f.signatures {
		if s.userID == userID {
			n++
		}
	}
	if n >= max {
		return Signature{}, ErrTooManySignatures
	}
	now := time.Now()
	sig := Signature{ID: fakeID(), Name: name, HTML: html, CreatedAt: now, UpdatedAt: now}
	f.signatures = append(f.signatures, fakeSignature{userID: userID, sig: sig})
	return sig, nil
}

func (f *fakeStore) UpdateSignature(ctx context.Context, userID string, id string, name string, html string) (Signature, error) {
	if err := ctx.Err(); err != nil {
		return Signature{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.signatures {
		if s.userID == userID && s.sig.ID == id {
			f.signatures[i].sig.Name, f.signatures[i].sig.HTML, f.signatures[i].sig.UpdatedAt = name, html, time.Now()
			return f.signatures[i].sig, nil
		}
	}
	return Signature{}, ErrSignatureNotFound
}

// DeleteSignature also clears the defaults that named it, as the
// schema's ON DELETE SET NULL does.
func (f *fakeStore) DeleteSignature(ctx context.Context, userID string, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.signatures {
		if s.userID != userID || s.sig.ID != id {
			continue
		}
		f.signatures = append(f.signatures[:i], f.signatures[i+1:]...)
		for accountID, a := range f.mailAccounts {
			if a.NewSignatureID != nil && *a.NewSignatureID == id {
				a.NewSignatureID = nil
			}
			if a.ReplySignatureID != nil && *a.ReplySignatureID == id {
				a.ReplySignatureID = nil
			}
			f.mailAccounts[accountID] = a
		}
		return nil
	}
	return ErrSignatureNotFound
}

func (f *fakeStore) SetMailAccountCredentialStatus(ctx context.Context, ownerUserID string, accountID string, status string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID {
		return fmt.Errorf("auth: fakeStore: mail account %q not found for user %q", accountID, ownerUserID)
	}
	existing.CredentialStatus = status
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SetProviderGrant(ctx context.Context, ownerUserID string, accountID string, grant []byte, renewedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || !existing.IsProvider() {
		return fmt.Errorf("auth: fakeStore: provider account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.ProviderGrantEncrypted = append([]byte(nil), grant...)
	existing.ProviderGrantRenewedAt = &renewedAt
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SwitchMailAccountToProvider(ctx context.Context, ownerUserID string, accountID string, account MailAccount, renewedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || existing.IsProvider() {
		return fmt.Errorf("auth: fakeStore: password account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.SignInKind = account.SignInKind
	existing.ProviderGrantEncrypted = append([]byte(nil), account.ProviderGrantEncrypted...)
	existing.ProviderGrantRenewedAt = &renewedAt
	existing.IMAPHost, existing.IMAPPort, existing.IMAPTLSMode, existing.IMAPUsername = account.IMAPHost, account.IMAPPort, account.IMAPTLSMode, account.IMAPUsername
	existing.IMAPSecretEncrypted = nil
	existing.SMTPHost, existing.SMTPPort, existing.SMTPTLSMode, existing.SMTPUsername = account.SMTPHost, account.SMTPPort, account.SMTPTLSMode, account.SMTPUsername
	existing.SMTPSecretEncrypted = nil
	existing.SieveHost, existing.SievePort, existing.SieveTLSMode, existing.SieveUsername, existing.SieveSecretEncrypted = nil, nil, nil, nil, nil
	existing.ProviderScopes = account.ProviderScopes
	existing.CredentialStatus = CredentialStatusOK
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SwitchMailAccountToIdentity(ctx context.Context, ownerUserID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	matches := ok && existing.OwnerUserID == ownerUserID
	if ifPassword == nil {
		matches = matches && (existing.SignInKind == "" || existing.SignInKind == SignInPassword || existing.SignInKind == SignInEigenpost)
	} else {
		matches = matches && !existing.IsProvider() && !existing.SignsInWithTokens() && bytes.Equal(existing.IMAPSecretEncrypted, ifPassword)
	}
	if !matches {
		return fmt.Errorf("auth: fakeStore: account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.SignInKind = SignInEigenpost
	existing.IdentityRefreshEncrypted = append([]byte(nil), refresh...)
	existing.IdentitySessionID = sessionID
	existing.IMAPSecretEncrypted, existing.SMTPSecretEncrypted, existing.SieveSecretEncrypted = nil, nil, nil
	existing.CredentialStatus = CredentialStatusOK
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) RotateIdentityRefresh(ctx context.Context, ownerUserID, accountID, sessionID string, refresh []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || !existing.SignsInWithTokens() || existing.IdentitySessionID != sessionID {
		return fmt.Errorf("auth: fakeStore: session of account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.IdentityRefreshEncrypted = append([]byte(nil), refresh...)
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SwitchMailAccountToPassword(ctx context.Context, ownerUserID, accountID string, account MailAccount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || !existing.SignsInWithTokens() {
		return fmt.Errorf("auth: fakeStore: eigenpost account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.SignInKind = SignInPassword
	existing.IdentityRefreshEncrypted, existing.IdentitySessionID = nil, ""
	existing.IMAPSecretEncrypted = append([]byte(nil), account.IMAPSecretEncrypted...)
	if account.SMTPSecretEncrypted != nil {
		existing.SMTPSecretEncrypted = append([]byte(nil), account.SMTPSecretEncrypted...)
	}
	existing.CredentialStatus = CredentialStatusOK
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SetProviderScopes(ctx context.Context, ownerUserID string, accountID string, scopes string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || !existing.IsProvider() {
		return fmt.Errorf("auth: fakeStore: provider account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.ProviderScopes = scopes
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) SetProviderGrantRenewedAt(ctx context.Context, ownerUserID string, accountID string, renewedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.mailAccounts[accountID]
	if !ok || existing.OwnerUserID != ownerUserID || !existing.IsProvider() {
		return fmt.Errorf("auth: fakeStore: provider account %q not found for user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	existing.ProviderGrantRenewedAt = &renewedAt
	f.mailAccounts[accountID] = existing
	return nil
}

func (f *fakeStore) GetTwoFactorCredential(ctx context.Context, userID string) (TwoFactorCredential, bool, error) {
	if err := ctx.Err(); err != nil {
		return TwoFactorCredential{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	c, ok := f.twoFactor[userID]
	return c, ok, nil
}

func (f *fakeStore) UpsertTwoFactorCredential(ctx context.Context, cred TwoFactorCredential) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	f.twoFactor[cred.UserID] = cred
	return nil
}

func (f *fakeStore) DeleteTwoFactorCredential(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	delete(f.twoFactor, userID)
	delete(f.recoveryCodes, userID)
	return nil
}

func (f *fakeStore) ReplaceRecoveryCodes(ctx context.Context, userID string, codes []RecoveryCode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]RecoveryCode, len(codes))
	for i, c := range codes {
		if c.ID == "" {
			c.ID = fakeID()
		}
		c.UserID = userID
		out[i] = c
	}
	f.recoveryCodes[userID] = out
	return nil
}

func (f *fakeStore) ListRecoveryCodes(ctx context.Context, userID string) ([]RecoveryCode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]RecoveryCode(nil), f.recoveryCodes[userID]...), nil
}

func (f *fakeStore) ConsumeRecoveryCode(ctx context.Context, userID string, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	codes := f.recoveryCodes[userID]
	for i, c := range codes {
		if c.ID == id {
			if c.Consumed {
				return fmt.Errorf("auth: fakeStore: recovery code %q already consumed", id)
			}
			codes[i].Consumed = true
			return nil
		}
	}
	return fmt.Errorf("auth: fakeStore: recovery code %q not found for user %q", id, userID)
}

func (f *fakeStore) CreateSession(ctx context.Context, session Session) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if session.LastActiveAt.IsZero() {
		session.LastActiveAt = session.CreatedAt
	}
	f.sessions[session.Token] = session
	return nil
}

func (f *fakeStore) ListSessions(ctx context.Context, userID, currentSession string, now time.Time) ([]LiveSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []LiveSession{}
	for token, s := range f.sessions {
		if s.UserID != userID || !s.ExpiresAt.After(now) {
			continue
		}
		out = append(out, LiveSession{
			ID: s.ID, UserAgent: s.UserAgent, LastAddress: s.LastAddress, LastActiveAt: s.LastActiveAt,
			CreatedAt: s.CreatedAt, Current: currentSession != "" && token == currentSession,
		})
	}
	return out, nil
}

func (f *fakeStore) DeleteSessionByID(ctx context.Context, userID, id string, now time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for token, s := range f.sessions {
		if s.UserID == userID && s.ID == id && s.ExpiresAt.After(now) {
			delete(f.sessions, token)
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) TouchSession(ctx context.Context, userID, token string, at time.Time, address string, notBefore time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touches++
	s, ok := f.sessions[token]
	if !ok || s.UserID != userID || s.LastActiveAt.After(notBefore) {
		return nil
	}
	s.LastActiveAt, s.LastAddress = at, address
	f.sessions[token] = s
	return nil
}

func (f *fakeStore) GetSession(ctx context.Context, token string) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	s, ok := f.sessions[token]
	if !ok {
		return Session{}, fmt.Errorf("auth: fakeStore: session not found")
	}
	return s, nil
}

func (f *fakeStore) DeleteSession(ctx context.Context, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	delete(f.sessions, token)
	return nil
}

func (f *fakeStore) CreateHandoff(ctx context.Context, tokenHash string, h Handoff, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, old := range f.handoffs {
		if !old.ExpiresAt.After(now) {
			delete(f.handoffs, k)
		}
	}
	f.handoffs[tokenHash] = h
	return nil
}

func (f *fakeStore) UseHandoff(ctx context.Context, tokenHash string) (Handoff, error) {
	if err := ctx.Err(); err != nil {
		return Handoff{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	h, ok := f.handoffs[tokenHash]
	if !ok {
		return Handoff{}, ErrLinkInvalid
	}
	delete(f.handoffs, tokenHash)
	return h, nil
}

func (f *fakeStore) DeleteOtherSessions(ctx context.Context, userID, keep string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for token, session := range f.sessions {
		if session.UserID == userID && token != keep {
			delete(f.sessions, token)
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) RecordSignIn(ctx context.Context, in SignIn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signIns = append(f.signIns, in)
	return nil
}

func (f *fakeStore) ListSignIns(ctx context.Context, userID, currentSession string, since time.Time, limit int) ([]SignIn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []SignIn{}
	for i := len(f.signIns) - 1; i >= 0 && len(out) < limit; i-- {
		in := f.signIns[i]
		if in.UserID != userID || in.At.Before(since) {
			continue
		}
		in.Current = currentSession != "" && in.SessionToken == currentSession
		in.SessionToken = ""
		out = append(out, in)
	}
	return out, nil
}

func (f *fakeStore) PruneSignIns(ctx context.Context, cutoff time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.signIns[:0]
	for _, in := range f.signIns {
		if !in.At.Before(cutoff) {
			kept = append(kept, in)
		}
	}
	n := int64(len(f.signIns) - len(kept))
	f.signIns = kept
	return n, nil
}

// signInsOf returns userID's recorded sign-ins, oldest first.
func (f *fakeStore) signInsOf(userID string) []SignIn {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []SignIn
	for _, in := range f.signIns {
		if in.UserID == userID {
			out = append(out, in)
		}
	}
	return out
}

func (f *fakeStore) DeleteSessionsForUser(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	for token, s := range f.sessions {
		if s.UserID == userID {
			delete(f.sessions, token)
		}
	}
	return nil
}

func (f *fakeStore) InsertRecoveryActionRecord(ctx context.Context, record RecoveryActionRecord) (RecoveryActionRecord, error) {
	if err := ctx.Err(); err != nil {
		return RecoveryActionRecord{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	record.ID = fakeID()
	f.recoveryLog = append(f.recoveryLog, record)
	return record, nil
}

func (f *fakeStore) ListRecoveryActionRecords(ctx context.Context) ([]RecoveryActionRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]RecoveryActionRecord(nil), f.recoveryLog...), nil
}

func (f *fakeStore) CountAdministrators(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, u := range f.users {
		if u.IsAdministrator {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) ListUsers(ctx context.Context) ([]UserSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []UserSummary
	for _, u := range f.users {
		u = f.withPrimary(u)
		address := u.PrimaryIMAPUsername
		if u.SignInAddress != nil {
			address = *u.SignInAddress
		}
		cred, ok := f.twoFactor[u.ID]
		out = append(out, UserSummary{ID: u.ID, Address: address, IsAdministrator: u.IsAdministrator, TwoFactor: ok && len(cred.TOTPSecretEncrypted) > 0, CreatedAt: u.CreatedAt})
	}
	return out, nil
}

func (f *fakeStore) SetAdministrator(ctx context.Context, userID string, administrator bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[userID]
	if !ok {
		return fmt.Errorf("auth: fakeStore: %w", ErrUserNotFound)
	}
	if !administrator {
		others := 0
		for id, o := range f.users {
			if id != userID && o.IsAdministrator {
				others++
			}
		}
		if others == 0 {
			return ErrLastAdministrator
		}
	}
	u.IsAdministrator = administrator
	f.users[userID] = u
	return nil
}

func (f *fakeStore) PromoteAdministratorByAddress(ctx context.Context, address string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	for id, u := range f.users {
		if u.SignInAddress != nil && *u.SignInAddress == address {
			u.IsAdministrator = true
			f.users[id] = u
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) ListTrustedSenders(ctx context.Context, userID string) ([]TrustedSender, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	senders := []TrustedSender{}
	for address, created := range f.trusted[userID] {
		senders = append(senders, TrustedSender{Address: address, CreatedAt: created})
	}
	sort.Slice(senders, func(i, j int) bool { return senders[i].Address < senders[j].Address })
	return senders, nil
}

// AddTrustedSender mirrors the (user_id, address) primary key with ON
// CONFLICT DO NOTHING: a repeat keeps the first CreatedAt.
func (f *fakeStore) AddTrustedSender(ctx context.Context, userID string, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.users[userID]; !ok {
		return fmt.Errorf("fakeStore: add trusted sender: user %q not found: %w", userID, ErrUserNotFound)
	}
	byAddress, ok := f.trusted[userID]
	if !ok {
		byAddress = make(map[string]time.Time)
		f.trusted[userID] = byAddress
	}
	if _, ok := byAddress[address]; !ok {
		byAddress[address] = time.Now()
	}
	return nil
}

func (f *fakeStore) RemoveTrustedSender(ctx context.Context, userID string, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	delete(f.trusted[userID], address)
	return nil
}

func (f *fakeStore) GetPreferences(ctx context.Context, userID string) (Preferences, *time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.prefs[userID]
	if !ok {
		return Preferences{}, nil, nil
	}
	updated := row.updated
	return clonePreferences(row.doc), &updated, nil
}

// PatchPreferences holds the store's lock across read, merge and write,
// matching the Postgres row lock.
func (f *fakeStore) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (Preferences, *time.Time, error) {
	if len(patch) == 0 {
		return f.GetPreferences(ctx, userID)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.users[userID]; !ok {
		return nil, nil, fmt.Errorf("fakeStore: patch preferences: user %q not found: %w", userID, ErrUserNotFound)
	}
	merged, err := MergePreferences(f.prefs[userID].doc, patch)
	if err != nil {
		return nil, nil, err
	}
	updated := time.Now()
	f.prefs[userID] = fakePreferences{doc: merged, updated: updated}
	return clonePreferences(merged), &updated, nil
}

func clonePreferences(p Preferences) Preferences {
	out := make(Preferences, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}
