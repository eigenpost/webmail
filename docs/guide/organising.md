# Organising mail

## Actions on a message

From an open message's bar, a row's right-click menu, or the keys in brackets:

- **Archive** (**E**): moves it to Archive. In Archive, **Unarchive** moves it back to Inbox.
- **Delete** (**#**): moves it to Trash. In Trash, **Restore** moves it back.
- **Report spam** (**!**): moves it to Spam. In Spam, **Not spam** moves it back to Inbox.
- **Move to**: pick a folder.
- **Copy to**: puts a copy in another folder.
- **Mark as read** / **Mark as unread** (**U**).
- **Flag** / **Unflag**.

If your account has no Archive, Trash or Spam folder yet, Eigenpost makes one the first time you
use it.

After you archive or delete the open message, the next one opens. Change that in
**Settings** → **Reading** → **After archive or delete**.

**Mark as unread** on the open message closes it, for reading later.

## Several messages at once

1. Select the sender's picture on each row; it turns into a tick box (or press **X** on the row).
   Shift-click, or **Shift** + ↑/↓, ticks a range.
2. Use the bar that replaces the list's title: **Archive**, **Delete**, **Mark as read**,
   **Move to**, and more.

The box at the top selects every message shown. Right-clicking a ticked row offers the same
actions.

Deleting more than 20 messages asks first. Change that in **Settings** → **Actions** →
**Confirm before deleting**.

## Drag and drop

Drag messages onto a folder in the sidebar:

- onto **Trash**: deletes them;
- onto **Spam**: reports them as spam;
- onto **Archive**: archives them;
- onto any other folder: moves them there.

On a wide screen, drag a message onto the reading area to open it as a tile beside the others.

## Undo

After a move, delete or **Mark all as read**, a message appears at the bottom with **Undo**.
Select it, or press **Z**. It stays for 5 seconds; change that in **Settings** → **Actions** →
**Undo time**.

A few servers can't undo; the message then says **Can't undo on this server**.

## Delete for good

- In Trash, **Delete forever…** removes a message permanently. This can't be undone.
- **Empty Trash…** and **Empty Spam…**, beside the folder's title, remove everything in them.
- **Delete all…** in a folder's menu moves everything in it to Trash.

Mail that arrives while one of these runs is kept.

## Mark all as read

Select **Mark all as read** beside the folder's title (shown while there's unread mail), or in
the folder's menu. Mail that arrives afterwards stays unread.

## Folders

Each folder in the sidebar has a menu (right-click it, or its **⋯** button):

- **Mark all as read**
- **New subfolder…**
- **Rename…**
- **Move up**, **Move down**: or drag your folders into the order you like.
- **Hide from folder list** / **Show in folder list**
- **Empty**, **Delete all…**
- **Delete folder…**: its messages are deleted too. This can't be undone.
- **Open in new tab**

**Settings** → **Folders** lists every folder of an account, with **New folder…**, rename,
delete, and a **Subscribed** switch for each. Inbox, Sent, Drafts, Trash, Spam and Archive
can't be renamed or deleted.

## Filters

Filters are rules your mail server runs on new mail, so they work with Eigenpost closed.

1. Go to **Settings** → **Filters**, pick the **Account**, and select **New filter**.
2. Give it a **Name**.
3. Choose **Match**: **All conditions** or **Any condition**.
4. Add **Conditions**: **From**, **To or Cc**, **Subject** or **Mailing list**, then
   **contains**, **doesn't contain** or **is**, and a value.
5. Add **Actions**: **Move to folder**, **Mark as read**, **Flag**, **Delete**,
   **Forward a copy**, or **Stop applying later rules** (last).
6. Save.

Each filter reads as a sentence, such as *When From contains "bob@example.com", move to Work*.
Its switch turns it off and on. Filters run top to bottom; use **Move up** and **Move down**
(or drag them) to reorder. **Edit** and **Delete…** are in its menu.

To make one from a message, choose **Filter mail like this** in its **More** menu. The sender
is filled in.

If your server has filter scripts made elsewhere, they're under **Other filter scripts**: you
can **View** them, **Make active**, or delete them. If one of those is active, Eigenpost's filters
aren't running; select **Use Eigenpost's filters** to switch back.

## Auto-reply

An automatic answer to new mail while you're away, sent by your mail server.

1. Go to **Settings** → **Auto-reply**, pick the **Account**, and turn **Auto-reply** on.
2. Fill in **Subject** and **Message**.
3. Optionally set a **First day** and **Last day**.
4. Choose how often each sender gets it: **Reply to each sender once every** N **days**.
5. Save.

While it's on, the mail screen shows **Auto-reply on**, with **Settings** and **Dismiss**.

Filters and auto-reply need a mail server that offers them; otherwise the section says so.
