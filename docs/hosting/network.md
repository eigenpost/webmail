# Network

## Behind your own proxy

The backend listens on `EIGENPOST_PUBLISH` (default `127.0.0.1:8090`). Your proxy ends HTTPS, adds HSTS
and, if you like, compresses API replies; the backend sets the page's other headers itself.
[Install](install.md#5-reverse-proxy) has a Caddy and an nginx example. What any proxy must do:

- pass the original `Host` header (each domain's own webmail address depends on it);
- pass the client's address in `X-Forwarded-For`;
- not buffer `/api/v1/accounts/<id>/events` and `/api/v1/notifications/events`, the live update
  streams, and not cut them off after a short timeout.

Then set `trustProxy` in `config/eigenpost.yaml` to the address the proxy connects from. Only there is
`X-Forwarded-For` believed; anyone else could send it. `172.16.0.0/12` covers Eigenpost's own network
(`EIGENPOST_SUBNET`), where the bundled Caddy and, with Docker, a host proxy through the published port
appear from. Get it wrong and every client shares one sign-in limit: one person guessing passwords
then slows down everyone.

## A mail server on the same machine

The machine's own name often maps to `127.0.1.1` in its `/etc/hosts`, and the container's DNS passes
that on, so the backend dials itself: sign-in fails with "Mail server not responding" and the log says
`dial tcp 127.0.1.1:993: connection refused`.

Set `EIGENPOST_LOCAL_MAIL_HOST=mail.example.com` in `.env.prod` and `eigenpost up -d`. The backend then
reaches that name through the host. The mail server must accept connections from Eigenpost's network
(`EIGENPOST_SUBNET`). It sees every Eigenpost user coming from that one address, unless you pass on the
client's address (next section).

### The mail server's discovery on the webmail's name

If the webmail's name also sends `/.well-known/` to the mail server (common when it used to be the mail server's
own name, for phones still set to it), keep `/.well-known/oauth-protected-resource*` and
`/.well-known/oauth-authorization-server` going to Eigenpost. AI assistants that sign in read those two first; sent to
the mail server, they find its sign-in instead of Eigenpost's. For Caddy:

```caddyfile
@mailserver {
	path /jmap* /.well-known/* /dav*
	not path /.well-known/oauth-protected-resource* /.well-known/oauth-authorization-server*
}
handle @mailserver {
	reverse_proxy 127.0.0.1:8080
}
```

## The client's address at the mail server

Every connection to the mail server comes from the backend, so to the server all your users are one
client, and one automatic ban locks out everyone. If the mail server speaks the PROXY protocol, Eigenpost
can name the real client on each connection, so only that client is limited or banned.

Both sides switch together: a trusted network that sends no header is refused, and a header the server
doesn't expect fails sign-in. Expect a short outage for Eigenpost; other mail apps on other networks are
unaffected.

1. Make sure `trustProxy` is right first: the header carries the address Eigenpost works out from it.
2. Set `proxyProtocol: true` on the `servers` entry (or `default`) in `config/eigenpost.yaml`. Every entry
   naming the same host must agree.
3. On the mail server, trust Eigenpost's network (`EIGENPOST_SUBNET`, default `172.30.0.0/24`) and nothing
   wider. In Stalwart that is `SystemSettings.proxyTrustedNetworks`, then a restart. In
   [Eigenpost's own mox](server.md) it is `TrustedProxies` in `mox.conf` (the webmail's addresses, for example
   `127.0.0.1/32` and `::1/128` when it connects over loopback), then a restart. mox then takes the header on IMAP,
   submission and ManageSieve, and believes `X-Forwarded-For` on CalDAV from the same addresses; delivery on
   port 25 never reads one.
4. `eigenpost up -d`. Adopting a new `EIGENPOST_SUBNET` needs `eigenpost down` first, which keeps the database.
5. Check it: a client that keeps failing sign-in shows on the mail server's ban list under its own
   address, and another client still signs in.

If only one side is on, sign-in says "Mail server not responding": after about 15 seconds with a read
timeout in the log when Eigenpost sends the header and the server doesn't expect it, and at once with
`unexpected EOF` the other way round. A `proxyproto` log line saying the server closed before
answering means a banned client, or a server that doesn't trust this network. Connections with no
browser request behind them (live updates, reconnects) send the protocol's LOCAL command instead of an
address.

## Behind Cloudflare (optional)

Eigenpost doesn't need Cloudflare. If you put it in front:

1. Make your proxy trust Cloudflare's current ranges (<https://www.cloudflare.com/ips/>) and take the
   client's address from `CF-Connecting-IP`. With the bundled Caddy, uncomment the `servers` block in
   `docker/Caddyfile` and paste the ranges there. With your own Caddy, one site can do it, refusing
   everyone else, which is what makes the header safe to believe:

   ```caddyfile
   webmail.example.com {
   	@not_cloudflare not remote_ip 173.245.48.0/20 2400:cb00::/32 # every current range
   	abort @not_cloudflare
   	reverse_proxy 127.0.0.1:8090 {
   		header_up X-Forwarded-For {http.request.header.CF-Connecting-IP}
   	}
   }
   ```

   A range Cloudflare adds later is refused until you add it.
2. Keep `trustProxy` pointing at your proxy: the backend trusts the proxy, the proxy trusts Cloudflare.
3. Use Cloudflare's "Full (strict)" TLS mode. Leave Rocket Loader, Web Analytics and other script
   injection off: the page's content security policy blocks them. Cloudflare ends HTTPS at its edge, so
   it can read what passes, passwords and mail included.
4. A rate-limiting rule on `POST` requests to `/api/v1/auth/*`, per IP, such as 20 a minute, stops
   floods before they reach the machine. Eigenpost's own `limits` still catch slow guessing.
