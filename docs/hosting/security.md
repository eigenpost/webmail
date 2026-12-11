# Protecting sign-in

Every mail server on the internet gets password guessing, mostly from botnets that change address after a few tries.
Eigenpost answers in layers; the first works on its own, the others are worth the few minutes they take.

| Layer | Stops | Set up |
|---|---|---|
| [Sign-in limits](#sign-in-limits) | Guessing one address, or from one client | Built in, on by default |
| [Human check](#human-check) | Scripted guessing at the sign-in page, from any address | A free Cloudflare widget |
| [Bans at the firewall](#bans-at-the-firewall) | Slow guessing at the mail ports and the webmail | fail2ban or CrowdSec |
| [Second factors](accounts.md#second-factors-and-app-passwords) | A guessed or stolen password alone | Each person, in Settings; on the bundled mail server a domain can require it |

## Sign-in limits

Wrong passwords are counted per address (a `+tag` doesn't make a new one) and per client address (IPv6 per /64);
past [`limits.signin`](configuration.md#limits) the answer is `429` until the window passes. A correct sign-in clears
the count. Adding a mailbox inside the webmail counts the same way.

Behind a proxy, list it in [`trustProxy`](configuration.md#trustproxy), or every visitor shares the proxy's address
and one limit.

## Human check

With a Cloudflare Turnstile widget, sign-in (webmail and admin) and "Forgot password?" need a token from Cloudflare
before the password is even looked at. Most people see nothing; Cloudflare asks for a click only when unsure.

1. In the Cloudflare dashboard, **Turnstile → Add widget**. Mode **Managed**. Hostnames: every webmail and admin host
   people sign in at, such as `webmail.example.com` and `admin.example.com`. Your domain doesn't have to be on
   Cloudflare.
2. Put the site key in the operator file:

   ```yaml
   turnstile:
     siteKey: 0x4AAAAAAA...
   ```

3. Put the secret key in `.env.prod` as `EIGENPOST_TURNSTILE_SECRET`, and restart the backend.

To turn it off, remove both and restart. One without the other stops the backend at start, so a half-done setup
can't go unnoticed.

**Adding a domain later:** add its webmail host to the widget's hostnames first. A host missing there can't load the
check, and sign-in on it waits forever.

If Cloudflare can't be reached, sign-in carries on without the check (the limits and bans still apply) and the
backend logs a warning. A refused token always fails.

## Bans at the firewall

The limits above slow a guesser down; a ban stops the address at the firewall, for every port, for days. Both tools
below read the logs, so first send them to the system journal with a tag. In the compose file:

```yaml
services:
  backend:
    logging:
      driver: journald
      options: {tag: eigenpost-webmail}
```

With [Eigenpost's own mail server](server.md), do the same for its `mox` service with the tag `eigenpost-mox`.

The webmail logs each wrong password as `auth: sign-in failed` with the client's address (`clientIP`); the mail
server logs `login attempt` with a `result` and `remoteip`. With the
[client's address at the mail server](network.md#the-clients-address-at-the-mail-server) set up, `remoteip` is the
guesser's own address even when the guess came through the webmail, so the mail server's ban catches them, not the
webmail.

Botnets pace themselves, a few tries per address per hour, so count over a day, not minutes. Five failures a day
leaves room for a person who mistypes and a phone with an old password; that phone gets banned too until its password
is fixed.

### fail2ban

`/etc/fail2ban/filter.d/eigenpost-webmail.conf`:

```ini
[Definition]
failregex = \bauth: sign-in failed\b.*\bclientIP"?[=:]"?<HOST>(?:[\s",}]|$)
```

`/etc/fail2ban/filter.d/eigenpost-mox.conf`:

```ini
[Definition]
failregex = ^.*\bm="login attempt" .*\bresult=(?:baduser|badpassword|badcreds|badchanbind|badprotocol|logindisabled) remoteip=<HOST>(?:\s|$)
```

`/etc/fail2ban/jail.d/eigenpost.conf`:

```ini
[DEFAULT]
backend = systemd
banaction = %(banaction_allports)s
maxretry = 5
findtime = 1d
bantime = 1w
bantime.increment = true
bantime.maxtime = 12w
# Never your own addresses, or the containers' network.
ignoreip = 127.0.0.0/8 ::1 172.16.0.0/12 203.0.113.10

[eigenpost-webmail]
enabled = true
filter = eigenpost-webmail
journalmatch = SYSLOG_IDENTIFIER=eigenpost-webmail

[eigenpost-mox]
enabled = true
filter = eigenpost-mox
journalmatch = SYSLOG_IDENTIFIER=eigenpost-mox
```

`fail2ban-client status eigenpost-mox` lists the bans; `fail2ban-client set eigenpost-mox unbanip 198.51.100.7` lifts
one.

### CrowdSec

CrowdSec bans the same way, and also blocks addresses other CrowdSec users have seen attacking, before they try. Read
the two journal tags as an acquisition (`source: journalctl`, `journalctl_filter: [SYSLOG_IDENTIFIER=eigenpost-mox]`
and the same for `eigenpost-webmail`), parse the two lines above into `source_ip`, and use a leaky bucket with a slow
leak (capacity 5, one leak every two hours) so paced guessing still fills it. Whitelist your own addresses there
too. fail2ban and CrowdSec can run side by side.

## Watching

With Eigenpost's own mail server, the admin app's **Sign-ins** page lists recent attempts per account. Attempts from
`127.0.0.1` or the containers' network are the webmail itself, signing in for its users: keep those addresses out of
every ban (`ignoreip`, the CrowdSec whitelist). The webmail's own limits apply to the real visitor behind them.
