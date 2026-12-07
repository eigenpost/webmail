package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/eigenpost/webmail/backend/migrations"
	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const migrateUsage = `usage:
  server migrate   bring the database in EIGENPOST_DATABASE_URL up to this version's schema`

// runMigrateCommand runs `server migrate` and returns the exit status. The stack runs it before
// every start of the server, so a database left behind by an upgrade is brought up first.
func runMigrateCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintln(stderr, migrateUsage)
		return 2
	}
	url := os.Getenv("EIGENPOST_DATABASE_URL")
	if url == "" {
		fmt.Fprintln(stderr, "migrate: EIGENPOST_DATABASE_URL is not set")
		return 1
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		fmt.Fprintf(stderr, "migrate: EIGENPOST_DATABASE_URL: %v\n", err)
		return 1
	}

	// A stop between two migrations leaves the database at the last one that finished, never
	// halfway through one.
	stop := make(chan bool, 1)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		if _, ok := <-signals; ok {
			stop <- true
		}
	}()

	from, to, err := migrateUp(cfg, stop)
	if err != nil {
		fmt.Fprintf(stderr, "migrate: %v\n", err)
		return 1
	}
	if from == to {
		fmt.Fprintf(stdout, "database already at version %d\n", to)
	} else {
		fmt.Fprintf(stdout, "database migrated from version %d to %d\n", from, to)
	}
	return 0
}

// migrateUp applies every embedded migration the database doesn't have yet and returns the
// schema version before and after. The version table is golang-migrate's schema_migrations, the
// one the stand-alone migrate tool kept before the migrations moved into the server, so a
// database it migrated carries on from where it stopped.
func migrateUp(cfg *pgx.ConnConfig, stop chan bool) (from, to uint, err error) {
	db := stdlib.OpenDB(*cfg)
	defer func() {
		if cerr := db.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	driver, err := migratepgx.WithInstance(db, &migratepgx.Config{})
	if err != nil {
		return 0, 0, fmt.Errorf("database: %w", err)
	}
	source, err := iofs.New(migrations.Files, ".")
	if err != nil {
		return 0, 0, fmt.Errorf("migrations: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		return 0, 0, err
	}
	m.GracefulStop = stop

	from, dirty, err := version(m)
	if err != nil {
		return 0, 0, err
	}
	if dirty {
		return from, from, fmt.Errorf("version %d failed halfway and left the database dirty; restore the dump taken before the upgrade", from)
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return from, from, err
	}
	to, _, err = version(m)
	return from, to, err
}

// version is the database's schema version, 0 for a database no migration has touched.
func version(m *migrate.Migrate) (uint, bool, error) {
	v, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	return v, dirty, err
}
