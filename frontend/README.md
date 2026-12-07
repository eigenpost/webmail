# Eigenpost frontend

Mailbox-viewing UI for User Story 1 (live folder/message viewing), compose-and-send
UI for User Story 2, and Sieve filter management UI for User Story 3, consuming the
Go backend's REST API documented in
[`docs/api/`](../docs/api/README.md) —
that documentation is the source of truth for every endpoint this app calls
(`src/lib/api.ts`), including the send-endpoint amendment `sendMessage` wraps and the
Sieve Amendment `listScripts`/`getScript`/`putScript`/`deleteScript`/`activateScript` wrap.

Real mailbox login, multi-account management, credential recovery, two-factor
authentication, and administrator recovery are implemented against
[`docs/api/accounts.md`](../docs/api/accounts.md), which covers the auth/account/2FA/admin
endpoints `src/lib/api.ts` wraps.

Set `VITE_API_BASE_URL` (see `.env.development`) to the backend's base URL; defaults to
`http://localhost:8080` for local development against `cmd/server` (`make up` in the repository
root starts a backend and a test mail server; see the root README).

## React + TypeScript + Vite

This template provides a minimal setup to get React working in Vite with HMR and some Oxlint rules.

Currently, two official plugins are available:

- [@vitejs/plugin-react](https://github.com/vitejs/vite-plugin-react/blob/main/packages/plugin-react) uses [Oxc](https://oxc.rs)
- [@vitejs/plugin-react-swc](https://github.com/vitejs/vite-plugin-react/blob/main/packages/plugin-react-swc) uses [SWC](https://swc.rs/)

## React Compiler

The React Compiler is not enabled on this template because of its impact on dev & build performances. To add it, see [this documentation](https://react.dev/learn/react-compiler/installation).

## Expanding the Oxlint configuration

If you are developing a production application, we recommend enabling type-aware lint rules by installing `oxlint-tsgolint` and editing `.oxlintrc.json`:

```json
{
  "$schema": "./node_modules/oxlint/configuration_schema.json",
  "plugins": ["react", "typescript", "oxc"],
  "options": {
    "typeAware": true
  },
  "rules": {
    "react/rules-of-hooks": "error",
    "react/only-export-components": ["warn", { "allowConstantExport": true }]
  }
}
```

See the [Oxlint rules documentation](https://oxc.rs/docs/guide/usage/linter/rules) for the full list of rules and categories.
