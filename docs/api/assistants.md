# Assistant connections

An assistant connection lets an AI assistant (Claude, ChatGPT or any other MCP client) read a person's mail
and, if allowed, write drafts, through [the MCP endpoint](mcp.md). Each connection is limited to chosen
accounts and to `read` or `draft`. Its secret, `imapio_ac_` followed by 43 base64url characters, is shown
once; Eigenpost keeps only its SHA-256. The prefix is a stored name, kept from before the rename so secrets
already issued still work.

The Settings routes below are session-authenticated like every Settings route. A connection secret is never
accepted on them. All answer `404 assistants_off` when the operator turned assistants off
(`assistants` in the [operator file](../hosting/configuration.md#assistants)).

## Settings routes

| Method and path | Body | Answer |
|---|---|---|
| `GET /api/v1/assistants` | | `{address, connections: [connection]}`; `address` is the `/mcp` URL at the webmail the person is using |
| `POST /api/v1/assistants` | `{name, permission, accountIds}` | `201 {connection, secret}`; the only time the secret is returned |
| `PATCH /api/v1/assistants/{id}` | any of `{name, permission, accountIds}` | `connection` |
| `POST /api/v1/assistants/{id}/revoke` | | `connection` with `revokedAt` |
| `DELETE /api/v1/assistants/{id}` | | `204` |
| `GET /api/v1/assistants/{id}/activity?before=<id>` | | `{entries: [entry], next}`, newest first, 50 a page |

`connection`: `{id, name, permission: "read"|"draft", accounts: [{id, address}], origin: "secret"|"sign_in",
createdAt, lastUsedAt, revokedAt}`. Connections are listed newest first.

`entry`: `{id, at, tool, account: {id, address}|null, folder, count, draftUid, outcome: "ok"|"refused"|"failed",
reason}`. `next` is the `id` to pass as `before` for the next page, `null` on the last. Nullable: `lastUsedAt`,
`revokedAt`; in entries `account`, `folder`, `count`, `draftUid`, `reason`. `reason` is one of the refusal
reasons in [mcp.md](mcp.md#refusal-reasons). Activity holds no subjects, addresses or mail text, and is kept 30
days by default.

Draft list rows and the open draft carry `madeBy: {connectionId, name}|null`: the connection that wrote the
draft, until a person edits it.

**Rules**: `name` is 1 to 80 characters after trimming; `permission` is `read` or `draft`; `accountIds` holds at
least one of the person's own accounts. A revoked connection can be renamed or deleted, nothing else.
Changing or resetting the Eigenpost password revokes every connection of that person. **Errors**: `400
invalid_name`, `invalid_permission`, `invalid_accounts` (with `field`); `409 revoked`; `404 not_found`;
`404 assistants_off`.

### Test vectors

1. Create `{name: "  Claude  ", permission: "read", accountIds: [A]}` → name `Claude`, secret matching
   `^imapio_ac_[A-Za-z0-9_-]{43}$`.
2. `GET` afterwards → the connection without any secret field.
3. `accountIds: [someone else's account]` → `400 invalid_accounts`.
4. Password change → every connection has `revokedAt`.

## Signing in from a web assistant

Web assistants connect by the person signing in to Eigenpost, following MCP authorization (OAuth 2.1). Eigenpost is
the authorization server for its own `/mcp`, at each webmail address the operator configured. The token it
issues is a connection secret, listed and revoked in Settings like any other (`origin: "sign_in"`).

| Route | What it does |
|---|---|
| `GET /.well-known/oauth-protected-resource` (also `.../mcp`) | `{resource: "<site>/mcp", authorization_servers: ["<site>"], bearer_methods_supported: ["header"], resource_name}` |
| `GET /.well-known/oauth-authorization-server` | Issuer `<site>`, the endpoints below, `code` with `S256` only, no client secrets, client ID metadata documents supported, `iss` in responses |
| `POST /oauth/register` | Dynamic registration: `{client_name, redirect_uris}` → `201 {client_id, …}`; 10 a minute per client address |
| `GET /oauth/authorize` | Checks the client and redirect URI, then sends the browser to the consent page `/assistants/consent?request=<id>` |
| `POST /oauth/token` | `authorization_code` with `code_verifier` and `resource` → `{access_token: "imapio_ac_…", token_type: "Bearer"}` |

`<site>` is the webmail address configured for the host the request came in on; a host with none has no
sign-in (404). Everything answers 404 when the operator turned assistants off for everyone.

- A `client_id` that is an `https` URL is fetched as the client's metadata document (no private addresses, 5
  seconds, 64 KB, cached an hour); it must name itself and list its `redirect_uris`.
- Redirect URIs are `https`, or `http` on a loopback address with any port.
- Codes are single use, last 10 minutes, and are bound to the client, redirect URI, PKCE challenge, resource and
  origin. A code used twice revokes the connection it made. Token errors are OAuth JSON: `invalid_grant`,
  `invalid_request`, `unsupported_grant_type`. Registration errors: `invalid_client_metadata`,
  `invalid_redirect_uri`, and `429 too_many_attempts` with `Retry-After`.

The consent page calls three session-authenticated routes:

| Method and path | Body | Answer |
|---|---|---|
| `GET /api/v1/oauth/requests/{id}` | | `{client: {name, uri, redirectHost}, accounts: [{id, address}]}`; `404 request_expired` |
| `POST /api/v1/oauth/requests/{id}/approve` | `{accountIds, permission}` | `{redirect}`: the client's redirect URI with `code`, `state`, `iss` |
| `POST /api/v1/oauth/requests/{id}/deny` | | `{redirect}` with `error=access_denied`, `state`, `iss` |

### Test vectors

1. `/mcp` without a token → `401` with `WWW-Authenticate: Bearer resource_metadata="<site>/.well-known/oauth-protected-resource"`.
2. Authorize without `code_challenge` → redirect with `error=invalid_request` and `iss=<site>`.
3. Authorize with an unregistered `redirect_uri` → an error page, no redirect.
4. Full flow with verifier `dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk` (challenge
   `E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM`) → a token that works on `/mcp`, and a connection with
   `origin: "sign_in"`.
5. The same code twice → the second is `invalid_grant`, and the connection is revoked.
6. A wrong verifier → `invalid_grant`.
7. A loopback client registered with `http://127.0.0.1/callback`, authorizing with
   `http://127.0.0.1:49152/callback` → accepted.
