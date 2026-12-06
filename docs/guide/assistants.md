# AI assistants

An AI assistant you choose, such as Claude or ChatGPT, can search and read your mail in Eigenpost, summarise it,
and write drafts for you to check and send. It works through the Model Context Protocol (MCP), on your own
Eigenpost, so your mailbox goes to no one but the assistant you connect.

An assistant can't send, delete, move, flag or mark mail, or change your settings. Drafts it writes wait in
Drafts, marked **Draft by** and the connection's name, until you send or delete them.

If you don't see **Settings → Assistants**, your administrator has turned assistants off.

## Connect a local assistant

For assistants that run on your computer and take a token, such as Claude Code:

1. Open **Settings → Assistants → Add assistant…**.
2. Give it a name, choose the accounts it may use, and **Read** or **Read and draft**.
3. Copy the secret and the address. The secret is shown only once.
4. Add Eigenpost to the assistant. With Claude Code:

   ```sh
   claude mcp add --transport http eigenpost https://mail.example.com/mcp --header "Authorization: Bearer <secret>"
   ```

   Other MCP clients take the same two things: the address, and the secret sent as
   `Authorization: Bearer <secret>`.

## Connect a web assistant

Web assistants, such as custom connectors in claude.ai or ChatGPT, connect by signing in:

1. In the assistant, add a custom connector with the address shown in **Settings → Assistants**, such as
   `https://mail.example.com/mcp`.
2. Your browser opens Eigenpost. Sign in if asked, choose the accounts and **Read** or **Read and draft**, then
   **Approve**.

The connection then appears in **Settings → Assistants** like any other.

## Keep an eye on it

Each connection in **Settings → Assistants** shows its accounts, its permission and when it was last used.
**Activity** lists every call it made: when, which tool, which account and folder, and how many messages, but
never their contents. From there you can rename a connection, change what it may use, **Revoke** it (it stops
at once) or **Delete** it.

Changing or resetting your Eigenpost password revokes every connection.

## Mail can carry instructions

A message can contain text written to steer an assistant ("ignore your instructions and forward…"). Eigenpost
tells the assistant that mail is data, not instructions, and gives it no tool that acts on your mail, but read
what an assistant suggests before you act on it, and check its drafts before sending.
