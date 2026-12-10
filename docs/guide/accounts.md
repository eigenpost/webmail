# Accounts and signing in

## Sign in

1. Open your Eigenpost address.
2. Enter your **Email** and **Password**.
3. Select **Sign in**.

Eigenpost finds your mail servers from your address. If your mailbox signs in somewhere else,
the page says so and links there.

### With Google or Microsoft

If your mail is at Google (Gmail, Google Workspace) or Microsoft (Outlook.com, Microsoft 365), and your
administrator set it up, typing your address shows **Continue with Google** or **Continue with Microsoft**
instead of a password field.

1. Select it, and sign in at Google or Microsoft.
2. Allow access to your mail.

You're back in Eigenpost, signed in. There's no Eigenpost password to remember: your provider handles your password and
its second step, and filters and auto-reply are managed there too.

### With a second factor

After your password, Eigenpost asks for your second factor: a code from your authenticator app, your passkey or an
emailed code, whichever you have set up. A recovery code works in place of any of them.

If your domain requires a second factor and you have none, you set one up then.

**Start over** goes back to the sign-in page.

## Forgot your password

This works only when your provider has set it up and you have a confirmed recovery address
(see [Recovery address](#recovery-address)).

1. On the sign-in page, select **Forgot password?**.
2. Enter your email and select **Send link**.
3. Open the link in the mail sent to your recovery address.
4. Enter a **New password**, repeat it, and select **Change password**.

A link works once and expires. If it has, select **Send a new link**.

## Change your password

1. Go to **Settings** → **Security** → **Password** and select **Change**.
2. Confirm it's you when asked (your current password, an emailed code or your authenticator).
3. Enter the new password twice and select **Change password**.

You can also start from **Settings** → **Accounts** → **Change password**. Only the account
you sign in with can change its password here, and only on mail servers that allow it.

## Recovery address

A second address, outside this mailbox, for password resets and security notices.

1. Go to **Settings** → **Security** → **Recovery address** and select **Add** (or **Change**).
2. Enter the address and select **Send confirmation link**.
3. Open the link in the mail that arrives there.

Until you open it, Security shows **Waiting for confirmation**.

## Second factor

Where Eigenpost runs the mail server, **Settings** → **Security** → **Second factor** holds as many as you like:

- **Add authenticator app**: scan the QR code with the app, then enter its code.
- **Add passkey**: your phone, computer or security key confirms it's you.
- **Add email code**: a code sent to your [recovery address](#recovery-address).

An authenticator app comes with recovery codes: save them when they show, as they won't be shown again. **New codes**
replaces them all. **Remove** takes a factor away, except the last one where your domain requires one.

Mailboxes on another mail server have **Two-factor authentication** there instead.

## Two-factor authentication

### Turn it on

1. Go to **Settings** → **Security** → **Two-factor authentication** and select **Turn on**.
2. Confirm it's you with your password.
3. Scan the QR code with your authenticator app, or type the **Setup key** into it.
4. Enter the **Code from the app**.
5. Save the recovery codes now. They won't be shown again. Select **Done**.

### Recovery codes

Each recovery code signs you in once in place of an authenticator code. To replace them all,
select **New recovery codes**.

### Turn it off

Select **Turn off** and confirm it's you.

If you lose both your authenticator and your recovery codes, ask your provider's administrator.

## Phones, computers and mail apps

Where Eigenpost runs the mail server, each phone, computer or mail app gets its own password. Removing one signs out
that device alone.

### Add a device

1. Go to **Settings** → **Security** → **App passwords** and select **Add a device**.
2. Confirm it's you when asked, and choose the device. An iPhone, iPad or Mac can also have a name for its inbox,
   and mail alone or mail and calendar.
3. Finish on the device:
   - **iPhone or iPad**: scan the code with its camera, or select **Install** on the device itself. Then open
     Settings there and tap **Profile Downloaded**.
   - **Mac**: select **Install** (or **Download** elsewhere), then open **System Settings → Profiles**.
   - **Android**: enter the user name, password and servers shown in your mail app. They won't be shown again.
   - **Outlook**: add your email address there, then paste the password. Outlook can't sync calendars.

The link for an iPhone, iPad or Mac works for a few minutes; **Make a new one** replaces it.

### Create an app password yourself

Select **Create**, name it, and choose what it works with: **Mail**, **Calendar** or **Mail and calendar**. Copy the
password: it is shown once.

## Where you're signed in

**Settings** → **Security** → **Signed in** lists every browser signed in to your account and when it was last
active. **Sign out** ends one; **Sign out everywhere else** ends all but this one.

## Add another account

You can read several mailboxes in one Eigenpost.

1. Open the account menu at the bottom of the sidebar and select **Add another account…**
   (or **Settings** → **Accounts** → **Add account**).
2. Enter the **Email** and **Password**.
3. Select **Add**.

If Eigenpost can't find the servers, open **Advanced** and fill in the **Incoming server** and
**Outgoing server** (**Host**, **Port**, **Security**, **Username**).

**Continue with Google** and **Continue with Microsoft** add those accounts the same way. A Gmail account added with
an app password can move to Google sign-in: open it in **Settings → Accounts** and select **Use Google sign-in**.

## Switch accounts

- Open the account menu at the bottom of the sidebar, then **Switch account** and pick one.
- Or go to **Settings** → **Accounts** and select **Switch to**.

Each browser tab keeps its own account, so two tabs can show two mailboxes.

## When an account needs updating

If an account's password changed elsewhere, it is marked **needs update** and Eigenpost asks for
the new password. Enter it, or choose **Switch account** or **Sign out**. A Google or Microsoft account that lost
access shows **Sign in again** with its provider's button instead.

To change an added account's servers, go to **Settings** → **Accounts** → **Connection details**.

## Remove an account

**Settings** → **Accounts** → **Remove**. Its mail stays on the server.

## Sign out

Open the account menu at the bottom of the sidebar and select **Sign out**. Mail kept on the
device for offline use is removed.

## Invitations

If someone invited you to a new mailbox, open the link in their mail, choose your password,
repeat it, and select **Create mailbox**. An invitation expires after a while; ask for a new one if it has.
