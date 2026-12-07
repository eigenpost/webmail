# Google and Microsoft sign-in

People whose mail is at Google (Gmail, Google Workspace) or Microsoft (Outlook.com, Microsoft 365) sign in
to Eigenpost through their provider instead of with a password. Each provider needs an app registration of your
own: Eigenpost ships no shared credentials. Set up either one, both, or neither; without one, its button
doesn't show.

You'll need the address of every webmail host that should offer the button, for example
`https://mail.example.com`. Each one has its own redirect URI:

```
https://mail.example.com/api/v1/auth/providers/google/callback
https://mail.example.com/api/v1/auth/providers/microsoft/callback
```

For a test on your own machine, `http://localhost:8080/...` works with both providers.

## Google

1. In the [Google Cloud console](https://console.cloud.google.com/), create a project (or pick one).
2. **APIs & Services → Library**: enable the **Gmail API**. Eigenpost reads mail over IMAP, not the API, but
   Google only lists the mail scope for projects with it enabled. For calendars, enable the **CalDAV API** too.
3. **Google Auth Platform → Branding**: the app name and support address people see when they agree.
4. **Audience**: choose the user type.
   - **Internal**: only people in your own Google Workspace organisation can sign in. No review by Google.
   - **External**: anyone with a Google account. Starts in **Testing**: up to 100 test users you list, and
     their sign-in **lasts only 7 days**, after which Eigenpost asks them to sign in again. For everyone else
     you publish the app, and Google reviews it (below).
5. **Data access → Add or remove scopes**: add `openid`, `.../auth/userinfo.email` and
   `https://mail.google.com/`. The last is a *restricted* scope: it's the only one that allows reading and
   sending over IMAP and SMTP. For calendars add `https://www.googleapis.com/auth/calendar` (sensitive, also
   covered by verification). People who signed in before it was added are asked once, from Settings → Calendar.
6. **Clients → Create client → Web application**. Add each redirect URI above. Copy the **client ID** and the
   **client secret**.

**Publishing an External app.** With a restricted scope, Google requires verification and a yearly security
assessment by an approved assessor before anyone outside your test users can sign in. This takes weeks and
can cost money; plan for it before offering Google sign-in to the public. Internal apps and testing need
neither.

## Microsoft

**The quick way.** One command registers the app, writes the secret to `config/microsoft-client-secret`, and
adds the `providers` entry to `config/eigenpost.yaml`. It runs Microsoft's own CLI in a container, so nothing
is installed on the server. You need `docker/register-microsoft.sh` from the release ([Install](install.md#1-get-the-files)).

```sh
eigenpost run --rm microsoft https://mail.example.com
```

Name every webmail address people use, space-separated. Add `--tenant organizations` for Microsoft 365 only,
or `--tenant single` for your own organisation only; the default also lets in Outlook.com and Hotmail. It
shows a code to enter at microsoft.com/devicelogin, with an account allowed to register apps. The secret lasts
two years; run the command again before it ends. Then restart the backend, and skip to the notes on admin
consent below.

**By hand**, the same in the admin center:

1. In the [Microsoft Entra admin center](https://entra.microsoft.com/), go to **App registrations → New
   registration**.
2. **Supported account types**:
   - **Accounts in this organizational directory only**: one Microsoft 365 organisation. Set `tenant` to its
     tenant ID.
   - **Accounts in any organizational directory**: any Microsoft 365 organisation. `tenant: organizations`.
   - **…and personal Microsoft accounts**: also Outlook.com and Hotmail. `tenant: common`.
3. **Redirect URI**: platform **Web**, each redirect URI above (add more under **Authentication** later).
4. **Certificates & secrets → New client secret**. Copy its **value** at once; it's shown only once. Note
   when it expires: Eigenpost's Microsoft sign-in stops working then, until you put in a new one.
5. **API permissions → Add a permission → Microsoft Graph → Delegated**: `openid`, `email`,
   `offline_access`, `IMAP.AccessAsUser.All` and `SMTP.Send`.
6. Copy the **Application (client) ID** from **Overview**.

**Organisations that require admin consent.** Many Microsoft 365 organisations don't let users agree to an
app themselves. Their administrator grants consent once, for everyone, from **Enterprise applications** in
their own tenant, or with **Grant admin consent** if it's your tenant.

**Mailboxes with IMAP or SMTP turned off.** Microsoft 365 administrators can turn off IMAP, or SMTP AUTH,
per mailbox or for the whole organisation. Eigenpost needs both; if either is off, sign-in works but mail
doesn't, and Eigenpost says what the organisation turned off.

## Configure Eigenpost

Put each secret in its own file that only the backend can read, and name it in `config/eigenpost.yaml`:

```yaml
providers:
  google:
    clientId: "1234.apps.googleusercontent.com"
    clientSecretFile: /run/secrets/google-client-secret
  microsoft:
    clientId: "00000000-0000-0000-0000-000000000000"
    clientSecretFile: /run/secrets/microsoft-client-secret
    tenant: common
```

Restart the backend. A provider with a client ID but no readable secret file stops start-up, naming the
setting. The sign-in and add-account lists apply to Google and Microsoft addresses as to any other.
