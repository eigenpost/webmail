# Translating Eigenpost webmail

Eigenpost's interface is translated one language at a time. A language is its own files and nothing else, so
any number of languages can be worked on at once.

## The files

| Where | What |
|---|---|
| `frontend/src/i18n/locales/<code>/<area>.json` | The app. One file per area: `auth`, `shell`, `list`, `reading`, `compose`, `settings`, `notices`, `common`. |
| `backend/internal/i18n/locales/<code>.json` | Eigenpost's own emails: password reset, confirmation, invitation, acceptance. |

English (`en`) is the source. A new language copies English's file names and keys and changes only the
text. The app finds a language from its files: there is no list to edit.

Codes are language tags: `de`, `ar`, `pt-BR`, `zh-Hans`.

## The format

Flat JSON, the i18next v4 format most translation tools read:

```json
{
  "compose.send": "Senden",
  "compose.savedAt": "Gespeichert um {{time}}",
  "common.messages_one": "{{count}} Nachricht",
  "common.messages_other": "{{count}} Nachrichten"
}
```

- **Keys** start with their area's file name. Never rename or add a key: English decides the keys.
- **`{{placeholders}}`** stay exactly as written. Move them to wherever your grammar needs them.
- **Plurals** have one key per form your language uses (`_zero`, `_one`, `_two`, `_few`, `_many`, `_other`).
  Run `new Intl.PluralRules('<code>').resolvedOptions().pluralCategories` in a browser console to see which
  forms. Arabic uses all six; Chinese, Japanese and Korean use only `_other`.
- **Your language's name**, in itself: `common.language.name` in the app and `language.name` in the
  emails (for example "Deutsch" or "العربية").
- **Don't translate** Eigenpost, IMAP, SMTP, or anything inside `{{ }}`.

A phrase you haven't translated yet shows in English, so a partly done language still works.

## Checking

```sh
cd frontend && pnpm i18n:check
cd backend && go run ./cmd/i18ncheck
```

Both fail on keys English doesn't have, placeholders that don't match English, and plural forms your
language doesn't use. They list what is still missing. A language ships when nothing is missing.

## Style

- **Short and plain**, like the English. Labels are a word or two. Errors say what happened. Add no
  explanations.
- **Use your platform's words.** When in doubt, use what phones and desktop mail apps in your language say
  (Gmail, Outlook, Apple Mail).
- **Sentence case** where your language allows it. Don't use title case.

### Tone per language

| Language | Address |
|---|---|
| Arabic (`ar`) | Modern Standard Arabic. Neutral and polite. Avoid gendered verbs where a neutral form exists. |
| German (`de`) | Formal **Sie**. |
| French (`fr`) | Formal **vous**. |
| Spanish (`es`) | Informal **tú**, as Gmail and Outlook do. Neutral Latin American and European vocabulary. |
| Brazilian Portuguese (`pt-BR`) | **você**. |
| Italian (`it`) | Informal **tu**, as the major mail apps do. |
| Russian (`ru`) | Formal **вы**, lower-case. |
| Polish (`pl`) | Impersonal or infinitive forms for actions ("Wyślij"). Avoid Pan/Pani. |
| Turkish (`tr`) | Polite **siz** forms. |
| Simplified Chinese (`zh-Hans`) | Neutral. Use **您** only in sentences that address the person. |
| Japanese (`ja`) | Polite **です/ます** in sentences. Plain nouns for labels. |
| Korean (`ko`) | Polite **합니다/하세요** style in sentences. Plain nouns for labels. |

### Glossary

Use these for the app's core words so every screen agrees. If your platform's own mail app uses a
different well-known word, use that one and note it in your pull request.

| English | Meaning in Eigenpost |
|---|---|
| Inbox | the folder new mail arrives in |
| Sent | the folder of mail you sent |
| Drafts | unsent mail being written |
| Archive | moves mail out of the Inbox without deleting it (the verb and the folder) |
| Junk | the spam folder. "Spam" in the buttons "Spam" and "Not spam" |
| Trash | the deleted-mail folder. "Delete" moves mail there |
| Reply / Reply all / Forward | the usual mail actions |
| Compose / New message | writing a new email |
| Folder | a mail folder (not a file folder) |
| Account | a mailbox connected to Eigenpost |
| Settings | the settings screen |
| Sign in / Sign out | not "log in" |
| Conversation | messages grouped by reply chain |
| Mark as read / unread | |
| Flag | the star or flag on a message |

## Adding or correcting a language

1. Copy `frontend/src/i18n/locales/en/` to `locales/<code>/`, and `backend/internal/i18n/locales/en.json` to
   `<code>.json`.
2. Translate the text, keeping the keys.
3. Run both checks.
4. Open a pull request that touches only your language's files. A fluent reader reviews the wording.

To correct a phrase, change it in your language's file and run the checks.
