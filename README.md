# Eigenpost webmail

A self-hosted webmail for the mail accounts people already have, on any IMAP server. One install serves
several domains, each with its own name, logo and colours. AI assistants can read your mail and draft
replies; you send. Free software under the AGPL. Formerly Imapio.

<p>
  <img src="docs/images/desktop-light.png" alt="The inbox with a conversation open, light theme" width="100%">
</p>

**[eigenpost.github.io](https://eigenpost.github.io)** · [Documentation](https://eigenpost.github.io/docs/) ·
[Install](https://eigenpost.github.io/docs/hosting/install/) · [User's guide](https://eigenpost.github.io/docs/guide/)

## Develop

A Go backend speaks IMAP, SMTP and ManageSieve to the mail servers; a React frontend talks to it over one REST
API. With Docker, no Go, Node or Postgres needed:

```sh
make up      # database, mail, backend and frontend, with hot reload
make seed    # sample folders and mail
```

Open http://localhost:8080. [Contributing](CONTRIBUTING.md) has the checks and conventions, and the
[architecture notes](docs/architecture.md) say how each part works.

## Security

Please report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes.

## License

[GNU Affero General Public License v3.0](LICENSE). If you run a modified version as a network service, you
must make your modified source available to its users.
