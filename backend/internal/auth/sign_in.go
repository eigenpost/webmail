package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Login implements Service.Login.
func (s *service) Login(ctx context.Context, req LoginRequest) (LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	ip := ipKey(req.ClientIP)
	addr, err := config.NormalizeAddress(req.Email)
	if err != nil {
		// Counted against the client only: there is no address to count.
		if _, wait, ok := s.signInLimit.Acquire(ip); !ok {
			return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", "", wait)
		}
		slog.Default().InfoContext(ctx, "auth: login refused: not an email address")
		return LoginResult{}, ErrInvalidCredentials
	}
	// The limit comes before the rules, any lookup and any connection, so
	// a refused attempt costs nothing. The attempt counts as a failure
	// unless it is handed back below.
	attempt, wait, ok := s.signInLimit.Acquire(addressKey(addr), ip)
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "sign-in", addr, wait)
	}
	// The address is checked before the password, so a mailbox is never asked
	// for it where it can't sign in. A refusal stays counted: the administrator
	// lookup behind it answers whether an address is an administrator's.
	if err := s.checkSignInAddress(ctx, addr, req.Host); err != nil {
		var wrong *ErrWrongAddress
		if !errors.As(err, &wrong) {
			attempt.Release()
		}
		return LoginResult{}, err
	}
	result, err := s.login(ctx, addr, req.Password, req.Origin)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		// A failure: the attempt stays counted. One line with the client, so
		// an operator's tools (fail2ban, say) can block whoever keeps failing;
		// the mail server only ever sees this server.
		slog.Default().InfoContext(ctx, "auth: sign-in failed", "event", "sign_in_failed", "domain", domainOf(addr), "clientIP", req.ClientIP)
	case err == nil, errors.As(err, new(*ErrTwoFactorRequired)):
		// The password was right: the address starts over; the client's
		// count only loses this attempt.
		attempt.Release()
		s.signInLimit.Reset(addressKey(addr))
	default:
		// The server or the database failed, not the person.
		attempt.Release()
	}
	return result, err
}

// tooManyAttempts logs a refusal by a failure limit and returns its error.
func (s *service) tooManyAttempts(ctx context.Context, limit, addr string, wait time.Duration) error {
	slog.Default().InfoContext(ctx, "auth: login refused: too many failed attempts", "limit", limit, "domain", domainOf(addr), "retryAfter", wait.String())
	return &ErrTooManyAttempts{RetryAfter: wait}
}

// login is Login after normalisation and the failure limit. origin is the
// page signing in, for a passkey as the second factor; "" for none.
func (s *service) login(ctx context.Context, addr, password, origin string) (LoginResult, error) {
	// The rules come before any resolve or connection: a refused domain
	// never reaches discovery.
	if !s.signInAllowed(ctx, addr, "") {
		if err := s.signInUndecided(ctx, addr, ""); err != nil {
			slog.Default().WarnContext(ctx, "auth: login refused for now: the bundled server's domains aren't known yet", "domain", domainOf(addr))
			return LoginResult{}, err
		}
		slog.Default().InfoContext(ctx, "auth: login refused: the rules do not let the address sign in", "domain", domainOf(addr))
		return LoginResult{}, ErrInvalidCredentials
	}

	target, err := s.signInTarget(ctx, addr)
	if err != nil {
		return LoginResult{}, err
	}

	// A mailbox on the bundled server trades its password for a session at
	// the identity service, which checks it as IMAP would.
	var grant *identity.Grant
	if s.identityHost(target.imap.host) {
		g, err := s.tradePasswordAt(ctx, target.imap.username, password, origin)
		var needFactor *identity.FactorRequiredError
		if errors.As(err, &needFactor) {
			// The password was right; the mail server asks for its own
			// second factor before anything is stored.
			return LoginResult{}, s.beginServerFactor(addr, target, origin, needFactor)
		}
		if err != nil {
			err = signInRefusal(ctx, err)
			if errors.Is(err, ErrInvalidCredentials) {
				slog.Default().InfoContext(ctx, "auth: login refused: the identity service did not accept the sign-in", "domain", domainOf(addr))
				if target.exists {
					s.recordSignInAttempt(ctx, target.user.ID, SignInWrongPassword, "")
				}
			}
			return LoginResult{}, err
		}
		grant = &g
	} else if err := s.connectIMAP(ctx, target.sessionConfig(password, s.dial(target.imap.host))); err != nil {
		var unavailable *imap.ErrUnavailable
		switch {
		case errors.Is(err, discovery.ErrBlockedAddress):
			slog.Default().WarnContext(ctx, "auth: login refused: the mail server's address is not allowed", "domain", domainOf(addr), "imapHost", target.imap.host)
			return LoginResult{}, ErrInvalidCredentials
		case errors.As(err, &unavailable):
			// Infrastructure problem, not a credentials problem --
			// propagate as-is.
			return LoginResult{}, err
		}
		// Everything else (ErrReauthRequired, a dial-succeeded-but-login-
		// rejected failure, or any other connect failure) is the
		// deliberately generic "invalid credentials".
		slog.Default().InfoContext(ctx, "auth: login refused: the mail server did not accept the sign-in", "domain", domainOf(addr), "error", err)
		// Only a User's own history keeps it: an address that belongs to no
		// one leaves nothing behind.
		if target.exists {
			s.recordSignInAttempt(ctx, target.user.ID, SignInWrongPassword, "")
		}
		return LoginResult{}, ErrInvalidCredentials
	}

	user, err := s.recordSignIn(ctx, addr, target, password, grant)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: %w", err)
	}
	// Bounded by discovery's own 3 s limit; never fails the sign-in.
	s.fillSieve(ctx, user.ID, user.PrimaryAccountID, addr)
	return s.finishSignIn(ctx, user)
}

// finishSignIn ends a sign-in whose mailbox was proved: a pending
// two-factor login when the User has two-factor on, else a session and an
// access token.
func (s *service) finishSignIn(ctx context.Context, user User) (LoginResult, error) {
	return s.finish(ctx, user, false)
}

// finish is finishSignIn; factorDone means the mail server already checked
// its own second factor, so Eigenpost's isn't asked, and moves to the mail
// server if it is still kept here.
func (s *service) finish(ctx context.Context, user User, factorDone bool) (LoginResult, error) {
	user, err := s.promoteBootstrapAdmin(ctx, user)
	if err != nil {
		return LoginResult{}, err
	}
	if IsAdministratorsOnly(ctx) && !user.IsAdministrator {
		slog.Default().InfoContext(ctx, "auth: login refused: the admin app admits administrators only", "userID", user.ID)
		return LoginResult{}, ErrNotAdministrator
	}
	s.refreshSieve(ctx, user)
	if factorDone {
		s.moveTwoFactor(ctx, user)
	} else {
		cred, hasCred, err := s.store.GetTwoFactorCredential(ctx, user.ID)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: login: %w", err)
		}
		if hasCred && len(cred.TOTPSecretEncrypted) > 0 {
			token, err := s.beginPendingLogin(user.ID, user.SignInSubject())
			if err != nil {
				return LoginResult{}, fmt.Errorf("auth: login: %w", err)
			}
			return LoginResult{}, &ErrTwoFactorRequired{PendingLoginToken: token, Factors: []string{"totp", "recovery"}}
		}
	}
	return s.signedIn(ctx, user)
}

// signedIn issues a session and an access token to user, whose sign-in is
// complete, telling whether a second factor must be set up first.
func (s *service) signedIn(ctx context.Context, user User) (LoginResult, error) {
	session, err := s.issueSession(ctx, user.ID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: issue session: %w", err)
	}

	user.SecondFactorSetup = s.secondFactorSetup(ctx, user)
	accessToken, accessTokenExpiresAt, err := s.mintAccessToken(user)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: login: mint access token: %w", err)
	}

	return LoginResult{
		Session:              session,
		AccessToken:          accessToken,
		AccessTokenExpiresAt: accessTokenExpiresAt,
		SetupRequired:        user.SecondFactorSetup,
	}, nil
}

// mailServer is one server's connection settings and login name.
type mailServer struct {
	host     string
	port     int
	tls      imap.TLSMode
	username string
}

func serverFrom(e config.Endpoint, username string) mailServer {
	return mailServer{host: e.Host, port: e.Port, tls: imap.TLSMode(e.TLS), username: username}
}

// storedSMTP returns account's SMTP settings, or false when any is missing.
func storedSMTP(a MailAccount) (mailServer, bool) {
	if a.SMTPHost == nil || a.SMTPPort == nil || a.SMTPTLSMode == nil || a.SMTPUsername == nil || a.SMTPSecretEncrypted == nil {
		return mailServer{}, false
	}
	return mailServer{host: *a.SMTPHost, port: *a.SMTPPort, tls: *a.SMTPTLSMode, username: *a.SMTPUsername}, true
}

// signIn is who is signing in and with which servers, decided before the
// password is checked.
type signIn struct {
	user    User        // zero for a new User
	primary MailAccount // the existing User's primary account
	exists  bool

	imap mailServer // the server the password is checked against
	// updateIMAP: imap replaces the primary account's stored IMAP settings.
	updateIMAP bool
	// smtp, when set, is stored as the account's SMTP settings (with the
	// sign-in password): always for a new User; for an existing one when a
	// `servers` entry differs from what is stored, or nothing is stored.
	smtp *mailServer
}

func (t signIn) sessionConfig(password string, dial imap.DialFunc) imap.SessionConfig {
	return imap.SessionConfig{
		AccountID: t.primary.ID,
		Host:      t.imap.host,
		Port:      t.imap.port,
		TLSMode:   t.imap.tls,
		Username:  t.imap.username,
		Secret:    password,
		Dial:      dial,
	}
}

// signInTarget finds the User for addr and the servers to check the password
// against. Nothing is written.
func (s *service) signInTarget(ctx context.Context, addr string) (signIn, error) {
	user, err := s.store.FindUserBySignInAddress(ctx, addr)
	if err == nil {
		return s.existingSignIn(ctx, addr, user)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}

	res, err := s.resolve(ctx, addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return signIn{}, ctxErr
		}
		slog.Default().InfoContext(ctx, "auth: login refused: no mail servers found for the domain", "domain", domainOf(addr), "error", err)
		return signIn{}, ErrInvalidCredentials
	}

	user, err = s.store.FindUserByPrimaryIMAP(ctx, res.IMAP.Host, res.Username)
	if err == nil {
		return s.existingSignIn(ctx, addr, user)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	smtpServer := serverFrom(res.SMTP, res.Username)
	return signIn{imap: serverFrom(res.IMAP, res.Username), smtp: &smtpServer}, nil
}

// existingSignIn checks the password against the stored IMAP settings,
// unless a `servers` entry for the domain overrides them, and
// fills a missing SMTP server from the configuration.
func (s *service) existingSignIn(ctx context.Context, addr string, user User) (signIn, error) {
	// The User keeps the address they first signed in with (recordSignIn),
	// so that is what every later request is checked against: an alias of
	// an address the rules refuse doesn't get in either.
	if user.SignInAddress != nil && !s.signInAllowed(ctx, *user.SignInAddress, "") {
		if err := s.signInUndecided(ctx, *user.SignInAddress, ""); err != nil {
			slog.Default().WarnContext(ctx, "auth: login refused for now: the bundled server's domains aren't known yet", "domain", domainOf(*user.SignInAddress))
			return signIn{}, err
		}
		slog.Default().InfoContext(ctx, "auth: login refused: the rules do not let the user's address sign in", "domain", domainOf(*user.SignInAddress))
		return signIn{}, ErrInvalidCredentials
	}
	primary, err := s.store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	// This User signs in through Google or Microsoft: a password is never
	// sent to the provider's server for them.
	if primary.IsProvider() {
		slog.Default().InfoContext(ctx, "auth: login refused: the user signs in through a provider", "domain", domainOf(addr), "provider", primary.SignInKind)
		return signIn{}, ErrInvalidCredentials
	}
	t := signIn{
		user:    user,
		primary: primary,
		exists:  true,
		imap:    mailServer{host: primary.IMAPHost, port: primary.IMAPPort, tls: primary.IMAPTLSMode, username: primary.IMAPUsername},
	}

	res, err := s.configuredOnly(addr)
	if errors.Is(err, discovery.ErrNotFound) {
		return t, nil
	}
	if err != nil {
		return signIn{}, fmt.Errorf("auth: login: %w", err)
	}
	configuredSMTP := serverFrom(res.SMTP, res.Username)
	stored, hasSMTP := storedSMTP(primary)
	if res.Overrides() {
		if configuredIMAP := serverFrom(res.IMAP, res.Username); configuredIMAP != t.imap {
			t.imap = configuredIMAP
			t.updateIMAP = true
		}
		if !hasSMTP || stored != configuredSMTP {
			t.smtp = &configuredSMTP
		}
	} else if !hasSMTP {
		t.smtp = &configuredSMTP
	}
	return t, nil
}

func (s *service) resolve(ctx context.Context, addr string) (discovery.Result, error) {
	if s.resolver == nil {
		return discovery.Result{}, discovery.ErrNotFound
	}
	return s.resolver.Resolve(ctx, addr)
}

func (s *service) configuredOnly(addr string) (discovery.Result, error) {
	if s.resolver == nil {
		return discovery.Result{}, discovery.ErrNotFound
	}
	return s.resolver.ConfiguredOnly(addr)
}

// recordSignIn stores what a successful sign-in decided: a new User, or an
// existing one's changed servers and its sign-in address. With grant, the
// mailbox signed in at the identity service: its session is stored and the
// password isn't; on failure the session is ended, since nothing holds it.
func (s *service) recordSignIn(ctx context.Context, addr string, t signIn, password string, grant *identity.Grant) (User, error) {
	user, err := s.storeSignIn(ctx, addr, t, password, grant)
	if err != nil && grant != nil {
		s.revokeSession(ctx, t.primary.ID, grant.SessionID, "the sign-in couldn't be stored")
	}
	return user, err
}

func (s *service) storeSignIn(ctx context.Context, addr string, t signIn, password string, grant *identity.Grant) (User, error) {
	account := MailAccount{
		ID:           t.primary.ID,
		IMAPHost:     t.imap.host,
		IMAPPort:     t.imap.port,
		IMAPTLSMode:  t.imap.tls,
		IMAPUsername: t.imap.username,
	}
	if grant != nil {
		account.SignInKind = SignInEigenpost
	}
	if !t.exists {
		// The secrets name their row, so a new account's id is chosen first.
		id, err := NewRowID()
		if err != nil {
			return User{}, err
		}
		account.ID = id
	}
	// The identity service is no longer set up for an account that signed in
	// with tokens: it keeps the password again, before any SMTP password is
	// written beside it.
	passwordAgain := t.exists && grant == nil && t.primary.SignsInWithTokens()
	if passwordAgain {
		if err := s.switchToPassword(ctx, t.user.ID, t.primary, password); err != nil {
			return User{}, fmt.Errorf("store password: %w", err)
		}
	}
	if t.smtp != nil {
		host, port, mode, username := t.smtp.host, t.smtp.port, t.smtp.tls, t.smtp.username
		account.SMTPHost, account.SMTPPort, account.SMTPTLSMode, account.SMTPUsername = &host, &port, &mode, &username
		if grant == nil {
			secret, err := s.keys.Seal([]byte(password), SMTPSecretColumn.AD(account.ID))
			if err != nil {
				return User{}, fmt.Errorf("encrypt smtp secret: %w", err)
			}
			account.SMTPSecretEncrypted = secret
		}
	}

	user := t.user
	if !t.exists {
		if grant != nil {
			refresh, err := s.sealIdentityRefresh(account.ID, *grant)
			if err != nil {
				return User{}, err
			}
			account.IdentityRefreshEncrypted, account.IdentitySessionID = refresh, grant.SessionID
		} else {
			secret, err := s.keys.Seal([]byte(password), IMAPSecretColumn.AD(account.ID))
			if err != nil {
				return User{}, fmt.Errorf("encrypt secret: %w", err)
			}
			account.IMAPSecretEncrypted = secret
		}
		account.CredentialStatus = CredentialStatusOK
		var err error
		user, _, err = s.store.CreateSignedInUser(ctx, account, addr)
		if errors.Is(err, ErrSignInAddressTaken) {
			// Another first sign-in for this address won the race: sign in
			// as the User it created, whose account holds that sign-in.
			if grant != nil {
				s.revokeSession(ctx, account.ID, grant.SessionID, "another sign-in for the address won")
			}
			user, err = s.store.FindUserBySignInAddress(ctx, addr)
		} else if err == nil && grant != nil {
			s.identity.Keep(account.ID, *grant)
		}
		if err != nil {
			return User{}, fmt.Errorf("create user: %w", err)
		}
	} else if t.updateIMAP || t.smtp != nil {
		if err := s.store.UpdateMailAccountServers(ctx, user.ID, t.primary.ID, account); err != nil {
			return User{}, fmt.Errorf("update servers: %w", err)
		}
		slog.Default().InfoContext(ctx, "auth: login updated the account's servers from the operator configuration",
			"accountID", t.primary.ID, "imapHost", t.imap.host, "imapChanged", t.updateIMAP, "smtpSet", t.smtp != nil)
	}
	switch {
	case !t.exists, passwordAgain:
		// The credentials were stored with the account above.
	case grant != nil:
		// The session replaces whatever the account signed in with.
		if err := s.storeIdentityGrant(ctx, user.ID, t.primary, *grant); err != nil {
			return User{}, fmt.Errorf("store identity session: %w", err)
		}
	default:
		// The password just opened the mailbox, so it is the mailbox's
		// password now, even if it was changed outside Eigenpost since the
		// last sign-in.
		if err := s.refreshPassword(ctx, user.ID, t.primary, t.imap.username, password, t.smtp != nil); err != nil {
			return User{}, fmt.Errorf("refresh password: %w", err)
		}
	}

	// Only a User without an address gets this one: a User found by host
	// and username through another address (an alias of the same mailbox)
	// keeps the address they first signed in with.
	if user.SignInAddress == nil {
		if err := s.store.SetSignInAddress(ctx, user.ID, addr); err != nil {
			return User{}, fmt.Errorf("record sign-in address: %w", err)
		}
		recorded := addr
		user.SignInAddress = &recorded
	}
	return user, nil
}

func domainOf(addr string) string {
	_, d, _ := strings.Cut(addr, "@")
	return d
}

// mintAccessToken is the shared, unexported implementation both
// Service.MintAccessToken and Login/CompleteTwoFactorLogin's own
// access-token-minting step go through -- no parallel embed-and-sign logic.
func (s *service) mintAccessToken(user User) (token string, expiresAt time.Time, err error) {
	expiresAt = s.now().Add(AccessTokenTTL)
	claims := AccessTokenClaims{
		UserID:            user.ID,
		IsAdministrator:   user.IsAdministrator,
		ExpiresAt:         expiresAt,
		SecondFactorSetup: user.SecondFactorSetup,
		SignIn:            user.SignInSubject(),
	}
	token, err = s.tokens.MintAccessToken(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// MintAccessToken implements Service.MintAccessToken.
func (s *service) MintAccessToken(ctx context.Context, user User) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	return s.mintAccessToken(user)
}

// issueSession generates a fresh Session token and persists it.
func (s *service) issueSession(ctx context.Context, userID string) (Session, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return Session{}, err
	}
	id, err := newSessionID()
	if err != nil {
		return Session{}, err
	}

	client := SignInClientFrom(ctx)
	now := s.now()
	session := Session{
		Token:       token,
		UserID:      userID,
		CreatedAt:   now,
		ExpiresAt:   now.Add(s.sessionDuration),
		ID:          id,
		LastAddress: client.addressString(),
		UserAgent:   truncateUTF8(client.UserAgent, maxUserAgent),
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return Session{}, err
	}
	// Every session starts with a sign-in, so the history can mark the one
	// in use.
	s.recordSignInAttempt(ctx, userID, SignInOK, token)
	return session, nil
}

// Logout implements Service.Logout: idempotent.
func (s *service) Logout(ctx context.Context, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if token == "" {
		return nil
	}
	// Resolve the user before the session is gone, to close their
	// connections after.
	var userID string
	if s.closer != nil {
		if sess, err := s.store.GetSession(ctx, token); err == nil {
			userID = sess.UserID
		}
	}
	if err := s.store.DeleteSession(ctx, token); err != nil {
		return err
	}
	if userID != "" {
		s.closeConnections(ctx, "logout", func() error { return s.closer.CloseUser(ctx, userID) })
	}
	return nil
}

// closeConnections runs a ConnectionCloser call. A failure is logged but
// never fails the user's action, which has already succeeded.
func (s *service) closeConnections(ctx context.Context, action string, close func() error) {
	if err := close(); err != nil {
		slog.Default().WarnContext(ctx, "auth: closing kept-open mail connections failed", "action", action, "error", err)
	}
}

// CurrentUser implements Service.CurrentUser: missing and
// expired Sessions are treated identically -- both simply ErrUnauthenticated.
func (s *service) CurrentUser(ctx context.Context, token string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	if token == "" {
		return User{}, ErrUnauthenticated
	}

	session, err := s.store.GetSession(ctx, token)
	if err != nil {
		return User{}, ErrUnauthenticated
	}
	if !session.ExpiresAt.After(s.now()) {
		return User{}, ErrUnauthenticated
	}

	user, err := s.store.GetUserByID(ctx, session.UserID)
	if err != nil {
		return User{}, ErrUnauthenticated
	}

	// A session outlives a restart; the rules in force decide, so a change
	// applies to sessions already open.
	if subject := user.SignInSubject(); !s.stillSignedIn(ctx, subject) {
		slog.Default().InfoContext(ctx, "auth: session ended: the rules do not let the user sign in", "userID", user.ID, "domain", domainOf(subject))
		if err := s.EndSessions(ctx, user.ID); err != nil {
			return User{}, fmt.Errorf("auth: current user: %w", err)
		}
		return User{}, ErrSignInRefused
	}

	if cred, ok, err := s.store.GetTwoFactorCredential(ctx, user.ID); err == nil && ok && len(cred.TOTPSecretEncrypted) > 0 {
		user.TwoFactorEnabled = true
	}
	user.SecondFactorSetup = s.secondFactorSetup(ctx, user)
	if !user.TwoFactorEnabled {
		user.TwoFactorEnabled = s.serverHasFactor(ctx, user)
	}

	s.TouchSession(ctx, user.ID, token)
	return user, nil
}

// EndSessions implements Service.EndSessions.
func (s *service) EndSessions(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.DeleteSessionsForUser(ctx, userID); err != nil {
		return fmt.Errorf("auth: end sessions: %w", err)
	}
	if s.closer != nil {
		s.closeConnections(ctx, "end sessions", func() error { return s.closer.CloseUser(ctx, userID) })
	}
	return nil
}

// GetUser implements Service.GetUser.
func (s *service) GetUser(ctx context.Context, userID string) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return User{}, fmt.Errorf("auth: get user %q: %w", userID, err)
	}
	return user, nil
}
