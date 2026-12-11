package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// fillSieve gives accountID Sieve settings when it has none, as
// SieveFinder.Fill does. It never fails: a lookup error is logged.
func (s *service) fillSieve(ctx context.Context, userID, accountID, address string) {
	if s.sieve == nil {
		return
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: reading the account for its sieve settings failed", "accountID", accountID, "error", err)
		return
	}
	if account.IsProvider() || s.bundledWithoutSieve(account) {
		return
	}
	s.sieve.Fill(ctx, account, address)
}

// sieveRefreshTimeout bounds one sign-in's background look for its
// accounts' Sieve servers; each look has discovery's own limit too.
const sieveRefreshTimeout = time.Minute

// refreshSieve looks again, in the background, for the Sieve servers of the
// User's accounts that have none, so a server that gained ManageSieve, or
// one a lookup missed, gets filters and auto-reply back. The finder looks
// for each account at most once an hour; the sign-in doesn't wait.
func (s *service) refreshSieve(ctx context.Context, user User) {
	if s.sieve == nil {
		return
	}
	// The work keeps the request's values but not its end, and stops with
	// the server.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), sieveRefreshTimeout)
	stop := func() bool { return false }
	if s.background != nil {
		stop = context.AfterFunc(s.background, cancel)
	}
	go func() {
		defer cancel()
		defer stop()
		accounts, err := s.store.ListMailAccounts(work, user.ID)
		if err != nil {
			slog.Default().WarnContext(work, "auth: reading the accounts to look for their sieve servers failed", "userID", user.ID, "error", err)
			return
		}
		for _, a := range accounts {
			if a.IsProvider() || s.bundledWithoutSieve(a) || HasSieve(a) {
				continue
			}
			// A primary account's address is the User's sign-in address;
			// another's is its IMAP username, which may not be an address.
			address := a.IMAPUsername
			if a.IsPrimary && user.SignInAddress != nil {
				address = *user.SignInAddress
			}
			s.sieve.Fill(work, a, address)
		}
	}()
}

// toAccountSummary maps a Store-level MailAccount to the caller-facing
// AccountSummary -- never carries a Secret field.
func (s *service) toAccountSummary(a MailAccount) AccountSummary {
	return AccountSummary{
		ID:               a.ID,
		IMAPUsername:     a.IMAPUsername,
		IsPrimary:        a.IsPrimary,
		CredentialStatus: a.CredentialStatus,
		SignIn:           signInKindOrDefault(a.SignInKind),
		NoServerSieve:    s.noServerSieve(a),
		NewSignatureID:   a.NewSignatureID,
		ReplySignatureID: a.ReplySignatureID,
	}
}

// MaxSignatures is how many signatures one User keeps.
const MaxSignatures = 20

// SetAccountSignatureDefaults implements Service.SetAccountSignatureDefaults.
func (s *service) SetAccountSignatureDefaults(ctx context.Context, userID string, accountID string, newID *string, replyID *string) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	signatures, err := s.store.ListSignatures(ctx, userID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	owned := make(map[string]bool, len(signatures))
	for _, sig := range signatures {
		owned[sig.ID] = true
	}
	if newID != nil && !owned[*newID] {
		return AccountSummary{}, &SignatureFieldError{Field: "newSignatureId"}
	}
	if replyID != nil && !owned[*replyID] {
		return AccountSummary{}, &SignatureFieldError{Field: "replySignatureId"}
	}
	if err := s.store.SetMailAccountSignatureDefaults(ctx, userID, accountID, newID, replyID); err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: set signature defaults: %w", err)
	}
	return s.toAccountSummary(account), nil
}

// ListAccounts implements Service.ListAccounts: scoped to
// userID at the Store query level.
func (s *service) ListAccounts(ctx context.Context, userID string) ([]AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	accounts, err := s.store.ListMailAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: list accounts: %w", err)
	}

	out := make([]AccountSummary, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, s.toAccountSummary(a))
	}
	return out, nil
}

// AddAccount implements Service.AddAccount: live-validates
// every configured protocol (IMAP required, SMTP/Sieve optional)
// via the same imapConnectFunc/smtpConnectFunc/sieveConnectFunc seams
// Login uses, wrapping any live-check failure in
// ErrInvalidAccount before ever writing to Store -- no partial/invalid row
// is ever persisted.
func (s *service) AddAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}

	// The IMAP username stands for the mailbox. Normalised when it is an
	// address; otherwise the matcher's rule for non-addresses applies.
	mailbox := cfg.IMAP.Username
	if addr, err := config.NormalizeAddress(mailbox); err == nil {
		mailbox = addr
	}
	return s.addLimited(ctx, userID, mailbox, func() (AccountSummary, error) {
		if err := s.addRefused(ctx, userID, mailbox, ""); err != nil {
			return AccountSummary{}, err
		}
		return s.addAccount(ctx, userID, cfg, true, mailbox)
	})
}

// addLimited runs add under the sign-in failure limit, counted against the
// mailbox and the signed-in user. Adding a mailbox checks its password with
// the mail server just as signing in does, so without the limit anyone signed
// in could guess other mailboxes' passwords; the mail server can't count
// them, all of them come from this server. A refused check stays counted, as
// a refused sign-in does; success, or a fault that isn't the password's,
// hands the attempt back.
func (s *service) addLimited(ctx context.Context, userID, mailbox string, add func() (AccountSummary, error)) (AccountSummary, error) {
	attempt, wait, ok := s.signInLimit.Acquire(addressKey(mailbox), "user:"+userID)
	if !ok {
		return AccountSummary{}, s.tooManyAttempts(ctx, "add-account", mailbox, wait)
	}
	summary, err := add()
	var invalid *ErrInvalidAccount
	switch {
	case err == nil:
		attempt.Release()
		s.signInLimit.Reset(addressKey(mailbox))
	case errors.As(err, &invalid), errors.Is(err, ErrAccountNotAllowed):
		// Refused: the attempt stays counted.
	default:
		attempt.Release()
	}
	return summary, err
}

// AddAccountByAddress implements Service.AddAccountByAddress.
func (s *service) AddAccountByAddress(ctx context.Context, userID string, email, password string) (AccountSummary, error) {
	if err := ctx.Err(); err != nil {
		return AccountSummary{}, err
	}
	addr, err := config.NormalizeAddress(email)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	return s.addLimited(ctx, userID, addr, func() (AccountSummary, error) {
		return s.addByAddress(ctx, userID, addr, password)
	})
}

// addByAddress is AddAccountByAddress after normalisation and the limit.
func (s *service) addByAddress(ctx context.Context, userID, addr, password string) (AccountSummary, error) {
	// The rules come before any resolve or connection.
	if err := s.addRefused(ctx, userID, addr, ""); err != nil {
		return AccountSummary{}, err
	}

	res, err := s.resolve(ctx, addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return AccountSummary{}, ctxErr
		}
		slog.Default().InfoContext(ctx, "auth: add account: no mail servers found for the domain", "domain", domainOf(addr), "error", err)
		return AccountSummary{}, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	}

	// Like sign-in, only the IMAP login checks the password; the SMTP server
	// is stored with the same login. Discovery has already
	// seen it answer, and a `servers` or `default` entry is the operator's.
	return s.addAccount(ctx, userID, AccountConfig{
		IMAP: IMAPConnectionConfig{
			Host: res.IMAP.Host, Port: res.IMAP.Port, TLSMode: imap.TLSMode(res.IMAP.TLS),
			Username: res.Username, Secret: password,
		},
		SMTP: &SMTPConnectionConfig{
			Host: res.SMTP.Host, Port: res.SMTP.Port, TLSMode: imap.TLSMode(res.SMTP.TLS),
			Username: res.Username, Secret: password,
		},
	}, false, addr)
}

// addAccount checks cfg live and stores it. checkSMTP false stores cfg.SMTP
// without connecting to it. address is the mailbox's address (or its login
// when that is not one); without cfg.Sieve, the account's Sieve server is
// looked up for it.
func (s *service) addAccount(ctx context.Context, userID string, cfg AccountConfig, checkSMTP bool, address string) (AccountSummary, error) {
	if s.identityHost(cfg.IMAP.Host) {
		return s.addIdentityAccount(ctx, userID, cfg)
	}
	imapCfg := imap.SessionConfig{
		Host:     cfg.IMAP.Host,
		Port:     cfg.IMAP.Port,
		TLSMode:  cfg.IMAP.TLSMode,
		Username: cfg.IMAP.Username,
		Secret:   cfg.IMAP.Secret,
		Dial:     s.dial(cfg.IMAP.Host),
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return AccountSummary{}, &ErrInvalidAccount{Err: err}
	}

	// The secrets name their row, so the account's id is chosen first.
	accountID, err := NewRowID()
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	account := MailAccount{
		ID:               accountID,
		OwnerUserID:      userID,
		IMAPHost:         cfg.IMAP.Host,
		IMAPPort:         cfg.IMAP.Port,
		IMAPTLSMode:      cfg.IMAP.TLSMode,
		IMAPUsername:     cfg.IMAP.Username,
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.keys.Seal([]byte(cfg.IMAP.Secret), IMAPSecretColumn.AD(accountID))
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: encrypt imap secret: %w", err)
	}
	account.IMAPSecretEncrypted = imapSecretEncrypted

	if cfg.SMTP != nil {
		smtpCfg := smtp.SMTPConfig{
			Host:     cfg.SMTP.Host,
			Port:     cfg.SMTP.Port,
			TLSMode:  cfg.SMTP.TLSMode,
			Username: cfg.SMTP.Username,
			Secret:   cfg.SMTP.Secret,
			Dial:     s.dial(cfg.SMTP.Host),
		}
		if checkSMTP {
			if err := s.connectSMTP(ctx, smtpCfg); err != nil {
				return AccountSummary{}, &ErrInvalidAccount{Err: err}
			}
		}

		smtpSecretEncrypted, err := s.keys.Seal([]byte(cfg.SMTP.Secret), SMTPSecretColumn.AD(accountID))
		if err != nil {
			return AccountSummary{}, fmt.Errorf("auth: add account: encrypt smtp secret: %w", err)
		}

		host, username, tlsMode, port := cfg.SMTP.Host, cfg.SMTP.Username, cfg.SMTP.TLSMode, cfg.SMTP.Port
		account.SMTPHost = &host
		account.SMTPUsername = &username
		account.SMTPTLSMode = &tlsMode
		account.SMTPPort = &port
		account.SMTPSecretEncrypted = smtpSecretEncrypted
	}

	if cfg.Sieve != nil {
		sieveCfg := sieve.SieveConfig{
			Host:     cfg.Sieve.Host,
			Port:     cfg.Sieve.Port,
			TLSMode:  cfg.Sieve.TLSMode,
			Username: cfg.Sieve.Username,
			Secret:   cfg.Sieve.Secret,
			Dial:     s.dial(cfg.Sieve.Host),
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return AccountSummary{}, &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.keys.Seal([]byte(cfg.Sieve.Secret), SieveSecretColumn.AD(accountID))
		if err != nil {
			return AccountSummary{}, fmt.Errorf("auth: add account: encrypt sieve secret: %w", err)
		}

		host, username, tlsMode, port := cfg.Sieve.Host, cfg.Sieve.Username, cfg.Sieve.TLSMode, cfg.Sieve.Port
		account.SieveHost = &host
		account.SieveUsername = &username
		account.SieveTLSMode = &tlsMode
		account.SievePort = &port
		account.SieveSecretEncrypted = sieveSecretEncrypted
	}

	created, err := s.store.InsertMailAccount(ctx, account)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	// The summary says whether the account has filters, so it reflects
	// what was found.
	if s.sieve != nil && !s.bundledWithoutSieve(created) {
		if found, ok := s.sieve.Fill(ctx, created, address); ok {
			created = found
		}
	}

	return s.toAccountSummary(created), nil
}

// addIdentityAccount adds a mailbox on the bundled server by trading its
// password for a session at the identity service, which checks it as IMAP
// would; no password is stored. Its SMTP settings are stored without one,
// and its filters come from the bundled server's own ManageSieve, so any
// Sieve settings given are not kept.
func (s *service) addIdentityAccount(ctx context.Context, userID string, cfg AccountConfig) (AccountSummary, error) {
	g, err := s.tradePassword(ctx, cfg.IMAP.Username, cfg.IMAP.Secret)
	if err != nil {
		var tooMany *identity.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			return AccountSummary{}, &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
		}
		return AccountSummary{}, &ErrInvalidAccount{Err: asIMAPFailure(err)}
	}
	summary, err := s.insertIdentityAccount(ctx, userID, cfg, g)
	if err != nil {
		s.revokeSession(ctx, "", g.SessionID, "the account couldn't be stored")
		return AccountSummary{}, err
	}
	return summary, nil
}

func (s *service) insertIdentityAccount(ctx context.Context, userID string, cfg AccountConfig, g identity.Grant) (AccountSummary, error) {
	accountID, err := NewRowID()
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	refresh, err := s.sealIdentityRefresh(accountID, g)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	account := MailAccount{
		ID:                       accountID,
		OwnerUserID:              userID,
		IMAPHost:                 cfg.IMAP.Host,
		IMAPPort:                 cfg.IMAP.Port,
		IMAPTLSMode:              cfg.IMAP.TLSMode,
		IMAPUsername:             cfg.IMAP.Username,
		SignInKind:               SignInEigenpost,
		IdentityRefreshEncrypted: refresh,
		IdentitySessionID:        g.SessionID,
		CredentialStatus:         CredentialStatusOK,
	}
	if cfg.SMTP != nil {
		host, username, tlsMode, port := cfg.SMTP.Host, cfg.SMTP.Username, cfg.SMTP.TLSMode, cfg.SMTP.Port
		account.SMTPHost, account.SMTPUsername, account.SMTPTLSMode, account.SMTPPort = &host, &username, &tlsMode, &port
	}
	created, err := s.store.InsertMailAccount(ctx, account)
	if err != nil {
		return AccountSummary{}, fmt.Errorf("auth: add account: %w", err)
	}
	s.identity.Keep(created.ID, g)
	return s.toAccountSummary(created), nil
}

// RemoveAccount implements Service.RemoveAccount: the
// primary-account immutability check is unconditional -- no force/override
// parameter exists anywhere on this interface.
func (s *service) RemoveAccount(ctx context.Context, userID string, accountID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	account, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: remove account: %w", err)
	}
	if account.IsPrimary {
		return ErrPrimaryAccountImmutable
	}

	if err := s.store.DeleteMailAccount(ctx, userID, accountID); err != nil {
		return fmt.Errorf("auth: remove account: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "remove account", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
	if account.SignsInWithTokens() {
		if s.identity == nil {
			slog.Default().WarnContext(ctx, "auth: a removed account's identity session can't be ended: the identity service isn't set up", "accountID", accountID)
		}
		s.revokeSession(ctx, accountID, account.IdentitySessionID, "the account was removed")
	}
	return nil
}

// UpdateCredentials implements Service.UpdateCredentials:
// re-validates the supplied secret(s) live via the same imapConnectFunc/
// smtpConnectFunc/sieveConnectFunc seams AddAccount uses (no
// parallel credential-checking path) before ever touching Store, so a
// still-incorrect update leaves the existing stored secret(s)/
// CredentialStatus untouched (no partial write).
//
// Only the secrets are updated
// (docs/api/accounts.md#update-connection-settings), so each check dials the STORED host, port, TLS
// mode and username of that protocol; the host/port/username in the
// request are ignored (otherwise a request pointing at
// a server that accepts any password would store a junk secret). Only the
// protocols present in cfg are checked and written: an omitted SMTP or
// Sieve block keeps its stored secret (the frontend sends null when a
// toggle is off). A secret for a protocol the account has no stored host
// for is rejected as invalid, since there is nothing to check it against.
func (s *service) UpdateCredentials(ctx context.Context, userID string, accountID string, cfg AccountConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	stored, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: update credentials: %w", err)
	}
	if stored.IsProvider() {
		return ErrProviderAccount
	}
	// A mailbox signing in with tokens keeps no password to update: the
	// password given is traded for a new session instead.
	if s.identityFor(stored) {
		g, err := s.tradePassword(ctx, stored.IMAPUsername, cfg.IMAP.Secret)
		if err != nil {
			return &ErrInvalidAccount{Err: asIMAPFailure(err)}
		}
		if err := s.storeIdentityGrant(ctx, userID, stored, g); err != nil {
			return fmt.Errorf("auth: update credentials: %w", err)
		}
		return nil
	}

	imapCfg := imap.SessionConfig{
		AccountID: accountID,
		Host:      stored.IMAPHost,
		Port:      stored.IMAPPort,
		TLSMode:   stored.IMAPTLSMode,
		Username:  stored.IMAPUsername,
		Secret:    cfg.IMAP.Secret,
		Dial:      s.dial(stored.IMAPHost),
	}
	if err := s.connectIMAP(ctx, imapCfg); err != nil {
		return &ErrInvalidAccount{Err: err}
	}

	// The identity service is no longer set up for this account: it keeps
	// the password again.
	if stored.SignsInWithTokens() {
		if err := s.switchToPassword(ctx, userID, stored, cfg.IMAP.Secret); err != nil {
			return fmt.Errorf("auth: update credentials: %w", err)
		}
		return nil
	}

	// Nil SMTP/Sieve secrets tell Store.UpdateMailAccountCredentials to
	// keep the stored ones.
	account := MailAccount{
		CredentialStatus: CredentialStatusOK,
	}

	imapSecretEncrypted, err := s.keys.Seal([]byte(cfg.IMAP.Secret), IMAPSecretColumn.AD(accountID))
	if err != nil {
		return fmt.Errorf("auth: update credentials: encrypt imap secret: %w", err)
	}
	account.IMAPSecretEncrypted = imapSecretEncrypted

	if cfg.SMTP != nil {
		if stored.SMTPHost == nil || stored.SMTPPort == nil || stored.SMTPTLSMode == nil || stored.SMTPUsername == nil {
			return &ErrInvalidAccount{Err: errors.New("account has no SMTP configuration to update")}
		}
		smtpCfg := smtp.SMTPConfig{
			Host:     *stored.SMTPHost,
			Port:     *stored.SMTPPort,
			TLSMode:  *stored.SMTPTLSMode,
			Username: *stored.SMTPUsername,
			Secret:   cfg.SMTP.Secret,
			Dial:     s.dial(*stored.SMTPHost),
		}
		if err := s.connectSMTP(ctx, smtpCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		smtpSecretEncrypted, err := s.keys.Seal([]byte(cfg.SMTP.Secret), SMTPSecretColumn.AD(accountID))
		if err != nil {
			return fmt.Errorf("auth: update credentials: encrypt smtp secret: %w", err)
		}
		account.SMTPSecretEncrypted = smtpSecretEncrypted
	}

	if cfg.Sieve != nil {
		if stored.SieveHost == nil || stored.SievePort == nil || stored.SieveTLSMode == nil || stored.SieveUsername == nil {
			return &ErrInvalidAccount{Err: errors.New("account has no Sieve configuration to update")}
		}
		sieveCfg := sieve.SieveConfig{
			Host:     *stored.SieveHost,
			Port:     *stored.SievePort,
			TLSMode:  *stored.SieveTLSMode,
			Username: *stored.SieveUsername,
			Secret:   cfg.Sieve.Secret,
			Dial:     s.dial(*stored.SieveHost),
		}
		if err := s.connectSieve(ctx, sieveCfg); err != nil {
			return &ErrInvalidAccount{Err: err}
		}

		sieveSecretEncrypted, err := s.keys.Seal([]byte(cfg.Sieve.Secret), SieveSecretColumn.AD(accountID))
		if err != nil {
			return fmt.Errorf("auth: update credentials: encrypt sieve secret: %w", err)
		}
		account.SieveSecretEncrypted = sieveSecretEncrypted
	}

	if err := s.store.UpdateMailAccountCredentials(ctx, userID, accountID, account); err != nil {
		return fmt.Errorf("auth: update credentials: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "update credentials", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
	return nil
}

// mailPasswordLimit counts refused passwords per account on
// ChangeMailPassword: each is a failed login at the mail server, which may
// ban Eigenpost's address after too many.
var mailPasswordLimit = config.Limit{Attempts: 5, Window: 15 * time.Minute}

// ChangeMailPassword implements Service.ChangeMailPassword.
func (s *service) ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stored, err := s.store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return fmt.Errorf("auth: change mail password: %w", err)
	}
	if stored.IsProvider() {
		return ErrProviderAccount
	}
	// After the ownership check, so nobody can use up another person's
	// tries. The attempt counts as refused unless it is handed back below.
	attempt, wait, ok := s.mailPasswordLimit.Acquire("account:" + accountID)
	if !ok {
		return s.tooManyAttempts(ctx, "mail-password", "", wait)
	}
	if s.identityFor(stored) {
		return s.changeIdentityPassword(ctx, userID, stored, password, attempt)
	}
	err = s.connectIMAP(ctx, imap.SessionConfig{
		AccountID: accountID,
		Host:      stored.IMAPHost,
		Port:      stored.IMAPPort,
		TLSMode:   stored.IMAPTLSMode,
		Username:  stored.IMAPUsername,
		Secret:    password,
		Dial:      s.dial(stored.IMAPHost),
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			attempt.Release()
			return ctxErr
		}
		var unavailable *imap.ErrUnavailable
		if errors.As(err, &unavailable) {
			attempt.Release()
			return err
		}
		slog.Default().InfoContext(ctx, "auth: mail password refused by the mail server", "accountID", accountID, "error", err)
		return ErrInvalidCredentials
	}
	attempt.Release()
	if stored.SignsInWithTokens() {
		// The identity service is no longer set up for this account: it
		// keeps the password again.
		if err := s.switchToPassword(ctx, userID, stored, password); err != nil {
			return fmt.Errorf("auth: change mail password: %w", err)
		}
		return nil
	}
	if err := s.refreshPassword(ctx, userID, stored, stored.IMAPUsername, password, false); err != nil {
		return fmt.Errorf("auth: change mail password: %w", err)
	}
	return nil
}

// changeIdentityPassword is ChangeMailPassword for a mailbox signing in with
// tokens: the password is traded for a new session, which replaces the one
// the identity service ended. The attempt stays counted for a refused one.
func (s *service) changeIdentityPassword(ctx context.Context, userID string, stored MailAccount, password string, attempt *Attempt) error {
	g, err := s.tradePassword(ctx, stored.IMAPUsername, password)
	if err != nil {
		var tooMany *identity.TooManyAttemptsError
		switch {
		case errors.Is(err, identity.ErrInvalidGrant):
			slog.Default().InfoContext(ctx, "auth: mail password refused by the identity service", "accountID", stored.ID, "error", err)
			return ErrInvalidCredentials
		case errors.As(err, &tooMany):
			attempt.Release()
			return &ErrTooManyAttempts{RetryAfter: tooMany.RetryAfter}
		case ctx.Err() != nil:
			attempt.Release()
			return ctx.Err()
		default:
			attempt.Release()
			return &imap.ErrUnavailable{Err: err}
		}
	}
	attempt.Release()
	if err := s.storeIdentityGrant(ctx, userID, stored, g); err != nil {
		return fmt.Errorf("auth: change mail password: %w", err)
	}
	return nil
}

// refreshPassword stores password, which the mail server just accepted for
// account's IMAP login as imapUsername, as the account's IMAP password, and
// as its SMTP and ManageSieve password where those log in with the same
// username (a different username is a different password, which this
// login says nothing about). smtpStored means the caller already wrote the
// SMTP password. The account's status becomes ok. Nothing is written when
// the stored password already matched and the status is ok.
//
// Kept-open connections still hold the old password, so they are closed
// after any write; they reconnect with the new one on the next request.
func (s *service) refreshPassword(ctx context.Context, userID string, account MailAccount, imapUsername, password string, smtpStored bool) error {
	current, err := s.keys.Open(account.IMAPSecretEncrypted, IMAPSecretColumn.AD(account.ID))
	if err != nil {
		// Unreadable (say, under an earlier key): the accepted password
		// replaces it.
		slog.Default().WarnContext(ctx, "auth: stored IMAP password unreadable; replacing it", "accountID", account.ID, "error", err)
	}
	if err == nil && subtle.ConstantTimeCompare(current, []byte(password)) == 1 {
		if account.CredentialStatus != CredentialStatusNeedsUpdate {
			return nil
		}
		if err := s.store.SetMailAccountCredentialStatus(ctx, userID, account.ID, CredentialStatusOK); err != nil {
			return fmt.Errorf("set credential status: %w", err)
		}
		s.closeAccountConnections(ctx, account.ID)
		return nil
	}

	update := MailAccount{CredentialStatus: CredentialStatusOK}
	if update.IMAPSecretEncrypted, err = s.keys.Seal([]byte(password), IMAPSecretColumn.AD(account.ID)); err != nil {
		return fmt.Errorf("encrypt imap secret: %w", err)
	}
	if !smtpStored && account.SMTPUsername != nil && *account.SMTPUsername == imapUsername {
		if update.SMTPSecretEncrypted, err = s.keys.Seal([]byte(password), SMTPSecretColumn.AD(account.ID)); err != nil {
			return fmt.Errorf("encrypt smtp secret: %w", err)
		}
	}
	if account.SieveUsername != nil && *account.SieveUsername == imapUsername {
		if update.SieveSecretEncrypted, err = s.keys.Seal([]byte(password), SieveSecretColumn.AD(account.ID)); err != nil {
			return fmt.Errorf("encrypt sieve secret: %w", err)
		}
	}
	if err := s.store.UpdateMailAccountCredentials(ctx, userID, account.ID, update); err != nil {
		return fmt.Errorf("store password: %w", err)
	}
	slog.Default().InfoContext(ctx, "auth: stored the mail password the mail server accepted", "accountID", account.ID,
		"smtp", update.SMTPSecretEncrypted != nil, "sieve", update.SieveSecretEncrypted != nil)
	s.closeAccountConnections(ctx, account.ID)
	return nil
}

// closeAccountConnections closes accountID's kept-open connections, when
// there is a closer.
func (s *service) closeAccountConnections(ctx context.Context, accountID string) {
	if s.closer != nil {
		s.closeConnections(ctx, "password changed", func() error { return s.closer.CloseAccount(ctx, accountID) })
	}
}
