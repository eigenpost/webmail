# Imapio webmail

A self-hosted webmail for the mail accounts people already have, on any IMAP server. One install serves
several domains, each with its own name, logo and colours. Free software under the AGPL.

<p>
  <img src="docs/images/desktop-light.png" alt="The inbox with a conversation open, light theme" width="100%">
</p>
<p>
  <img src="docs/images/desktop-dark.png" alt="The same inbox in the dark theme" width="64%">
  <img src="docs/images/phone-message.png" alt="A message on a phone, with Archive, Unread, Reply and More at the bottom" width="17%">
  <img src="docs/images/phone-list.png" alt="The inbox on a phone" width="17%">
</p>

## What it does

- **Reads and writes mail** on any IMAP and SMTP server: conversations, rich text, attachments,
  signatures, drafts, scheduled send, contacts.
- **Keeps you organised**: filters run by the mail server ("when this, do that"), list filters next to
  search, undo for every move, drag and drop, keyboard shortcuts.
- **Feels like an app**: install it on a desktop or phone, read mail already opened when offline, and get
  push notifications with the app closed.
- **Works on phones** as well as on wide screens, in twelve languages, including Arabic right to left.
- **Several accounts and domains**: switch accounts in a click; each domain gets its own look, and
  administrators invite people to it.
- **Stores nothing it doesn't need**: the mail stays on the mail server. Imapio keeps its own users,
  sessions and the sealed mail passwords, which you can re-key while it runs.

## Use it

The [user's guide](docs/guide/README.md) covers signing in, reading, writing, organising, notifications,
phones, settings and keyboard shortcuts.

## Host it

You need a mail server (IMAP and SMTP; ManageSieve for filters; see the
[tested mail servers](docs/hosting/mail-servers.md)), a machine with Docker or Podman, and a domain with
HTTPS. The published image is `ghcr.io/imapio/webmail`, for x86 and ARM.

```sh
mkdir -p /opt/imapio && cd /opt/imapio
base=https://raw.githubusercontent.com/imapio/webmail/v0.5.0
curl -fsSLO "$base/compose.prod.yaml"
curl -fsSLO "$base/.env.prod.example"
curl -fsSLO "$base/backend/imapio.example.yaml"
```

Then fill in the settings, create the keys, and start it: the [install guide](docs/hosting/install.md)
walks through each step. The [hosting guide](docs/hosting/README.md)
also covers every setting, upgrading, keys and backups.

## Build on it

- [Contributing](CONTRIBUTING.md): how to propose a change, the checks, and the conventions.
- [Architecture](docs/architecture.md): how each part works, and the traps in it.
- [API reference](docs/api/README.md): the REST API between the backend and the frontend, with the test
  vectors both sides are held to.
- [Translating](docs/translating.md): adding or improving a language.

A Go backend speaks IMAP, SMTP and ManageSieve to the mail servers; a React and shadcn/ui frontend talks
to it over one REST API. To run it locally with Docker (no Go, Node or Postgres needed):

```sh
make up      # database, mail, backend and frontend, with hot reload
make seed    # sample folders and mail
```

Open http://localhost:8080. `make test` and `make test-integration` run the test suites;
[CONTRIBUTING.md](CONTRIBUTING.md) has the rest.

## What's next

- **AI assistants, on your own server**: an MCP server, so Claude, ChatGPT and other assistants can search,
  read and summarise your mail and draft replies, while you stay the one who sends.
- **Google and Microsoft accounts**: sign in with Google and Microsoft, including Outlook and Microsoft 365,
  and more mail servers tested.
- **Simpler setup**: one command to install, then a first-run setup in the browser.
- **A live demo** to try it without installing anything.
- **A dashboard** to manage users, domains, brands and settings in the browser instead of files.
- **The rest of Imapio**: the mail server and one sign-in across the products.

## Security

Please report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes.

## License

[GNU Affero General Public License v3.0](LICENSE). If you run a modified version as a network service, you
must make your modified source available to its users.
