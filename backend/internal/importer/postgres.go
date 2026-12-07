package importer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// PasswordColumn holds the password an import gave a mailbox it created when
// Eigenpost held none, sealed and bound to the mailbox's address.
var PasswordColumn = secrets.Column{Table: "import_mailboxes", Name: "password_sealed", IDColumn: "address"}

// Postgres is the Store in Eigenpost's database.
type Postgres struct {
	Pool    *pgxpool.Pool
	Keyring *secrets.Keyring
}

// Folder implements Store.
func (s *Postgres) Folder(ctx context.Context, address, folder string) (uint32, uint32, bool, error) {
	var validity, last int64
	err := s.Pool.QueryRow(ctx, `SELECT uid_validity, last_uid FROM import_folders WHERE address = $1 AND folder = $2`,
		address, folder).Scan(&validity, &last)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("import: read folder: %w", err)
	}
	return uint32(validity), uint32(last), true, nil
}

// SaveFolder implements Store.
func (s *Postgres) SaveFolder(ctx context.Context, address, folder string, uidValidity, lastUID uint32) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO import_folders (address, folder, uid_validity, last_uid, updated_at) VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (address, folder) DO UPDATE
		SET uid_validity = EXCLUDED.uid_validity, last_uid = EXCLUDED.last_uid, updated_at = now()`,
		address, folder, int64(uidValidity), int64(lastUID))
	if err != nil {
		return fmt.Errorf("import: save folder: %w", err)
	}
	return nil
}

// HeldPassword implements Store: the password of the most recently updated
// mail account whose login is address, signing in with a password that last
// worked. Only the login counts: an address someone signed in with may be an
// alias of another mailbox, whose password this must never become.
func (s *Postgres) HeldPassword(ctx context.Context, address string) (string, bool, error) {
	var id string
	var sealed []byte
	err := s.Pool.QueryRow(ctx, `
		SELECT id, imap_secret_encrypted FROM mail_accounts
		WHERE sign_in_kind = 'password' AND credential_status = 'ok' AND imap_secret_encrypted IS NOT NULL
		  AND lower(imap_username) = $1
		ORDER BY updated_at DESC
		LIMIT 1`, strings.ToLower(address)).Scan(&id, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("import: held password: %w", err)
	}
	plain, err := s.Keyring.Open(sealed, auth.IMAPSecretColumn.AD(id))
	if err != nil {
		return "", false, fmt.Errorf("import: held password: %w", err)
	}
	return string(plain), true, nil
}

// ImportPassword implements Store.
func (s *Postgres) ImportPassword(ctx context.Context, address string) (string, bool, error) {
	var sealed []byte
	err := s.Pool.QueryRow(ctx, `SELECT password_sealed FROM import_mailboxes WHERE address = $1`, address).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && sealed == nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("import: password: %w", err)
	}
	plain, err := s.Keyring.Open(sealed, PasswordColumn.AD(address))
	if err != nil {
		return "", false, fmt.Errorf("import: password: %w", err)
	}
	return string(plain), true, nil
}

// SaveImportPassword implements Store.
func (s *Postgres) SaveImportPassword(ctx context.Context, address, password string) error {
	sealed, err := s.Keyring.Seal([]byte(password), PasswordColumn.AD(address))
	if err != nil {
		return fmt.Errorf("import: seal password: %w", err)
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO import_mailboxes (address, password_sealed, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (address) DO UPDATE SET password_sealed = EXCLUDED.password_sealed, updated_at = now()`,
		address, sealed)
	if err != nil {
		return fmt.Errorf("import: save password: %w", err)
	}
	return nil
}

// ContactsCopied implements Store.
func (s *Postgres) ContactsCopied(ctx context.Context, address string) (bool, error) {
	var copied bool
	err := s.Pool.QueryRow(ctx, `SELECT contacts_copied_at IS NOT NULL FROM import_mailboxes WHERE address = $1`, address).Scan(&copied)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("import: contacts copied: %w", err)
	}
	return copied, nil
}

// SaveContacts implements Store.
func (s *Postgres) SaveContacts(ctx context.Context, address string, cards []contacts.Imported) error {
	if err := contacts.HoldImported(ctx, s.Pool, address, cards); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO import_mailboxes (address, contacts_copied_at, updated_at) VALUES ($1, now(), now())
		ON CONFLICT (address) DO UPDATE SET contacts_copied_at = now(), updated_at = now()`, address)
	if err != nil {
		return fmt.Errorf("import: contacts copied: %w", err)
	}
	return nil
}
