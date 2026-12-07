package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/importer"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

const importUsage = `usage:
  eigenpost import --domain <domain> --host <host> --port <port> --tls tls|starttls|none \
    --master-user <user> [--form 'target%master'|'target*master'|authzid|auto] --mailboxes <address,...> \
    [--password-file <file>] [--contacts <url>] [--sieve-host <host> --sieve-port <port> --sieve-tls <tls>]
  eigenpost import --domain <domain> --host <host> --port <port> --tls tls|starttls|none \
    --passwords <file> [--contacts <url>] [--sieve-host <host> --sieve-port <port> --sieve-tls <tls>]

The master's password is read from --password-file, else from standard input. A --passwords file
holds one "address password" per line. Without --sieve-host, filters are looked for on the source
host's port 4190, unless that is this machine (a loopback source host, or the bundled server's
own ManageSieve): give --sieve-host for a server moved onto this one.`

// newImporter copies into the bundled server; nil without one.
func newImporter(bundled *bundledServer, pool *pgxpool.Pool, keyring *secrets.Keyring, logger *slog.Logger) *importer.Importer {
	if bundled == nil {
		return nil
	}
	imap := bundled.config.IMAP
	im := &importer.Importer{
		Store:   &importer.Postgres{Pool: pool, Keyring: keyring},
		Bundled: bundled.mox,
		Target:  importer.Endpoint{Host: imap.Host, Port: imap.Port, TLS: string(imap.TLS)},
		Logger:  logger,
	}
	if s := bundled.config.Sieve; s != nil {
		im.TargetSieve = &importer.Endpoint{Host: s.Host, Port: s.Port, TLS: string(s.TLS)}
	}
	return im
}

// importRunner is the admin app's import runner, nil without a bundled server.
func importRunner(background context.Context, im *importer.Importer) *importer.Runner {
	if im == nil {
		return nil
	}
	return importer.NewRunner(background, im)
}

// runImportCommand runs `eigenpost import`: the admin app's import, on the
// server, for a maintenance window.
func runImportCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	req, ok := parseImportArgs(args, stdin, stderr)
	if !ok {
		return 2
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg, err := loadOperatorConfig(logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "invalid operator configuration: %v\n", err)
		return 1
	}
	bundled, err := newBundled(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if bundled == nil {
		fmt.Fprintln(stderr, "no bundled mail server in the operator configuration")
		return 1
	}
	keyring, err := secrets.FromEnv()
	if err != nil {
		fmt.Fprintf(stderr, "could not load the keyset: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dbURL := os.Getenv("EIGENPOST_DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(stderr, "EIGENPOST_DATABASE_URL is not set")
		return 1
	}
	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	pool, err := pgxpool.New(connectCtx, dbURL)
	if err == nil {
		err = pool.Ping(connectCtx)
	}
	cancel()
	if err != nil {
		fmt.Fprintf(stderr, "could not reach the database: %v\n", err)
		return 1
	}
	defer pool.Close()
	return importCommand(ctx, newImporter(bundled, pool, keyring, logger), req, stdout, stderr)
}

// importCommand copies every mailbox of req in turn, printing a line per
// folder and per mailbox, and the addresses to reset last.
func importCommand(ctx context.Context, im *importer.Importer, req importer.Request, stdout, stderr io.Writer) int {
	req, err := importer.Normalize(req)
	if err == nil {
		err = im.CheckDomain(ctx, req.Domain)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 2
	}
	hooks := importer.Hooks{Folder: func(address, folder string, copied, skipped int) {
		fmt.Fprintf(stdout, "%s: %s: %d copied, %d already there\n", address, folder, copied, skipped)
	}}
	// The form is read from the source once, for every mailbox.
	req, err = im.ResolveForm(ctx, req)
	if err != nil {
		for _, address := range req.Addresses() {
			fmt.Fprintf(stdout, "%s: failed: %s\n", address, importer.Code(err))
		}
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	var reset []string
	failed := false
	for _, address := range req.Addresses() {
		p, err := im.Mailbox(ctx, req, address, hooks)
		req = req.Settled(p)
		if p.Password == importer.PasswordReset {
			reset = append(reset, address)
		}
		switch {
		case errors.Is(err, context.Canceled):
			fmt.Fprintf(stdout, "%s: stopped\n", address)
			failed = true
		case err != nil:
			fmt.Fprintf(stdout, "%s: failed: %s\n", address, p.Error)
			// The detail goes to the error stream; it never holds a password.
			fmt.Fprintf(stderr, "%s: %v\n", address, err)
			failed = true
		default:
			contacts := "no contacts"
			if p.Contacts != nil {
				contacts = fmt.Sprintf("%d contacts", *p.Contacts)
			}
			fmt.Fprintf(stdout, "%s: done: %d folders, %d copied, %d already there, %s, %s, password %s\n",
				address, p.Folders, p.Copied, p.Skipped, contacts, filtersLine(p), p.Password)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(reset) > 0 {
		fmt.Fprintf(stdout, "set these passwords in the admin app: %s\n", strings.Join(reset, ", "))
	}
	if failed {
		return 1
	}
	return 0
}

// filtersLine says what became of a mailbox's Sieve scripts.
func filtersLine(p importer.MailboxProgress) string {
	out := "no filters"
	switch {
	case p.Error == importer.ErrFiltersFailed:
		out = "filters failed"
	case p.Filters != nil:
		out = fmt.Sprintf("%d filters", *p.Filters)
	}
	if len(p.FiltersRefused) > 0 {
		out += fmt.Sprintf(" (refused: %s)", strings.Join(p.FiltersRefused, ", "))
	}
	return out
}

// parseImportArgs reads the command line and the passwords, which never come
// on it.
func parseImportArgs(args []string, stdin io.Reader, stderr io.Writer) (importer.Request, bool) {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, importUsage) }
	domain := fs.String("domain", "", "")
	host := fs.String("host", "", "")
	port := fs.Int("port", 993, "")
	tlsMode := fs.String("tls", "tls", "")
	master := fs.String("master-user", "", "")
	form := fs.String("form", "", "")
	mailboxes := fs.String("mailboxes", "", "")
	passwordFile := fs.String("password-file", "", "")
	passwordsFile := fs.String("passwords", "", "")
	contactsURL := fs.String("contacts", "", "")
	sieveHost := fs.String("sieve-host", "", "")
	sievePort := fs.Int("sieve-port", 4190, "")
	sieveTLS := fs.String("sieve-tls", "starttls", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if err == nil {
			fs.Usage()
		}
		return importer.Request{}, false
	}
	req := importer.Request{
		Source:   importer.Source{Host: *host, Port: *port, TLS: *tlsMode},
		Domain:   *domain,
		Contacts: *contactsURL,
	}
	if *sieveHost != "" {
		req.Source.Sieve = &importer.Endpoint{Host: *sieveHost, Port: *sievePort, TLS: *sieveTLS}
	}
	switch {
	case *master != "" && *passwordsFile == "":
		password, err := readMasterPassword(*passwordFile, stdin)
		if err != nil {
			fmt.Fprintf(stderr, "master password: %v\n", err)
			return importer.Request{}, false
		}
		var list []string
		for _, a := range strings.Split(*mailboxes, ",") {
			if a = strings.TrimSpace(a); a != "" {
				list = append(list, a)
			}
		}
		req.Login = importer.Login{Kind: importer.KindMaster, User: *master, Password: password, Form: *form, Mailboxes: list}
	case *master == "" && *passwordsFile != "":
		passwords, err := readPasswordsFile(*passwordsFile)
		if err != nil {
			fmt.Fprintf(stderr, "passwords: %v\n", err)
			return importer.Request{}, false
		}
		req.Login = importer.Login{Kind: importer.KindPerMailbox, Passwords: passwords}
	default:
		fs.Usage()
		return importer.Request{}, false
	}
	return req, true
}

// readMasterPassword reads the first line of path, or of stdin without one.
func readMasterPassword(path string, stdin io.Reader) (string, error) {
	r := stdin
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer func() {
			if err := f.Close(); err != nil {
				slog.Default().Debug("import: closing the password file", "error", err)
			}
		}()
		r = f
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("empty")
	}
	return line, nil
}

// readPasswordsFile reads "address password" lines; blank lines and lines
// starting with # are left out. A password may hold spaces: it is everything
// after the first run of them.
func readPasswordsFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		address, password, ok := strings.Cut(strings.TrimLeft(line, " \t"), " ")
		if !ok {
			address, password, ok = strings.Cut(strings.TrimLeft(line, " \t"), "\t")
		}
		password = strings.TrimLeft(password, " \t")
		if !ok || password == "" {
			// The line number only: the line may hold a password.
			return nil, fmt.Errorf("line %d: want an address and a password", i+1)
		}
		out[address] = password
	}
	return out, nil
}

// optionalRunner keeps a missing runner a nil interface, which the routes
// read as no bundled server.
func optionalRunner(r *importer.Runner) api.ImportRunner {
	if r == nil {
		return nil
	}
	return r
}
