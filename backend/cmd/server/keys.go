package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/importer"
	"github.com/eigenpost/webmail/backend/internal/provider"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// rotateBatch is how many values one rotation transaction re-seals: small
// enough that a batch never holds locks for long, large enough that a big
// table doesn't take forever.
const rotateBatch = 500

const keysUsage = `usage:
  server keys init --out <file>   write a keyset holding EIGENPOST_MASTER_KEY and a new primary key
  server keys add                 add a new primary key to the keyset (EIGENPOST_KEYSET_FILE)
  server keys rotate              re-seal every stored secret under the primary key
  server keys retire <id>         remove a key no stored secret uses any more`

// sealedColumn is a stored, sealed column and the SQL type of its row id,
// which rotation pages by.
type sealedColumn struct {
	secrets.Column
	idType string
}

// sealedColumns is every column holding a sealed secret.
func sealedColumns() []sealedColumn {
	var out []sealedColumn
	for _, c := range auth.SealedColumns() {
		out = append(out, sealedColumn{Column: c, idType: "uuid"})
	}
	return append(out, sealedColumn{Column: push.PrivateKeyColumn, idType: "smallint"}, sealedColumn{Column: provider.SecretColumn, idType: "text"},
		sealedColumn{Column: settings.SealedColumn, idType: "text"}, sealedColumn{Column: settings.InvitationsSealedColumn, idType: "text"},
		sealedColumn{Column: importer.PasswordColumn, idType: "text"})
}

// runKeysCommand runs `server keys ...` and returns the exit status. Output
// carries key IDs and counts, never a key or a value.
func runKeysCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, keysUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch args[0] {
	case "init":
		fs := flag.NewFlagSet("keys init", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", "", "the keyset file to create")
		if fs.Parse(args[1:]) != nil || *out == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = keysInit(*out, stdout)
	case "add":
		if len(args) != 1 {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = keysAdd(secrets.Path(), stdout)
	case "rotate", "retire":
		if (args[0] == "rotate" && len(args) != 1) || (args[0] == "retire" && len(args) != 2) {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = withKeysDatabase(ctx, func(pool *pgxpool.Pool, path string, keyring *secrets.Keyring) error {
			if args[0] == "rotate" {
				return keysRotate(ctx, pool, keyring, rotateBatch, stdout, nil)
			}
			return keysRetire(ctx, pool, path, keyring, args[1], stdout)
		})
	default:
		fmt.Fprintln(stderr, keysUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "keys %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

// keysInit writes the first keyset: the master key, so what it sealed still
// opens, and a new primary for everything sealed from now on.
func keysInit(out string, stdout io.Writer) error {
	master, err := auth.MasterKeyFromEnv()
	if err != nil {
		return err
	}
	h, rawID, primaryID, err := secrets.InitKeyset(master)
	if err != nil {
		return err
	}
	if err := secrets.CreateFile(out, h); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "raw %s\nprimary %s\n", secrets.FormatKeyID(rawID), secrets.FormatKeyID(primaryID))
	return nil
}

// keysAdd adds a new primary key. The running server keeps the keyset it
// loaded, so it needs a restart before it seals with the new key.
func keysAdd(path string, stdout io.Writer) error {
	if path == "" {
		return fmt.Errorf("neither %s nor %s is set", secrets.KeysetFileEnvVar, secrets.DataDirEnvVar)
	}
	h, err := secrets.ReadFile(path)
	if err != nil {
		return err
	}
	m := keyset.NewManagerFromHandle(h)
	id, err := secrets.AddPrimary(m)
	if err != nil {
		return err
	}
	next, err := m.Handle()
	if err != nil {
		return fmt.Errorf("keyset: %w", err)
	}
	if err := secrets.ReplaceFile(path, next); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "primary %s\n", secrets.FormatKeyID(id))
	return nil
}

// withKeysDatabase loads the keyset and opens the database for rotate and retire.
func withKeysDatabase(ctx context.Context, run func(pool *pgxpool.Pool, path string, keyring *secrets.Keyring) error) error {
	path := secrets.Path()
	keyring, err := secrets.FromEnv()
	if err != nil {
		return err
	}
	dbURL := os.Getenv("EIGENPOST_DATABASE_URL")
	if dbURL == "" {
		return errors.New("EIGENPOST_DATABASE_URL is not set")
	}
	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(connectCtx, dbURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(connectCtx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	return run(pool, path, keyring)
}

// rotateCounts is what rotation did to one column.
type rotateCounts struct {
	resealed, current, changed, unreadable int
}

// keysRotate re-seals every stored secret under the primary key, bound to its
// row. Each value is updated only where the column still holds what was read,
// so a password changed meanwhile is left as the server wrote it. Running it
// again only counts what's already current. afterBatch, when set, runs after
// each committed batch (tests stop it there).
func keysRotate(ctx context.Context, pool *pgxpool.Pool, keyring *secrets.Keyring, batch int, stdout io.Writer, afterBatch func()) error {
	primary := secrets.FormatKeyID(keyring.PrimaryID())
	for _, col := range sealedColumns() {
		counts, err := rotateColumn(ctx, pool, keyring, col, primary, batch, afterBatch)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		fmt.Fprintf(stdout, "%s: %d re-sealed, %d already current", col, counts.resealed, counts.current)
		if counts.changed > 0 {
			fmt.Fprintf(stdout, ", %d changed meanwhile", counts.changed)
		}
		if counts.unreadable > 0 {
			fmt.Fprintf(stdout, ", %d unreadable by any key", counts.unreadable)
		}
		fmt.Fprintln(stdout)
	}
	return nil
}

// sealedRow is one stored value and its row id.
type sealedRow struct {
	id     string
	sealed []byte
}

// readBatch reads up to limit non-null values of col after the row id after
// ("" for the first batch), in id order.
func readBatch(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, col sealedColumn, after string, limit int) ([]sealedRow, error) {
	table := pgx.Identifier{col.Table}.Sanitize()
	idCol := pgx.Identifier{col.IDColumn}.Sanitize()
	column := pgx.Identifier{col.Name}.Sanitize()
	sql := fmt.Sprintf(`SELECT %s::text, %s FROM %s WHERE %s IS NOT NULL ORDER BY %s LIMIT $1`, idCol, column, table, column, idCol)
	args := []any{limit}
	if after != "" {
		sql = fmt.Sprintf(`SELECT %s::text, %s FROM %s WHERE %s IS NOT NULL AND %s > $2::%s ORDER BY %s LIMIT $1`,
			idCol, column, table, column, idCol, col.idType, idCol)
		args = append(args, after)
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sealedRow, error) {
		var v sealedRow
		err := r.Scan(&v.id, &v.sealed)
		return v, err
	})
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return out, nil
}

func rotateColumn(ctx context.Context, pool *pgxpool.Pool, keyring *secrets.Keyring, col sealedColumn, primary string, batch int, afterBatch func()) (rotateCounts, error) {
	var counts rotateCounts
	table := pgx.Identifier{col.Table}.Sanitize()
	idCol := pgx.Identifier{col.IDColumn}.Sanitize()
	column := pgx.Identifier{col.Name}.Sanitize()
	update := fmt.Sprintf(`UPDATE %s SET %s = $1 WHERE %s = $2::%s AND %s = $3`, table, column, idCol, col.idType, column)

	after := ""
	for {
		n, err := func() (n int, err error) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				return 0, fmt.Errorf("begin: %w", err)
			}
			defer func() {
				if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err == nil {
					err = fmt.Errorf("rollback: %w", rbErr)
				}
			}()
			values, err := readBatch(ctx, tx, col, after, batch)
			if err != nil {
				return 0, err
			}
			var step rotateCounts
			for _, v := range values {
				ad := col.AD(v.id)
				plain, err := keyring.Open(v.sealed, ad)
				if err != nil {
					// Nothing can re-seal it; the person enters the password again.
					step.unreadable++
					continue
				}
				if keyring.KeyIDOf(v.sealed) == primary {
					step.current++
					continue
				}
				resealed, err := keyring.Seal(plain, ad)
				if err != nil {
					return 0, err
				}
				tag, err := tx.Exec(ctx, update, resealed, v.id, v.sealed)
				if err != nil {
					return 0, fmt.Errorf("update: %w", err)
				}
				if tag.RowsAffected() == 0 {
					// The server wrote a new value since this one was read; it
					// is sealed under the server's primary already.
					step.changed++
					continue
				}
				step.resealed++
			}
			if err := tx.Commit(ctx); err != nil {
				return 0, fmt.Errorf("commit: %w", err)
			}
			counts.resealed += step.resealed
			counts.current += step.current
			counts.changed += step.changed
			counts.unreadable += step.unreadable
			if len(values) > 0 {
				after = values[len(values)-1].id
			}
			return len(values), nil
		}()
		if err != nil {
			return counts, err
		}
		if afterBatch != nil && n > 0 {
			afterBatch()
		}
		if n < batch {
			return counts, nil
		}
	}
}

// keysRetire removes key idText from the keyset file, unless a stored value
// still uses it.
func keysRetire(ctx context.Context, pool *pgxpool.Pool, path string, keyring *secrets.Keyring, idText string, stdout io.Writer) error {
	id, err := secrets.ParseKeyID(idText)
	if err != nil {
		return err
	}
	if id == keyring.PrimaryID() {
		return fmt.Errorf("key %s is the primary key; add a new one and rotate first", idText)
	}
	// RAW values carry no key ID, so a RAW key counts every value without one.
	want := secrets.FormatKeyID(id)
	if keyring.IsRaw(id) {
		want = secrets.RawKeyID
	}
	var inUse []string
	for _, col := range sealedColumns() {
		n, err := countSealedBy(ctx, pool, keyring, col, want)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		if n > 0 {
			inUse = append(inUse, fmt.Sprintf("%s (%d)", col, n))
		}
	}
	if len(inUse) > 0 {
		return fmt.Errorf("key %s still seals values in %v; run `server keys rotate` first", idText, inUse)
	}
	m := keyset.NewManagerFromHandle(keyring.Handle())
	if err := m.Delete(id); err != nil {
		return fmt.Errorf("key %s: %w", idText, err)
	}
	next, err := m.Handle()
	if err != nil {
		return fmt.Errorf("keyset: %w", err)
	}
	if err := secrets.ReplaceFile(path, next); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "retired %s\n", idText)
	return nil
}

// countSealedBy counts col's values whose key is keyID, reading in batches.
func countSealedBy(ctx context.Context, pool *pgxpool.Pool, keyring *secrets.Keyring, col sealedColumn, keyID string) (int, error) {
	n, after := 0, ""
	for {
		values, err := readBatch(ctx, pool, col, after, rotateBatch)
		if err != nil {
			return 0, err
		}
		for _, v := range values {
			if keyring.KeyIDOf(v.sealed) == keyID {
				n++
			}
		}
		if len(values) < rotateBatch {
			return n, nil
		}
		after = values[len(values)-1].id
	}
}
