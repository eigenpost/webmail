package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/imapio/webmail/backend/internal/imap"
)

// docOf parses a JSON object as a Preferences document for comparisons.
func docOf(t *testing.T, s string) Preferences {
	t.Helper()
	var p Preferences
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("docOf(%s): %v", s, err)
	}
	if p == nil {
		p = Preferences{}
	}
	return p
}

func encoded(t *testing.T, p Preferences) string {
	t.Helper()
	b, err := EncodePreferences(p)
	if err != nil {
		t.Fatalf("EncodePreferences: %v", err)
	}
	return string(b)
}

// wantFieldError checks err is an *InvalidPreferenceError naming field
// (empty for whole-body or whole-document errors).
func wantFieldError(t *testing.T, err error, field string) {
	t.Helper()
	if !errors.Is(err, ErrInvalidPreferences) {
		t.Fatalf("err = %v, want one wrapping ErrInvalidPreferences", err)
	}
	var ipe *InvalidPreferenceError
	if !errors.As(err, &ipe) {
		t.Fatalf("err = %T %v, want *InvalidPreferenceError", err, err)
	}
	if ipe.Field != field {
		t.Fatalf("field = %q, want %q (err %v)", ipe.Field, field, err)
	}
}

// bigUnknown is a body whose one unknown field makes the document exactly
// size bytes on its own: {"n":"xxx…"} is 8 bytes plus the string.
func bigUnknown(size int) string {
	return `{"n":"` + strings.Repeat("x", size-8) + `"}`
}

// preferenceVectors are docs/api/preferences.md#test-vectors-preferences (all but
// the 8 KiB request body one, which is the handler's), plus edge cases.
var preferenceVectors = []struct {
	name   string
	stored string // document before; "" means {}
	body   string
	want   string // merged document; "" when an error is expected
	field  string // field the error names (when want is "")
}{
	{name: "set theme", body: `{"theme":"dark"}`, want: `{"theme":"dark"}`},
	{name: "add clock keeps theme", stored: `{"theme":"dark"}`, body: `{"clock":"24h"}`, want: `{"theme":"dark","clock":"24h"}`},
	{name: "null removes", stored: `{"theme":"dark","clock":"24h"}`, body: `{"theme":null}`, want: `{"clock":"24h"}`},
	{name: "bad theme", body: `{"theme":"blue"}`, field: "theme"},
	{name: "bad density", body: `{"density":"cozy"}`, field: "density"},
	{name: "sidebar below", body: `{"sidebarWidth":191}`, field: "sidebarWidth"},
	{name: "sidebar above", body: `{"sidebarWidth":321}`, field: "sidebarWidth"},
	{name: "list lowest", body: `{"listWidth":288}`, want: `{"listWidth":288}`},
	{name: "list highest", body: `{"listWidth":640}`, want: `{"listWidth":640}`},
	{name: "list fraction", body: `{"listWidth":400.5}`, field: "listWidth"},
	{name: "unknown kept", stored: `{"theme":"dark"}`, body: `{"future":{"x":1}}`, want: `{"theme":"dark","future":{"x":1}}`},
	{name: "array body", body: `[]`, field: ""},
	{name: "string body", body: `"x"`, field: ""},
	{name: "document over 4096", body: bigUnknown(MaxPreferencesBytes + 1), field: ""},
	{name: "text size and pictures", body: `{"textSize":"large","senderPictures":false}`, want: `{"textSize":"large","senderPictures":false}`},
	{name: "bad text size", body: `{"textSize":"huge"}`, field: "textSize"},
	{name: "boolean as string", body: `{"previewLine":"no"}`, field: "previewLine"},
	{name: "bad undo seconds", body: `{"undoSeconds":7}`, field: "undoSeconds"},
	{name: "swipes", body: `{"swipeLeft":"delete","swipeRight":"none"}`, want: `{"swipeLeft":"delete","swipeRight":"none"}`},
	{name: "bad confirm delete", body: `{"confirmDelete":"sometimes"}`, field: "confirmDelete"},
	{name: "mark read seconds lowest", body: `{"markReadSeconds":1}`, want: `{"markReadSeconds":1}`},
	{name: "mark read seconds highest", body: `{"markReadSeconds":60}`, want: `{"markReadSeconds":60}`},
	{name: "mark read seconds below", body: `{"markReadSeconds":0}`, field: "markReadSeconds"},
	{name: "mark read seconds above", body: `{"markReadSeconds":61}`, field: "markReadSeconds"},
	{name: "mark read seconds fraction", body: `{"markReadSeconds":1.5}`, field: "markReadSeconds"},
	{name: "compose format", body: `{"composeFormat":"plain"}`, want: `{"composeFormat":"plain"}`},
	{name: "bad compose format", body: `{"composeFormat":"html"}`, field: "composeFormat"},
	{name: "conversations", body: `{"conversations":false}`, want: `{"conversations":false}`},
	{name: "bad conversations", body: `{"conversations":"yes"}`, field: "conversations"},

	// Edge cases beyond the contract table.
	{name: "document exactly 4096", body: bigUnknown(MaxPreferencesBytes), want: bigUnknown(MaxPreferencesBytes)},
	{name: "merge pushes over 4096", stored: `{"theme":"dark"}`, body: bigUnknown(MaxPreferencesBytes), field: ""},
	{name: "null body", body: `null`, field: ""},
	{name: "empty body", body: ``, field: ""},
	{name: "every known field", body: `{"theme":"system","density":"compact","clock":"12h","sidebarWidth":192,"listWidth":384}`,
		want: `{"theme":"system","density":"compact","clock":"12h","sidebarWidth":192,"listWidth":384}`},
	{name: "sidebar bounds", body: `{"sidebarWidth":320}`, want: `{"sidebarWidth":320}`},
	{name: "whole number written with a fraction", body: `{"listWidth":400.0}`, want: `{"listWidth":400}`},
	{name: "list below", body: `{"listWidth":287}`, field: "listWidth"},
	{name: "list above", body: `{"listWidth":641}`, field: "listWidth"},
	{name: "width as string", body: `{"sidebarWidth":"200"}`, field: "sidebarWidth"},
	{name: "theme as number", body: `{"theme":1}`, field: "theme"},
	{name: "clock bad", body: `{"clock":"25h"}`, field: "clock"},
	{name: "null on missing field", stored: `{"theme":"dark"}`, body: `{"clock":null}`, want: `{"theme":"dark"}`},
	{name: "null removes unknown", stored: `{"future":1}`, body: `{"future":null}`, want: `{}`},
	{name: "unknown replaced", stored: `{"future":{"x":1}}`, body: `{"future":[1, 2]}`, want: `{"future":[1,2]}`},
	{name: "every 020 option", body: `{"textSize":"small","senderPictures":true,"previewLine":false,"readingPane":"off","contrast":"high","reduceMotion":"always","markRead":"delay","afterMove":"previous","remoteImages":"always","recipientsExpanded":true,"plainTextFont":"monospace","startFolder":"last","unreadCounts":false,"confirmDelete":"never","undoSeconds":20,"swipeLeft":"flag","swipeRight":"archive","shortcuts":false}`,
		want: `{"textSize":"small","senderPictures":true,"previewLine":false,"readingPane":"off","contrast":"high","reduceMotion":"always","markRead":"delay","afterMove":"previous","remoteImages":"always","recipientsExpanded":true,"plainTextFont":"monospace","startFolder":"last","unreadCounts":false,"confirmDelete":"never","undoSeconds":20,"swipeLeft":"flag","swipeRight":"archive","shortcuts":false}`},
	{name: "undo seconds written with a fraction", body: `{"undoSeconds":10.0}`, want: `{"undoSeconds":10}`},
	{name: "undo seconds 5", body: `{"undoSeconds":5}`, want: `{"undoSeconds":5}`},
	{name: "undo seconds fraction", body: `{"undoSeconds":5.5}`, field: "undoSeconds"},
	{name: "undo seconds as string", body: `{"undoSeconds":"10"}`, field: "undoSeconds"},
	{name: "undo seconds huge", body: `{"undoSeconds":1e400}`, field: "undoSeconds"},
	{name: "boolean as number", body: `{"shortcuts":1}`, field: "shortcuts"},
	{name: "boolean as quoted true", body: `{"unreadCounts":"true"}`, field: "unreadCounts"},
	{name: "boolean as object", body: `{"recipientsExpanded":{}}`, field: "recipientsExpanded"},
	{name: "bad reading pane", body: `{"readingPane":"bottom"}`, field: "readingPane"},
	{name: "bad contrast", body: `{"contrast":"low"}`, field: "contrast"},
	{name: "bad reduce motion", body: `{"reduceMotion":"never"}`, field: "reduceMotion"},
	{name: "bad mark read", body: `{"markRead":"later"}`, field: "markRead"},
	{name: "bad after move", body: `{"afterMove":"first"}`, field: "afterMove"},
	{name: "bad remote images", body: `{"remoteImages":"never"}`, field: "remoteImages"},
	{name: "bad plain text font", body: `{"plainTextFont":"serif"}`, field: "plainTextFont"},
	{name: "bad start folder", body: `{"startFolder":"sent"}`, field: "startFolder"},
	{name: "bad swipe left", body: `{"swipeLeft":"spam"}`, field: "swipeLeft"},
	{name: "bad swipe right", body: `{"swipeRight":true}`, field: "swipeRight"},
	{name: "unknown with html kept unescaped", body: `{"note":"<b>&</b>"}`, want: `{"note":"<b>&</b>"}`},

	// New-mail notifications.
	{name: "notification switches", body: `{"notifications":true,"notifySound":false,"notifySystem":false,"notifyBanner":true}`,
		want: `{"notifications":true,"notifySound":false,"notifySystem":false,"notifyBanner":true}`},
	{name: "notify system as string", body: `{"notifySystem":"true"}`, field: "notifySystem"},
	{name: "notify system as number", body: `{"notifySystem":1}`, field: "notifySystem"},
	{name: "notify banner as string", body: `{"notifyBanner":"on"}`, field: "notifyBanner"},
	{name: "notify banner as object", body: `{"notifyBanner":{}}`, field: "notifyBanner"},
	{name: "notify detail full", body: `{"notifyDetail":"full"}`, want: `{"notifyDetail":"full"}`},
	{name: "notify detail sender", body: `{"notifyDetail":"sender"}`, want: `{"notifyDetail":"sender"}`},
	{name: "notify detail none", body: `{"notifyDetail":"none"}`, want: `{"notifyDetail":"none"}`},
	{name: "bad notify detail", body: `{"notifyDetail":"subject"}`, field: "notifyDetail"},
	{name: "notify detail wrong case", body: `{"notifyDetail":"Full"}`, field: "notifyDetail"},
	{name: "notify detail as boolean", body: `{"notifyDetail":true}`, field: "notifyDetail"},
	{name: "notify folders", body: `{"notifyFolders:a1":["INBOX","Work"]}`, want: `{"notifyFolders:a1":["INBOX","Work"]}`},
	{name: "notify folders none", body: `{"notifyFolders:a1":[]}`, want: `{"notifyFolders:a1":[]}`},
	{name: "notify folders 100 names", body: `{"notifyFolders:a1":` + nameList(100, 1) + `}`, want: `{"notifyFolders:a1":` + nameList(100, 1) + `}`},
	{name: "notify folders 101 names", body: `{"notifyFolders:a1":` + nameList(101, 1) + `}`, field: "notifyFolders:a1"},
	{name: "notify folders repeated", body: `{"notifyFolders:a1":["INBOX","Work","INBOX"]}`, field: "notifyFolders:a1"},
	{name: "notify folders empty name", body: `{"notifyFolders:a1":[""]}`, field: "notifyFolders:a1"},
	{name: "notify folders 1000 characters", body: `{"notifyFolders:a1":["` + strings.Repeat("é", 1000) + `"]}`,
		want: `{"notifyFolders:a1":["` + strings.Repeat("é", 1000) + `"]}`},
	{name: "notify folders 1001 characters", body: `{"notifyFolders:a1":["` + strings.Repeat("x", 1001) + `"]}`, field: "notifyFolders:a1"},
	{name: "notify folders not a list", body: `{"notifyFolders:a1":"INBOX"}`, field: "notifyFolders:a1"},
	{name: "notify folders a number in the list", body: `{"notifyFolders:a1":["INBOX",1]}`, field: "notifyFolders:a1"},
	{name: "notify folders null clears", stored: `{"notifyFolders:a1":["Work"],"notifyFolders:a2":[]}`, body: `{"notifyFolders:a1":null}`,
		want: `{"notifyFolders:a2":[]}`},
	{name: "notify folders per account", stored: `{"notifyFolders:a1":["Work"]}`, body: `{"notifyFolders:a2":["INBOX"]}`,
		want: `{"notifyFolders:a1":["Work"],"notifyFolders:a2":["INBOX"]}`},
	{name: "notify folders without an account is any field", body: `{"notifyFolders:":"anything"}`, want: `{"notifyFolders:":"anything"}`},
	// Language: any code is kept as sent, since a newer app may ship one this
	// server lacks; 35 characters is the longest tag every program must hold.
	{name: "language", body: `{"language":"de"}`, want: `{"language":"de"}`},
	{name: "language not shipped kept", body: `{"language":"xx"}`, want: `{"language":"xx"}`},
	{name: "language 35 characters", body: `{"language":"` + strings.Repeat("a", 35) + `"}`, want: `{"language":"` + strings.Repeat("a", 35) + `"}`},
	{name: "language counted in characters", body: `{"language":"` + strings.Repeat("é", 35) + `"}`, want: `{"language":"` + strings.Repeat("é", 35) + `"}`},
	{name: "language empty", body: `{"language":""}`, want: `{"language":""}`},
	{name: "language 36 characters", body: `{"language":"` + strings.Repeat("a", 36) + `"}`, field: "language"},
	{name: "language as number", body: `{"language":1}`, field: "language"},
	{name: "language as list", body: `{"language":["de"]}`, field: "language"},
	{name: "language null removes", stored: `{"language":"de","theme":"dark"}`, body: `{"language":null}`, want: `{"theme":"dark"}`},

	// Calendar.
	{name: "calendar week start", body: `{"calendarWeekStart":"saturday"}`, want: `{"calendarWeekStart":"saturday"}`},
	{name: "bad calendar week start", body: `{"calendarWeekStart":"friday"}`, field: "calendarWeekStart"},
	{name: "calendar reminder none", body: `{"calendarReminder":-1}`, want: `{"calendarReminder":-1}`},
	{name: "calendar reminder highest", body: `{"calendarReminder":40320}`, want: `{"calendarReminder":40320}`},
	{name: "calendar reminder below", body: `{"calendarReminder":-2}`, field: "calendarReminder"},
	{name: "calendar reminder above", body: `{"calendarReminder":40321}`, field: "calendarReminder"},
	{name: "calendar event minutes bounds", body: `{"calendarEventMinutes":5}`, want: `{"calendarEventMinutes":5}`},
	{name: "calendar event minutes below", body: `{"calendarEventMinutes":4}`, field: "calendarEventMinutes"},
	{name: "calendar event minutes above", body: `{"calendarEventMinutes":1441}`, field: "calendarEventMinutes"},
	{name: "calendar reminders", body: `{"calendarReminders":false}`, want: `{"calendarReminders":false}`},
	{name: "calendar reminders as string", body: `{"calendarReminders":"false"}`, field: "calendarReminders"},
	{name: "calendar default", body: `{"calendarDefault:a1":"x"}`, want: `{"calendarDefault:a1":"x"}`},
	{name: "calendar default 201 characters", body: `{"calendarDefault:a1":"` + strings.Repeat("x", 201) + `"}`, field: "calendarDefault:a1"},
	{name: "calendar hidden", body: `{"calendarHidden:a1":["x","y"]}`, want: `{"calendarHidden:a1":["x","y"]}`},
	{name: "calendar hidden not a list", body: `{"calendarHidden:a1":"x"}`, field: "calendarHidden:a1"},
	{name: "calendar hidden 101", body: `{"calendarHidden:a1":` + nameList(101, 1) + `}`, field: "calendarHidden:a1"},
	{name: "calendar hidden 201 characters", body: `{"calendarHidden:a1":["` + strings.Repeat("x", 201) + `"]}`, field: "calendarHidden:a1"},
	{name: "calendar hidden null in the list", body: `{"calendarHidden:a1":["x",null]}`, field: "calendarHidden:a1"},

	// notifyStyle was replaced by notifySystem and notifyBanner: it is an
	// unknown field now, kept as sent like any other, and null removes it.
	{name: "old notify style kept as sent", body: `{"notifyStyle":"badge"}`, want: `{"notifyStyle":"badge"}`},
	{name: "old notify style not checked", body: `{"notifyStyle":42}`, want: `{"notifyStyle":42}`},
	{name: "old notify style removed by null", stored: `{"notifyStyle":"both","notifySystem":true}`, body: `{"notifyStyle":null}`,
		want: `{"notifySystem":true}`},
}

// nameList is a JSON array of n distinct folder names of at least length
// characters.
func nameList(n, length int) string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%q", fmt.Sprintf("%0*d", length, i))
	}
	return "[" + strings.Join(names, ",") + "]"
}

func TestMergePreferences_Vectors(t *testing.T) {
	for _, v := range preferenceVectors {
		t.Run(v.name, func(t *testing.T) {
			stored := docOf(t, "{}")
			if v.stored != "" {
				stored = docOf(t, v.stored)
			}
			before := encoded(t, stored)

			patch, err := ParsePreferencesPatch([]byte(v.body))
			if err == nil {
				var merged Preferences
				merged, err = MergePreferences(stored, patch)
				if err == nil {
					if v.want == "" {
						t.Fatalf("merged = %s, want an error naming %q", encoded(t, merged), v.field)
					}
					if got, want := encoded(t, merged), encoded(t, docOf(t, v.want)); got != want {
						t.Fatalf("merged = %s, want %s", got, want)
					}
				}
			}
			if v.want == "" {
				wantFieldError(t, err, v.field)
			} else if err != nil {
				t.Fatalf("err = %v, want %s", err, v.want)
			}
			if after := encoded(t, stored); after != before {
				t.Fatalf("stored document changed from %s to %s", before, after)
			}
		})
	}
}

func TestEncodePreferences_SizeIsCompactEncoding(t *testing.T) {
	doc := docOf(t, `{ "theme" : "dark" }`)
	if got := encoded(t, doc); got != `{"theme":"dark"}` {
		t.Fatalf("encoded = %s", got)
	}
	if got := encoded(t, nil); got != `{}` {
		t.Fatalf("nil encoded = %s, want {}", got)
	}
}

// checkPreferencesStore is the Store contract for user_preferences (spec
// 020). It runs against the in-memory fake here and against PostgresStore
// in integration_test.go. suffix keeps users unique across runs on a
// database that keeps rows.
func checkPreferencesStore(t *testing.T, store Store, suffix string) {
	t.Helper()
	ctx := context.Background()

	newUser := func(name string) User {
		t.Helper()
		u, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost:            "imap.example.com",
			IMAPPort:            993,
			IMAPTLSMode:         imap.TLSModeTLS,
			IMAPUsername:        name + "-prefs-" + suffix,
			IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
		}
		return u
	}
	get := func(u User) string {
		t.Helper()
		doc, _, err := store.GetPreferences(ctx, u.ID)
		if err != nil {
			t.Fatalf("GetPreferences: %v", err)
		}
		return encoded(t, doc)
	}
	patch := func(u User, body string) (string, error) {
		t.Helper()
		p, err := ParsePreferencesPatch([]byte(body))
		if err != nil {
			t.Fatalf("ParsePreferencesPatch(%s): %v", body, err)
		}
		doc, updated, err := store.PatchPreferences(ctx, u.ID, p)
		if err != nil {
			return "", err
		}
		if updated == nil || updated.IsZero() {
			t.Fatalf("PatchPreferences(%s): no updatedAt", body)
		}
		got := encoded(t, doc)
		if after := get(u); after != got {
			t.Fatalf("PatchPreferences(%s) returned %s but GetPreferences has %s", body, got, after)
		}
		return got, nil
	}
	mustPatch := func(u User, body, want string) {
		t.Helper()
		got, err := patch(u, body)
		if err != nil {
			t.Fatalf("PatchPreferences(%s): %v", body, err)
		}
		if w := encoded(t, docOf(t, want)); got != w {
			t.Fatalf("PatchPreferences(%s) = %s, want %s", body, got, w)
		}
	}

	alice := newUser("alice")
	bob := newUser("bob")

	// Nothing saved: empty document, no time.
	doc, updated, err := store.GetPreferences(ctx, alice.ID)
	if err != nil {
		t.Fatalf("GetPreferences: %v", err)
	}
	if doc == nil || len(doc) != 0 || updated != nil {
		t.Fatalf("new user's preferences = %#v, %v; want an empty, non-nil document and nil time", doc, updated)
	}

	// An empty patch writes nothing.
	empty, updated, err := store.PatchPreferences(ctx, alice.ID, map[string]json.RawMessage{})
	if err != nil || len(empty) != 0 || updated != nil {
		t.Fatalf("empty patch = %#v, %v, %v; want an empty document, nil time, no error", empty, updated, err)
	}

	// The contract's chain of vectors.
	mustPatch(alice, `{"theme":"dark"}`, `{"theme":"dark"}`)
	mustPatch(alice, `{"clock":"24h"}`, `{"theme":"dark","clock":"24h"}`)
	mustPatch(alice, `{"theme":null}`, `{"clock":"24h"}`)
	mustPatch(alice, `{"theme":"dark"}`, `{"theme":"dark","clock":"24h"}`)
	mustPatch(alice, `{"future":{"x":1}}`, `{"theme":"dark","clock":"24h","future":{"x":1}}`)
	mustPatch(alice, `{"listWidth":288}`, `{"theme":"dark","clock":"24h","future":{"x":1},"listWidth":288}`)
	mustPatch(alice, `{"listWidth":640}`, `{"theme":"dark","clock":"24h","future":{"x":1},"listWidth":640}`)

	// Refused patches change nothing, even when another field is valid.
	before := get(alice)
	for _, c := range []struct{ body, field string }{
		{`{"theme":"blue","density":"compact"}`, "theme"},
		{`{"density":"cozy"}`, "density"},
		{`{"sidebarWidth":191}`, "sidebarWidth"},
		{`{"sidebarWidth":321}`, "sidebarWidth"},
		{`{"listWidth":400.5}`, "listWidth"},
		{bigUnknown(MaxPreferencesBytes), ""},
	} {
		if _, err := patch(alice, c.body); err == nil {
			t.Fatalf("PatchPreferences(%.40s…) succeeded, want an error naming %q", c.body, c.field)
		} else {
			wantFieldError(t, err, c.field)
		}
		if after := get(alice); after != before {
			t.Fatalf("refused patch changed the document from %s to %s", before, after)
		}
	}

	// A refused first patch leaves a new user with nothing saved.
	if _, err := patch(bob, `{"theme":"blue"}`); err == nil {
		t.Fatal("bob's invalid patch succeeded")
	}
	if _, updated, err := store.GetPreferences(ctx, bob.ID); err != nil || updated != nil {
		t.Fatalf("after a refused first patch: updatedAt %v, err %v; want nil, nil", updated, err)
	}

	// Users are separate in both directions.
	if got := get(bob); got != `{}` {
		t.Fatalf("bob sees %s", got)
	}
	mustPatch(bob, `{"theme":"light"}`, `{"theme":"light"}`)
	if got := get(alice); got != before {
		t.Fatalf("bob's patch changed alice's document to %s", got)
	}

	// Two patches to different fields at once both survive.
	carol := newUser("carol")
	fields := []string{
		`{"theme":"dark"}`, `{"density":"compact"}`, `{"clock":"12h"}`,
		`{"sidebarWidth":200}`, `{"listWidth":300}`, `{"future":true}`,
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(fields))
	for _, body := range fields {
		wg.Add(1)
		go func(body string) {
			defer wg.Done()
			p, err := ParsePreferencesPatch([]byte(body))
			if err == nil {
				_, _, err = store.PatchPreferences(ctx, carol.ID, p)
			}
			errs <- err
		}(body)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PatchPreferences: %v", err)
		}
	}
	want := encoded(t, docOf(t, `{"theme":"dark","density":"compact","clock":"12h","sidebarWidth":200,"listWidth":300,"future":true}`))
	if got := get(carol); got != want {
		t.Fatalf("after concurrent patches = %s, want %s", got, want)
	}

	// A User that doesn't exist.
	_, _, err = store.PatchPreferences(ctx, "00000000-0000-0000-0000-000000000000", map[string]json.RawMessage{"theme": json.RawMessage(`"dark"`)})
	if !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("patch for an unknown user: err = %v, want ErrUserNotFound", err)
	}
}

func TestFakeStore_Preferences(t *testing.T) {
	checkPreferencesStore(t, newFakeStore(), "fake")
}

// TestPreferences_NotifyFolders: absent is the Inbox alone, [] is none,
// and a value stored before the field had a rule counts as absent.
func TestPreferences_NotifyFolders(t *testing.T) {
	tests := []struct {
		stored string
		want   []string
	}{
		{`{}`, []string{"INBOX"}},
		{`{"notifyFolders:a2":[]}`, []string{"INBOX"}},
		{`{"notifyFolders:a1":[]}`, []string{}},
		{`{"notifyFolders:a1":["Work","INBOX"]}`, []string{"Work", "INBOX"}},
		{`{"notifyFolders:a1":"Work"}`, []string{"INBOX"}},
	}
	for _, tt := range tests {
		got := docOf(t, tt.stored).NotifyFolders("a1")
		if got == nil || !slices.Equal(got, tt.want) {
			t.Errorf("NotifyFolders(a1) of %s = %#v, want %#v", tt.stored, got, tt.want)
		}
	}
}
