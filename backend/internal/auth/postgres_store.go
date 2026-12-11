package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore is the pgx-backed Store implementation against the schema
// created by backend/migrations/ (0001_account_management,
// 0002_sign_in_address, 0003_trusted_senders, 0004_user_preferences). Every
// query touching a User-owned table is parameterized by that owning User's
// ID as part of the SQL itself -- never fetched unscoped
// and filtered in Go.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore wraps an already-configured connection pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var (
	_ Store              = (*PostgresStore)(nil)
	_ SieveSettingsStore = (*PostgresStore)(nil)
)

func (s *PostgresStore) CreateUserWithPrimaryAccount(ctx context.Context, account MailAccount) (User, MailAccount, error) {
	return s.createUser(ctx, account, nil)
}

func (s *PostgresStore) CreateSignedInUser(ctx context.Context, account MailAccount, address string) (User, MailAccount, error) {
	return s.createUser(ctx, account, &address)
}

// createUser creates a User, with signInAddress when given, and its primary
// account in one transaction.
func (s *PostgresStore) createUser(ctx context.Context, account MailAccount, signInAddress *string) (User, MailAccount, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create user: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID string
	if err := tx.QueryRow(ctx,
		`INSERT INTO users (is_administrator, sign_in_address) VALUES (false, $1) RETURNING id`, signInAddress,
	).Scan(&userID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == sqlstateUniqueViolation && pgErr.ConstraintName == signInAddressIndex {
			return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create user: %w", ErrSignInAddressTaken)
		}
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create user: %w", err)
	}

	account.OwnerUserID = userID
	account.IsPrimary = true
	rowID, err := accountRowID(account)
	if err != nil {
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create primary mail account: %w", err)
	}

	var accountID string
	if err := tx.QueryRow(ctx, insertMailAccountSQL,
		rowID, account.OwnerUserID, account.IsPrimary,
		account.IMAPHost, account.IMAPPort, string(account.IMAPTLSMode), account.IMAPUsername, imapSecretOrNull(account.IMAPSecretEncrypted),
		nullableTLSMode(account.SMTPTLSMode), account.SMTPHost, account.SMTPPort, account.SMTPUsername, account.SMTPSecretEncrypted,
		nullableTLSMode(account.SieveTLSMode), account.SieveHost, account.SievePort, account.SieveUsername, account.SieveSecretEncrypted,
		credentialStatusOrDefault(account.CredentialStatus), signInKindOrDefault(account.SignInKind), account.ProviderGrantEncrypted, account.ProviderScopes,
		secretOrNull(account.IdentityRefreshEncrypted), account.IdentitySessionID,
	).Scan(&accountID); err != nil {
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create primary mail account: %w", err)
	}

	if _, err := tx.Exec(ctx,
		`UPDATE users SET primary_account_id = $1 WHERE id = $2`,
		accountID, userID,
	); err != nil {
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: set primary account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return User{}, MailAccount{}, fmt.Errorf("auth: postgres: create user: commit: %w", err)
	}

	user, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return User{}, MailAccount{}, err
	}
	mailAccount, err := s.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return User{}, MailAccount{}, err
	}
	return user, mailAccount, nil
}

// userColumns, usersWithPrimary and scanUser keep every users query reading
// the same fields, so a column added to User is loaded everywhere a User is.
// The primary account is aliased p; its IMAP username comes with the User
// (User.PrimaryIMAPUsername), so the sign-in lists need no second query.
const (
	userColumns      = `u.id, COALESCE(u.primary_account_id::text, ''), u.is_administrator, u.created_at, u.sign_in_address, COALESCE(p.imap_username, '')`
	usersWithPrimary = `users u LEFT JOIN mail_accounts p ON p.id = u.primary_account_id`
)

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.PrimaryAccountID, &u.IsAdministrator, &u.CreatedAt, &u.SignInAddress, &u.PrimaryIMAPUsername)
	return u, err
}

func (s *PostgresStore) GetUserByID(ctx context.Context, id string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM `+usersWithPrimary+` WHERE u.id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, fmt.Errorf("auth: postgres: user %q not found: %w", id, ErrUserNotFound)
		}
		return User{}, fmt.Errorf("auth: postgres: get user: %w", err)
	}
	return u, nil
}

func (s *PostgresStore) FindUserByPrimaryIMAP(ctx context.Context, imapHost, imapUsername string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns+`
		 FROM users u
		 JOIN mail_accounts p ON p.id = u.primary_account_id
		 WHERE p.imap_host = $1 AND p.imap_username = $2`,
		imapHost, imapUsername,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, fmt.Errorf("auth: postgres: no user with primary IMAP account %s@%s: %w", imapUsername, imapHost, errors.Join(ErrUserNotFound, pgx.ErrNoRows))
		}
		return User{}, fmt.Errorf("auth: postgres: find user by primary imap: %w", err)
	}
	return u, nil
}

func (s *PostgresStore) FindUserBySignInAddress(ctx context.Context, address string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM `+usersWithPrimary+` WHERE u.sign_in_address = $1`, address))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, fmt.Errorf("auth: postgres: no user with sign-in address %s: %w", address, errors.Join(ErrUserNotFound, pgx.ErrNoRows))
		}
		return User{}, fmt.Errorf("auth: postgres: find user by sign-in address: %w", err)
	}
	return u, nil
}

// signInAddressIndex is the unique index 0002_sign_in_address.up.sql
// creates; a unique violation (SQLSTATE 23505) naming it means another User
// has the address.
const (
	signInAddressIndex      = "users_sign_in_address_key"
	sqlstateUniqueViolation = "23505"
)

func (s *PostgresStore) SetSignInAddress(ctx context.Context, userID string, address string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE users SET sign_in_address = $2 WHERE id = $1`, userID, address)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == sqlstateUniqueViolation && pgErr.ConstraintName == signInAddressIndex {
			return fmt.Errorf("auth: postgres: set sign-in address for user %q: %w", userID, ErrSignInAddressTaken)
		}
		return fmt.Errorf("auth: postgres: set sign-in address: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set sign-in address: user %q not found: %w", userID, ErrUserNotFound)
	}
	return nil
}

const mailAccountColumns = `
	id, owner_user_id, is_primary,
	imap_host, imap_port, imap_tls_mode, imap_username, imap_secret_encrypted,
	smtp_host, smtp_port, smtp_tls_mode, smtp_username, smtp_secret_encrypted,
	sieve_host, sieve_port, sieve_tls_mode, sieve_username, sieve_secret_encrypted,
	credential_status, created_at, updated_at, new_signature_id, reply_signature_id,
	sign_in_kind, provider_grant_encrypted, provider_grant_renewed_at, COALESCE(provider_scopes, ''),
	identity_refresh_encrypted, COALESCE(identity_session_id, '')`

func (s *PostgresStore) ListMailAccounts(ctx context.Context, ownerUserID string) ([]MailAccount, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+mailAccountColumns+` FROM mail_accounts WHERE owner_user_id = $1 ORDER BY created_at`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list mail accounts: %w", err)
	}
	defer rows.Close()

	var accounts []MailAccount
	for rows.Next() {
		a, err := scanMailAccountRow(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: postgres: list mail accounts: scan: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list mail accounts: %w", err)
	}
	return accounts, nil
}

// scanMailAccountRow scans one mail_accounts row selected via
// mailAccountColumns, in that exact column order.
func scanMailAccountRow(row pgx.Row) (MailAccount, error) {
	var m MailAccount
	var imapTLS string
	var smtpTLS, sieveTLS *string
	if err := row.Scan(
		&m.ID, &m.OwnerUserID, &m.IsPrimary,
		&m.IMAPHost, &m.IMAPPort, &imapTLS, &m.IMAPUsername, &m.IMAPSecretEncrypted,
		&m.SMTPHost, &m.SMTPPort, &smtpTLS, &m.SMTPUsername, &m.SMTPSecretEncrypted,
		&m.SieveHost, &m.SievePort, &sieveTLS, &m.SieveUsername, &m.SieveSecretEncrypted,
		&m.CredentialStatus, &m.CreatedAt, &m.UpdatedAt, &m.NewSignatureID, &m.ReplySignatureID,
		&m.SignInKind, &m.ProviderGrantEncrypted, &m.ProviderGrantRenewedAt, &m.ProviderScopes,
		&m.IdentityRefreshEncrypted, &m.IdentitySessionID,
	); err != nil {
		return MailAccount{}, err
	}
	m.IMAPTLSMode = imap.TLSMode(imapTLS)
	if smtpTLS != nil {
		mode := imap.TLSMode(*smtpTLS)
		m.SMTPTLSMode = &mode
	}
	if sieveTLS != nil {
		mode := imap.TLSMode(*sieveTLS)
		m.SieveTLSMode = &mode
	}
	return m, nil
}

func (s *PostgresStore) GetMailAccount(ctx context.Context, ownerUserID string, accountID string) (MailAccount, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+mailAccountColumns+` FROM mail_accounts WHERE owner_user_id = $1 AND id = $2`,
		ownerUserID, accountID,
	)
	m, err := scanMailAccountRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return MailAccount{}, fmt.Errorf("auth: postgres: mail account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
		}
		return MailAccount{}, fmt.Errorf("auth: postgres: get mail account: %w", err)
	}
	return m, nil
}

const insertMailAccountSQL = `
	INSERT INTO mail_accounts (
		id, owner_user_id, is_primary,
		imap_host, imap_port, imap_tls_mode, imap_username, imap_secret_encrypted,
		smtp_tls_mode, smtp_host, smtp_port, smtp_username, smtp_secret_encrypted,
		sieve_tls_mode, sieve_host, sieve_port, sieve_username, sieve_secret_encrypted,
		credential_status, sign_in_kind, provider_grant_encrypted, provider_scopes,
		identity_refresh_encrypted, identity_session_id
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, NULLIF($22, ''),
		$23, NULLIF($24, ''))
	RETURNING id`

// accountRowID is the id a new account row gets: the one its secrets were
// sealed for, else a new one. It's never left to the database's default,
// because a sealed secret names its row.
func accountRowID(account MailAccount) (string, error) {
	if account.ID != "" {
		return account.ID, nil
	}
	return NewRowID()
}

func nullableTLSMode(mode *imap.TLSMode) *string {
	if mode == nil {
		return nil
	}
	s := string(*mode)
	return &s
}

func credentialStatusOrDefault(status string) string {
	if status == "" {
		return CredentialStatusOK
	}
	return status
}

func signInKindOrDefault(kind string) string {
	if kind == "" {
		return SignInPassword
	}
	return kind
}

// imapSecretOrNull stores a provider account's absent IMAP password as NULL:
// pgx writes an empty, non-nil slice as an empty value, which the row check
// refuses.
func imapSecretOrNull(secret []byte) []byte {
	return secretOrNull(secret)
}

// secretOrNull stores an absent sealed value as NULL, as imapSecretOrNull.
func secretOrNull(secret []byte) []byte {
	if len(secret) == 0 {
		return nil
	}
	return secret
}

func (s *PostgresStore) InsertMailAccount(ctx context.Context, account MailAccount) (MailAccount, error) {
	rowID, err := accountRowID(account)
	if err != nil {
		return MailAccount{}, fmt.Errorf("auth: postgres: insert mail account: %w", err)
	}
	var accountID string
	err = s.pool.QueryRow(ctx, insertMailAccountSQL,
		rowID, account.OwnerUserID, false,
		account.IMAPHost, account.IMAPPort, string(account.IMAPTLSMode), account.IMAPUsername, imapSecretOrNull(account.IMAPSecretEncrypted),
		nullableTLSMode(account.SMTPTLSMode), account.SMTPHost, account.SMTPPort, account.SMTPUsername, account.SMTPSecretEncrypted,
		nullableTLSMode(account.SieveTLSMode), account.SieveHost, account.SievePort, account.SieveUsername, account.SieveSecretEncrypted,
		credentialStatusOrDefault(account.CredentialStatus), signInKindOrDefault(account.SignInKind), account.ProviderGrantEncrypted, account.ProviderScopes,
		secretOrNull(account.IdentityRefreshEncrypted), account.IdentitySessionID,
	).Scan(&accountID)
	if err != nil {
		return MailAccount{}, fmt.Errorf("auth: postgres: insert mail account: %w", err)
	}
	return s.GetMailAccount(ctx, account.OwnerUserID, accountID)
}

func (s *PostgresStore) DeleteMailAccount(ctx context.Context, ownerUserID string, accountID string) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM mail_accounts WHERE owner_user_id = $1 AND id = $2 AND is_primary = false`,
		ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: delete mail account: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: delete mail account: no matching non-primary account %q for user %q", accountID, ownerUserID)
	}
	return nil
}

func (s *PostgresStore) UpdateMailAccountCredentials(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			imap_secret_encrypted = $1,
			smtp_secret_encrypted = COALESCE($2::bytea, smtp_secret_encrypted),
			sieve_secret_encrypted = COALESCE($3::bytea, sieve_secret_encrypted),
			credential_status = $4,
			updated_at = now()
		 WHERE owner_user_id = $5 AND id = $6`,
		account.IMAPSecretEncrypted, account.SMTPSecretEncrypted, account.SieveSecretEncrypted,
		credentialStatusOrDefault(account.CredentialStatus),
		ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: update mail account credentials: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: update mail account credentials: no matching account %q for user %q", accountID, ownerUserID)
	}
	return nil
}

func (s *PostgresStore) UpdateMailAccountServers(ctx context.Context, ownerUserID string, accountID string, account MailAccount) error {
	if err := checkSMTPSettings(account); err != nil {
		return fmt.Errorf("auth: postgres: update mail account servers: %w", err)
	}
	// A NULL SMTP parameter keeps the stored column (no SMTP given).
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			imap_host = $1, imap_port = $2, imap_tls_mode = $3, imap_username = $4,
			smtp_host = COALESCE($5::text, smtp_host),
			smtp_port = COALESCE($6::integer, smtp_port),
			smtp_tls_mode = COALESCE($7::text, smtp_tls_mode),
			smtp_username = COALESCE($8::text, smtp_username),
			smtp_secret_encrypted = COALESCE($9::bytea, smtp_secret_encrypted),
			updated_at = now()
		 WHERE owner_user_id = $10 AND id = $11`,
		account.IMAPHost, account.IMAPPort, string(account.IMAPTLSMode), account.IMAPUsername,
		account.SMTPHost, account.SMTPPort, nullableTLSMode(account.SMTPTLSMode), account.SMTPUsername, account.SMTPSecretEncrypted,
		ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: update mail account servers: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: update mail account servers: no matching account %q for user %q", accountID, ownerUserID)
	}
	return nil
}

func (s *PostgresStore) SetProviderGrant(ctx context.Context, ownerUserID string, accountID string, grant []byte, renewedAt time.Time) error {
	if len(grant) == 0 {
		return errors.New("auth: postgres: set provider grant: the grant is empty")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET provider_grant_encrypted = $1, provider_grant_renewed_at = $2, updated_at = now()
		 WHERE owner_user_id = $3 AND id = $4 AND sign_in_kind IN ('google', 'microsoft')`,
		grant, renewedAt, ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set provider grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set provider grant: provider account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) SwitchMailAccountToProvider(ctx context.Context, ownerUserID string, accountID string, account MailAccount, renewedAt time.Time) error {
	if !account.IsProvider() || len(account.ProviderGrantEncrypted) == 0 || account.SMTPHost == nil || account.SMTPPort == nil || account.SMTPTLSMode == nil || account.SMTPUsername == nil {
		return errors.New("auth: postgres: switch to provider: a provider kind, grant and SMTP settings are required")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			sign_in_kind = $1, provider_grant_encrypted = $2, provider_grant_renewed_at = $3,
			imap_host = $4, imap_port = $5, imap_tls_mode = $6, imap_username = $7, imap_secret_encrypted = NULL,
			smtp_host = $8, smtp_port = $9, smtp_tls_mode = $10, smtp_username = $11, smtp_secret_encrypted = NULL,
			sieve_host = NULL, sieve_port = NULL, sieve_tls_mode = NULL, sieve_username = NULL, sieve_secret_encrypted = NULL,
			credential_status = 'ok', provider_scopes = NULLIF($14, ''), updated_at = now()
		 WHERE owner_user_id = $12 AND id = $13 AND sign_in_kind = 'password'`,
		account.SignInKind, account.ProviderGrantEncrypted, renewedAt,
		account.IMAPHost, account.IMAPPort, string(account.IMAPTLSMode), account.IMAPUsername,
		*account.SMTPHost, *account.SMTPPort, string(*account.SMTPTLSMode), *account.SMTPUsername,
		ownerUserID, accountID, account.ProviderScopes,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: switch to provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: switch to provider: password account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) SwitchMailAccountToIdentity(ctx context.Context, ownerUserID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error {
	if len(refresh) == 0 || sessionID == "" {
		return errors.New("auth: postgres: switch to identity: a refresh token and session are required")
	}
	// Without ifPassword, a password or eigenpost row; with it, only the
	// password row still holding that password.
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			sign_in_kind = 'eigenpost', identity_refresh_encrypted = $1, identity_session_id = $2,
			imap_secret_encrypted = NULL, smtp_secret_encrypted = NULL, sieve_secret_encrypted = NULL,
			credential_status = 'ok', updated_at = now()
		 WHERE owner_user_id = $3 AND id = $4
		   AND (($5::bytea IS NULL AND sign_in_kind IN ('password', 'eigenpost'))
		     OR (sign_in_kind = 'password' AND imap_secret_encrypted = $5::bytea))`,
		refresh, sessionID, ownerUserID, accountID, secretOrNull(ifPassword),
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: switch to identity: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: switch to identity: account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) RotateIdentityRefresh(ctx context.Context, ownerUserID, accountID, sessionID string, refresh []byte) error {
	if len(refresh) == 0 {
		return errors.New("auth: postgres: rotate identity refresh token: the token is empty")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET identity_refresh_encrypted = $1, updated_at = now()
		 WHERE owner_user_id = $2 AND id = $3 AND sign_in_kind = 'eigenpost' AND identity_session_id = $4`,
		refresh, ownerUserID, accountID, sessionID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: rotate identity refresh token: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: rotate identity refresh token: session of account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) SwitchMailAccountToPassword(ctx context.Context, ownerUserID, accountID string, account MailAccount) error {
	if len(account.IMAPSecretEncrypted) == 0 {
		return errors.New("auth: postgres: switch to password: an IMAP password is required")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			sign_in_kind = 'password', identity_refresh_encrypted = NULL, identity_session_id = NULL,
			imap_secret_encrypted = $1, smtp_secret_encrypted = $2,
			credential_status = 'ok', updated_at = now()
		 WHERE owner_user_id = $3 AND id = $4 AND sign_in_kind = 'eigenpost'`,
		account.IMAPSecretEncrypted, secretOrNull(account.SMTPSecretEncrypted), ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: switch to password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: switch to password: eigenpost account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) SetProviderScopes(ctx context.Context, ownerUserID string, accountID string, scopes string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET provider_scopes = NULLIF($1, ''), updated_at = now()
		 WHERE owner_user_id = $2 AND id = $3 AND sign_in_kind IN ('google', 'microsoft')`,
		scopes, ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set provider scopes: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set provider scopes: provider account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

func (s *PostgresStore) SetProviderGrantRenewedAt(ctx context.Context, ownerUserID string, accountID string, renewedAt time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET provider_grant_renewed_at = $1
		 WHERE owner_user_id = $2 AND id = $3 AND sign_in_kind IN ('google', 'microsoft')`,
		renewedAt, ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set provider grant renewal time: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set provider grant renewal time: provider account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

// SetMailAccountSieve implements SieveSettingsStore. An
// account that already has Sieve settings keeps them.
func (s *PostgresStore) SetMailAccountSieve(ctx context.Context, ownerUserID, accountID string, account MailAccount) error {
	// Username and secret may be nil: the account then logs in to Sieve with
	// its IMAP login (SieveLogin).
	if account.SieveHost == nil || account.SievePort == nil || account.SieveTLSMode == nil {
		return errors.New("auth: postgres: set mail account sieve: host, port and TLS mode are required")
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET
			sieve_host = $1, sieve_port = $2, sieve_tls_mode = $3, sieve_username = $4,
			sieve_secret_encrypted = $5, updated_at = now()
		 WHERE owner_user_id = $6 AND id = $7 AND sieve_host IS NULL`,
		*account.SieveHost, *account.SievePort, string(*account.SieveTLSMode), account.SieveUsername, account.SieveSecretEncrypted,
		ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set mail account sieve: %w", err)
	}
	return nil
}

func (s *PostgresStore) SetMailAccountSignatureDefaults(ctx context.Context, ownerUserID string, accountID string, newID *string, replyID *string) error {
	// The ids are checked again here so a signature of another User can't
	// slip in between the caller's check and this write.
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET new_signature_id = $1, reply_signature_id = $2, updated_at = now()
		 WHERE owner_user_id = $3 AND id = $4
		   AND ($1::uuid IS NULL OR EXISTS (SELECT 1 FROM signatures WHERE id = $1 AND user_id = $3))
		   AND ($2::uuid IS NULL OR EXISTS (SELECT 1 FROM signatures WHERE id = $2 AND user_id = $3))`,
		newID, replyID, ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set signature defaults: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set signature defaults: account %q of user %q: %w", accountID, ownerUserID, ErrMailAccountNotFound)
	}
	return nil
}

const signatureColumns = `id, name, html, created_at, updated_at`

func scanSignature(row pgx.Row) (Signature, error) {
	var sig Signature
	err := row.Scan(&sig.ID, &sig.Name, &sig.HTML, &sig.CreatedAt, &sig.UpdatedAt)
	return sig, err
}

func (s *PostgresStore) ListSignatures(ctx context.Context, userID string) ([]Signature, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+signatureColumns+` FROM signatures WHERE user_id = $1 ORDER BY created_at, id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list signatures: %w", err)
	}
	defer rows.Close()

	signatures := []Signature{}
	for rows.Next() {
		sig, err := scanSignature(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: postgres: list signatures: scan: %w", err)
		}
		signatures = append(signatures, sig)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list signatures: %w", err)
	}
	return signatures, nil
}

func (s *PostgresStore) CreateSignature(ctx context.Context, userID string, name string, html string, max int) (Signature, error) {
	// The User's row is locked first, so two concurrent creates can't both
	// pass the count.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Signature{}, fmt.Errorf("auth: postgres: create signature: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return Signature{}, fmt.Errorf("auth: postgres: create signature: lock user: %w", err)
	}
	sig, err := scanSignature(tx.QueryRow(ctx,
		`INSERT INTO signatures (user_id, name, html)
		 SELECT $1, $2, $3 WHERE (SELECT count(*) FROM signatures WHERE user_id = $1) < $4
		 RETURNING `+signatureColumns,
		userID, name, html, max,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Signature{}, ErrTooManySignatures
	}
	if err != nil {
		return Signature{}, fmt.Errorf("auth: postgres: create signature: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Signature{}, fmt.Errorf("auth: postgres: create signature: %w", err)
	}
	return sig, nil
}

func (s *PostgresStore) UpdateSignature(ctx context.Context, userID string, id string, name string, html string) (Signature, error) {
	sig, err := scanSignature(s.pool.QueryRow(ctx,
		`UPDATE signatures SET name = $3, html = $4, updated_at = now()
		 WHERE user_id = $1 AND id = $2 RETURNING `+signatureColumns,
		userID, id, name, html,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Signature{}, ErrSignatureNotFound
	}
	if err != nil {
		return Signature{}, fmt.Errorf("auth: postgres: update signature: %w", err)
	}
	return sig, nil
}

func (s *PostgresStore) DeleteSignature(ctx context.Context, userID string, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM signatures WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return fmt.Errorf("auth: postgres: delete signature: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSignatureNotFound
	}
	return nil
}

func (s *PostgresStore) SetMailAccountCredentialStatus(ctx context.Context, ownerUserID string, accountID string, status string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE mail_accounts SET credential_status = $1, updated_at = now() WHERE owner_user_id = $2 AND id = $3`,
		status, ownerUserID, accountID,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: set mail account credential status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: set mail account credential status: no matching account %q for user %q", accountID, ownerUserID)
	}
	return nil
}

func (s *PostgresStore) GetTwoFactorCredential(ctx context.Context, userID string) (TwoFactorCredential, bool, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT user_id, totp_secret_encrypted, pending_secret_encrypted, created_at, updated_at
		 FROM two_factor_credentials WHERE user_id = $1`,
		userID,
	)
	var c TwoFactorCredential
	if err := row.Scan(&c.UserID, &c.TOTPSecretEncrypted, &c.PendingSecretEncrypted, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TwoFactorCredential{}, false, nil
		}
		return TwoFactorCredential{}, false, fmt.Errorf("auth: postgres: get two-factor credential: %w", err)
	}
	return c, true, nil
}

func (s *PostgresStore) UpsertTwoFactorCredential(ctx context.Context, cred TwoFactorCredential) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO two_factor_credentials (user_id, totp_secret_encrypted, pending_secret_encrypted)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (user_id) DO UPDATE SET
			totp_secret_encrypted = EXCLUDED.totp_secret_encrypted,
			pending_secret_encrypted = EXCLUDED.pending_secret_encrypted,
			updated_at = now()`,
		cred.UserID, cred.TOTPSecretEncrypted, cred.PendingSecretEncrypted,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: upsert two-factor credential: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteTwoFactorCredential(ctx context.Context, userID string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM two_factor_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("auth: postgres: delete two-factor credential: recovery codes: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM two_factor_credentials WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("auth: postgres: delete two-factor credential: %w", err)
	}
	return nil
}

func (s *PostgresStore) ReplaceRecoveryCodes(ctx context.Context, userID string, codes []RecoveryCode) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("auth: postgres: replace recovery codes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM two_factor_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("auth: postgres: replace recovery codes: delete: %w", err)
	}
	for _, c := range codes {
		if _, err := tx.Exec(ctx,
			`INSERT INTO two_factor_recovery_codes (user_id, code_hash, consumed) VALUES ($1, $2, $3)`,
			userID, c.CodeHash, c.Consumed,
		); err != nil {
			return fmt.Errorf("auth: postgres: replace recovery codes: insert: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("auth: postgres: replace recovery codes: commit: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListRecoveryCodes(ctx context.Context, userID string) ([]RecoveryCode, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, user_id, code_hash, consumed, created_at FROM two_factor_recovery_codes WHERE user_id = $1`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list recovery codes: %w", err)
	}
	defer rows.Close()

	var codes []RecoveryCode
	for rows.Next() {
		var c RecoveryCode
		if err := rows.Scan(&c.ID, &c.UserID, &c.CodeHash, &c.Consumed, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth: postgres: list recovery codes: scan: %w", err)
		}
		codes = append(codes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list recovery codes: %w", err)
	}
	return codes, nil
}

func (s *PostgresStore) ConsumeRecoveryCode(ctx context.Context, userID string, id string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE two_factor_recovery_codes SET consumed = true WHERE user_id = $1 AND id = $2 AND consumed = false`,
		userID, id,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: consume recovery code: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("auth: postgres: consume recovery code: already consumed or not found")
	}
	return nil
}

// HashSessionToken is what the sessions table keeps of a token, so reading the
// database gives nobody a live session (migration 0006). Tables that belong
// to a session refer to it by this.
func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *PostgresStore) CreateSession(ctx context.Context, session Session) error {
	_, err := s.pool.Exec(ctx,
		// A session made without an id (only tests and older callers) still gets
		// a random one: an empty id would be shared, and the second would clash.
		`INSERT INTO sessions (token_hash, user_id, expires_at, id, last_address, user_agent)
		 VALUES ($1, $2, $3, COALESCE(NULLIF($4, ''), encode(gen_random_bytes(16), 'hex')), $5, $6)`,
		HashSessionToken(session.Token), session.UserID, session.ExpiresAt, session.ID, session.LastAddress, session.UserAgent,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: create session: %w", err)
	}
	return nil
}

func (s *PostgresStore) GetSession(ctx context.Context, token string) (Session, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT user_id, created_at, expires_at, id, last_active_at, last_address, user_agent FROM sessions WHERE token_hash = $1`,
		HashSessionToken(token),
	)
	sess := Session{Token: token}
	if err := row.Scan(&sess.UserID, &sess.CreatedAt, &sess.ExpiresAt, &sess.ID, &sess.LastActiveAt, &sess.LastAddress, &sess.UserAgent); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, fmt.Errorf("auth: postgres: session not found: %w", pgx.ErrNoRows)
		}
		return Session{}, fmt.Errorf("auth: postgres: get session: %w", err)
	}
	return sess, nil
}

func (s *PostgresStore) DeleteSession(ctx context.Context, token string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, HashSessionToken(token)); err != nil {
		return fmt.Errorf("auth: postgres: delete session: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteSessionsForUser(ctx context.Context, userID string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("auth: postgres: delete sessions for user: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteOtherSessions(ctx context.Context, userID, keep string) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, HashSessionToken(keep))
	if err != nil {
		return 0, fmt.Errorf("auth: postgres: delete other sessions: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// ListSessions implements Store.
func (s *PostgresStore) ListSessions(ctx context.Context, userID, currentSession string, now time.Time) ([]LiveSession, error) {
	// Without a session the comparison is with NULL, which marks nothing.
	var current *string
	if currentSession != "" {
		h := HashSessionToken(currentSession)
		current = &h
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_agent, last_address, last_active_at, created_at, COALESCE(token_hash = $2::text, false)
		FROM sessions
		WHERE user_id = $1 AND expires_at > $3
		ORDER BY last_active_at DESC, created_at DESC, id`, userID, current, now)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list sessions: %w", err)
	}
	defer rows.Close()
	out := []LiveSession{}
	for rows.Next() {
		var ls LiveSession
		if err := rows.Scan(&ls.ID, &ls.UserAgent, &ls.LastAddress, &ls.LastActiveAt, &ls.CreatedAt, &ls.Current); err != nil {
			return nil, fmt.Errorf("auth: postgres: list sessions: scan: %w", err)
		}
		out = append(out, ls)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list sessions: %w", err)
	}
	return out, nil
}

// DeleteSessionByID implements Store.
func (s *PostgresStore) DeleteSessionByID(ctx context.Context, userID, id string, now time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id = $2 AND expires_at > $3`, userID, id, now)
	if err != nil {
		return false, fmt.Errorf("auth: postgres: delete session by id: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// TouchSession implements Store. The condition on last_active_at keeps
// several server processes to one write a minute between them.
func (s *PostgresStore) TouchSession(ctx context.Context, userID, token string, at time.Time, address string, notBefore time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE sessions SET last_active_at = $3, last_address = $4
		WHERE token_hash = $1 AND user_id = $2 AND last_active_at <= $5`,
		HashSessionToken(token), userID, at, address, notBefore)
	if err != nil {
		return fmt.Errorf("auth: postgres: touch session: %w", err)
	}
	return nil
}

// RecordSignIn implements Store.
func (s *PostgresStore) RecordSignIn(ctx context.Context, in SignIn) error {
	var tokenHash *string
	if in.SessionToken != "" {
		h := HashSessionToken(in.SessionToken)
		tokenHash = &h
	}
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sign_ins (user_id, at, client_address, user_agent, result, session_token_hash) VALUES ($1, $2, $3, $4, $5, $6)`,
		in.UserID, in.At, in.ClientAddress, in.UserAgent, in.Result, tokenHash,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: record sign-in: %w", err)
	}
	return nil
}

// ListSignIns implements Store.
func (s *PostgresStore) ListSignIns(ctx context.Context, userID, currentSession string, since time.Time, limit int) ([]SignIn, error) {
	// Without a session the comparison is with NULL, which marks nothing.
	var current *string
	if currentSession != "" {
		h := HashSessionToken(currentSession)
		current = &h
	}
	rows, err := s.pool.Query(ctx, `
		SELECT at, result, client_address, user_agent, COALESCE(session_token_hash = $2::text, false)
		FROM sign_ins
		WHERE user_id = $1 AND at >= $3
		ORDER BY at DESC, id DESC
		LIMIT $4`, userID, current, since, limit)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list sign-ins: %w", err)
	}
	defer rows.Close()
	out := []SignIn{}
	for rows.Next() {
		in := SignIn{UserID: userID}
		if err := rows.Scan(&in.At, &in.Result, &in.ClientAddress, &in.UserAgent, &in.Current); err != nil {
			return nil, fmt.Errorf("auth: postgres: list sign-ins: scan: %w", err)
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list sign-ins: %w", err)
	}
	return out, nil
}

// PruneSignIns implements Store.
func (s *PostgresStore) PruneSignIns(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sign_ins WHERE at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("auth: postgres: prune sign-ins: %w", err)
	}
	return tag.RowsAffected(), nil
}

// CreateHandoff implements Store.
func (s *PostgresStore) CreateHandoff(ctx context.Context, tokenHash string, h Handoff, now time.Time) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM session_handoffs WHERE expires_at <= $1`, now); err != nil {
		return fmt.Errorf("auth: postgres: create handoff: %w", err)
	}
	_, err := s.pool.Exec(ctx,
		`INSERT INTO session_handoffs (token_hash, user_id, two_factor, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, h.UserID, h.TwoFactor, h.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("auth: postgres: create handoff: %w", err)
	}
	return nil
}

// UseHandoff implements Store. Deleting it in the same statement that reads
// it makes two requests with one token find it once between them.
func (s *PostgresStore) UseHandoff(ctx context.Context, tokenHash string) (Handoff, error) {
	var h Handoff
	err := s.pool.QueryRow(ctx,
		`DELETE FROM session_handoffs WHERE token_hash = $1 RETURNING user_id, two_factor, expires_at`, tokenHash,
	).Scan(&h.UserID, &h.TwoFactor, &h.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Handoff{}, ErrLinkInvalid
	}
	if err != nil {
		return Handoff{}, fmt.Errorf("auth: postgres: use handoff: %w", err)
	}
	return h, nil
}

func (s *PostgresStore) PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error) {
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT password_changed_at FROM users WHERE id = $1`, userID).Scan(&at); err != nil {
		return nil, fmt.Errorf("auth: postgres: password changed at: %w", err)
	}
	return at, nil
}

func (s *PostgresStore) SetPasswordChangedAt(ctx context.Context, userID string, at time.Time) error {
	if _, err := s.pool.Exec(ctx, `UPDATE users SET password_changed_at = $2 WHERE id = $1`, userID, at); err != nil {
		return fmt.Errorf("auth: postgres: set password changed at: %w", err)
	}
	return nil
}

const accountLinkColumns = `id, kind, COALESCE(user_id::text, ''), COALESCE(address, ''), COALESCE(recovery_address, ''),
	COALESCE(created_by::text, ''), expires_at, used_at, created_at`

func (s *PostgresStore) ListTrustedSenders(ctx context.Context, userID string) ([]TrustedSender, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT address, created_at FROM trusted_senders WHERE user_id = $1 ORDER BY address`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("auth: postgres: list trusted senders: %w", err)
	}
	defer rows.Close()

	senders := []TrustedSender{}
	for rows.Next() {
		var t TrustedSender
		if err := rows.Scan(&t.Address, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth: postgres: list trusted senders: scan: %w", err)
		}
		senders = append(senders, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: postgres: list trusted senders: %w", err)
	}
	return senders, nil
}

func (s *PostgresStore) AddTrustedSender(ctx context.Context, userID string, address string) error {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO trusted_senders (user_id, address) VALUES ($1, $2)
		 ON CONFLICT (user_id, address) DO NOTHING`,
		userID, address,
	); err != nil {
		return fmt.Errorf("auth: postgres: add trusted sender: %w", err)
	}
	return nil
}

func (s *PostgresStore) RemoveTrustedSender(ctx context.Context, userID string, address string) error {
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM trusted_senders WHERE user_id = $1 AND address = $2`,
		userID, address,
	); err != nil {
		return fmt.Errorf("auth: postgres: remove trusted sender: %w", err)
	}
	return nil
}

func (s *PostgresStore) GetPreferences(ctx context.Context, userID string) (Preferences, *time.Time, error) {
	var data []byte
	var updated time.Time
	err := s.pool.QueryRow(ctx,
		`SELECT prefs, updated_at FROM user_preferences WHERE user_id = $1`,
		userID,
	).Scan(&data, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return Preferences{}, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: get preferences: %w", err)
	}
	prefs, err := decodePreferences(data)
	if err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: get preferences: %w", err)
	}
	return prefs, &updated, nil
}

// sqlstateForeignKeyViolation is what inserting a user_preferences row for
// a user_id that isn't in users raises.
const sqlstateForeignKeyViolation = "23503"

// PatchPreferences makes sure userID has a row, locks it (SELECT ... FOR
// UPDATE), merges in Go with MergePreferences -- the same code the fake
// store runs, so validation and the size limit are measured one way -- and
// writes the result, all in one transaction. A concurrent patch waits for
// the lock and then merges into this one's result, so patches to different
// fields both survive. A refused patch rolls back, leaving no row behind.
func (s *PostgresStore) PatchPreferences(ctx context.Context, userID string, patch map[string]json.RawMessage) (prefs Preferences, updatedAt *time.Time, err error) {
	if len(patch) == 0 {
		return s.GetPreferences(ctx, userID)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: begin: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("auth: postgres: patch preferences: rollback: %w", rbErr))
		}
	}()

	if _, err := tx.Exec(ctx,
		`INSERT INTO user_preferences (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`,
		userID,
	); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == sqlstateForeignKeyViolation {
			return nil, nil, fmt.Errorf("auth: postgres: patch preferences: user %q not found: %w", userID, ErrUserNotFound)
		}
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: %w", err)
	}

	var data []byte
	if err := tx.QueryRow(ctx,
		`SELECT prefs FROM user_preferences WHERE user_id = $1 FOR UPDATE`,
		userID,
	).Scan(&data); err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: lock: %w", err)
	}
	stored, err := decodePreferences(data)
	if err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: %w", err)
	}

	merged, err := MergePreferences(stored, patch)
	if err != nil {
		return nil, nil, err
	}
	encoded, err := EncodePreferences(merged)
	if err != nil {
		return nil, nil, err
	}

	var updated time.Time
	if err := tx.QueryRow(ctx,
		`UPDATE user_preferences SET prefs = $2::jsonb, updated_at = now()
		 WHERE user_id = $1 RETURNING updated_at`,
		userID, string(encoded),
	).Scan(&updated); err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("auth: postgres: patch preferences: commit: %w", err)
	}
	return merged, &updated, nil
}
