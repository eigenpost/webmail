package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Preferences is one Imapio User's display choices: field name -> JSON
// value. Known fields hold valid values
// in their canonical encoding; any other field is kept as sent, so an older
// app never erases a newer app's choice. A field is either present or
// absent; there are no null values.
type Preferences map[string]json.RawMessage

// MaxPreferencesBytes is the largest a merged document may be, measured as
// its compact JSON encoding (EncodePreferences).
// Folder orders for a few accounts need more than the 4 KiB the settings
// alone fit in.
const MaxPreferencesBytes = 16384

// ErrInvalidPreferences is wrapped by every *InvalidPreferenceError, so a
// caller can map "the client sent something wrong" without the details.
var ErrInvalidPreferences = errors.New("auth: invalid preferences")

// InvalidPreferenceError says why a preferences patch was refused. Field
// names the offending field, or is empty when the problem is the whole
// body (not an object) or the merged document (over MaxPreferencesBytes).
type InvalidPreferenceError struct {
	Field  string
	Reason string
}

func (e *InvalidPreferenceError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("auth: invalid preferences: %s", e.Reason)
	}
	return fmt.Sprintf("auth: invalid preference %q: %s", e.Field, e.Reason)
}

// Unwrap lets errors.Is match ErrInvalidPreferences.
func (e *InvalidPreferenceError) Unwrap() error { return ErrInvalidPreferences }

// preferenceRule validates one known field's value and returns its
// canonical encoding.
type preferenceRule func(raw json.RawMessage) (json.RawMessage, error)

// preferenceRules are the known fields and what each accepts.
var preferenceRules = map[string]preferenceRule{
	"theme":        oneOf("light", "dark", "system"),
	"density":      oneOf("comfortable", "compact"),
	"clock":        oneOf("locale", "12h", "24h"),
	"sidebarWidth": wholeNumberIn(192, 320),
	"listWidth":    wholeNumberIn(288, 640),
	"sheetWidth":   wholeNumberIn(280, 480),
	// The expanded calendar page's view.
	"calendarView": oneOf("week", "month"),
	// The day the calendar's week starts; locale takes it from the language.
	"calendarWeekStart": oneOf("locale", "monday", "sunday", "saturday"),
	// A new event's reminder in minutes before it; -1 is none, so that a person who wants
	// none isn't given the default again.
	"calendarReminder":     wholeNumberIn(-1, 40320),
	"calendarEventMinutes": wholeNumberIn(5, 1440),
	"calendarReminders":    jsonBoolean(),

	"textSize":           oneOf("small", "default", "large"),
	"senderPictures":     jsonBoolean(),
	"previewLine":        jsonBoolean(),
	"readingPane":        oneOf("right", "off"),
	"contrast":           oneOf("standard", "high"),
	"reduceMotion":       oneOf("system", "always"),
	"markRead":           oneOf("open", "delay", "manual"),
	"markReadSeconds":    wholeNumberIn(1, 60),
	"afterMove":          oneOf("next", "previous", "list"),
	"remoteImages":       oneOf("ask", "always"),
	"recipientsExpanded": jsonBoolean(),
	"plainTextFont":      oneOf("proportional", "monospace"),
	"startFolder":        oneOf("inbox", "last"),
	"unreadCounts":       jsonBoolean(),
	"confirmDelete":      oneOf("always", "several", "never"),
	"undoSeconds":        wholeNumberOf(5, 10, 20),
	"swipeLeft":          oneOf(swipeActions...),
	"swipeRight":         oneOf(swipeActions...),
	"shortcuts":          jsonBoolean(),
	"composeFormat":      oneOf("rich", "plain"),
	"conversations":      jsonBoolean(),
	// How new mail shows, and how much of it, for every account alike: the browser shows it, the
	// server only keeps the choice.
	"notifySystem":  jsonBoolean(),
	"notifyBanner":  jsonBoolean(),
	"notifyDetail":  oneOf("full", "sender", "none"),
	"notifications": jsonBoolean(),
	"notifySound":   jsonBoolean(),
	// The language the app and system mail use. Any code is kept as sent, even
	// one this version doesn't know: the app and the server both fall back
	// from a language they don't have, and a newer app may add it. 35 is the
	// length the language tag standard asks every program to hold.
	"language": stringUpTo(35),
}

// folderOrderPrefix starts one field per mail account, its id after the
// colon: the person's own folders, in the order they chose. One field per
// account lets two devices sort two accounts without overwriting each other.
const folderOrderPrefix = "folderOrder:"

// NotifyFoldersPrefix starts one field per mail account, its id after the
// colon: the folders whose new mail notifies the person. Absent means the
// Inbox alone; an empty array means none.
const NotifyFoldersPrefix = "notifyFolders:"

// calendarDefaultPrefix starts one field per mail account, its id after the colon: the
// calendar its new events go to.
const calendarDefaultPrefix = "calendarDefault:"

// calendarHiddenPrefix starts one field per mail account, its id after the colon: the
// calendars whose events don't show.
const calendarHiddenPrefix = "calendarHidden:"

// ruleFor is field's rule: a known field's, or the folder list rule for any
// field starting folderOrderPrefix or NotifyFoldersPrefix.
func ruleFor(field string) (preferenceRule, bool) {
	if rule, known := preferenceRules[field]; known {
		return rule, true
	}
	if strings.HasPrefix(field, folderOrderPrefix) && len(field) > len(folderOrderPrefix) {
		return folderNames(500, 1000), true
	}
	if strings.HasPrefix(field, NotifyFoldersPrefix) && len(field) > len(NotifyFoldersPrefix) {
		return folderNames(100, 1000), true
	}
	if strings.HasPrefix(field, calendarDefaultPrefix) && len(field) > len(calendarDefaultPrefix) {
		return stringUpTo(200), true
	}
	if strings.HasPrefix(field, calendarHiddenPrefix) && len(field) > len(calendarHiddenPrefix) {
		return stringsUpTo(100, 200), true
	}
	return nil, false
}

// folderNames accepts an array of at most most distinct strings, each 1 to
// longest characters.
func folderNames(most, longest int) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		reason := fmt.Errorf("must be up to %d distinct names of 1 to %d characters", most, longest)
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, reason
		}
		var names []string
		if err := json.Unmarshal(trimmed, &names); err != nil || len(names) > most {
			return nil, reason
		}
		seen := make(map[string]bool, len(names))
		for _, name := range names {
			if n := utf8.RuneCountInString(name); n == 0 || n > longest || seen[name] {
				return nil, reason
			}
			seen[name] = true
		}
		if names == nil {
			names = []string{}
		}
		return json.Marshal(names)
	}
}

// swipeActions are the values of swipeLeft and swipeRight.
var swipeActions = []string{"none", "archive", "delete", "read", "flag"}

// jsonBoolean accepts only the JSON literals true and false; "true", 1
// and the like are refused.
func jsonBoolean() preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		switch string(bytes.TrimSpace(raw)) {
		case "true":
			return json.RawMessage("true"), nil
		case "false":
			return json.RawMessage("false"), nil
		}
		return nil, errors.New("must be true or false")
	}
}

// stringUpTo accepts any JSON string of at most longest characters.
func stringUpTo(longest int) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		reason := fmt.Errorf("must be a string of up to %d characters", longest)
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || utf8.RuneCountInString(s) > longest {
			return nil, reason
		}
		return json.Marshal(s)
	}
}

// stringsUpTo accepts an array of at most most strings, each of at most longest characters.
func stringsUpTo(most, longest int) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		reason := fmt.Errorf("must be a list of up to %d strings of up to %d characters", most, longest)
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, reason
		}
		// Pointers tell a null in the list, which isn't a string, from "".
		var items []*string
		if err := json.Unmarshal(trimmed, &items); err != nil || len(items) > most {
			return nil, reason
		}
		list := make([]string, 0, len(items))
		for _, s := range items {
			if s == nil || utf8.RuneCountInString(*s) > longest {
				return nil, reason
			}
			list = append(list, *s)
		}
		return json.Marshal(list)
	}
}

func oneOf(values ...string) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("must be one of %v", values)
		}
		for _, v := range values {
			if s == v {
				return json.Marshal(s)
			}
		}
		return nil, fmt.Errorf("must be one of %v", values)
	}
}

// wholeNumberIn accepts a JSON number with no fractional part in
// [lowest, highest]. 400.0 counts as 400 (a browser can't tell them apart)
// and is stored as 400; 400.5 and "400" are refused.
func wholeNumberIn(lowest, highest int) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		reason := fmt.Errorf("must be a whole number from %d to %d", lowest, highest)
		n, ok := wholeNumber(raw)
		if !ok || n < float64(lowest) || n > float64(highest) {
			return nil, reason
		}
		return json.RawMessage(strconv.Itoa(int(n))), nil
	}
}

// wholeNumberOf accepts a JSON number equal to one of values, read the way
// wholeNumberIn reads one (10.0 counts as 10 and is stored as 10).
func wholeNumberOf(values ...int) preferenceRule {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		if n, ok := wholeNumber(raw); ok {
			for _, v := range values {
				if n == float64(v) {
					return json.RawMessage(strconv.Itoa(v)), nil
				}
			}
		}
		return nil, fmt.Errorf("must be one of %v", values)
	}
}

// wholeNumber reads a JSON number literal with no fractional part.
// json.Number would also take "400" (a quoted number); only a number
// literal is a number here.
func wholeNumber(raw json.RawMessage) (float64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(trimmed), 64)
	if err != nil || math.IsInf(f, 0) || math.Trunc(f) != f {
		return 0, false
	}
	return f, true
}

// ParsePreferencesPatch reads a PATCH body: a JSON object whose fields are
// to change, a null value meaning "remove". Anything but an object is an
// *InvalidPreferenceError. Fields are not validated here; MergePreferences
// does that.
func ParsePreferencesPatch(body []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, &InvalidPreferenceError{Reason: "body must be a JSON object"}
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(body, &patch); err != nil {
		return nil, &InvalidPreferenceError{Reason: "body must be a JSON object"}
	}
	return patch, nil
}

// MergePreferences applies patch to stored and returns a new document:
// every field in patch replaces the stored one, a null removes it. Known
// fields are validated and stored canonically; other fields must be valid
// JSON and are kept as sent (compacted). The result must encode to at most
// MaxPreferencesBytes. Errors are *InvalidPreferenceError; stored is never
// modified.
func MergePreferences(stored Preferences, patch map[string]json.RawMessage) (Preferences, error) {
	merged := make(Preferences, len(stored)+len(patch))
	for k, v := range stored {
		merged[k] = v
	}
	for field, raw := range patch {
		if !json.Valid(raw) {
			return nil, &InvalidPreferenceError{Field: field, Reason: "not valid JSON"}
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			delete(merged, field)
			continue
		}
		if rule, known := ruleFor(field); known {
			canonical, err := rule(raw)
			if err != nil {
				return nil, &InvalidPreferenceError{Field: field, Reason: err.Error()}
			}
			merged[field] = canonical
			continue
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, &InvalidPreferenceError{Field: field, Reason: "not valid JSON"}
		}
		merged[field] = json.RawMessage(compact.Bytes())
	}
	encoded, err := EncodePreferences(merged)
	if err != nil {
		return nil, err
	}
	if len(encoded) > MaxPreferencesBytes {
		return nil, &InvalidPreferenceError{Reason: fmt.Sprintf("document is %d bytes, more than %d", len(encoded), MaxPreferencesBytes)}
	}
	return merged, nil
}

// EncodePreferences is the document's compact JSON encoding (keys sorted,
// no HTML escaping): what is stored, and what the size limit measures.
func EncodePreferences(p Preferences) ([]byte, error) {
	if p == nil {
		p = Preferences{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return nil, fmt.Errorf("auth: encode preferences: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// decodePreferences reads a stored document. Values are compacted so the
// document compares and measures the same whichever store produced it
// (Postgres' jsonb text form adds spaces).
func decodePreferences(data []byte) (Preferences, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("auth: decode stored preferences: %w", err)
	}
	prefs := make(Preferences, len(raw))
	for k, v := range raw {
		var compact bytes.Buffer
		if err := json.Compact(&compact, v); err != nil {
			return nil, fmt.Errorf("auth: decode stored preferences: %q: %w", k, err)
		}
		prefs[k] = json.RawMessage(compact.Bytes())
	}
	return prefs, nil
}

// Flag reports whether field holds true. Absent, false, or a value stored
// before the field had a rule, is false.
func (p Preferences) Flag(field string) bool {
	return string(bytes.TrimSpace(p[field])) == "true"
}

// NotifyFolders returns the folders whose new mail notifies for accountID:
// the Inbox alone until the person chooses, none for an empty list. A
// value that isn't a list of names, stored before the field had a rule,
// counts as not chosen.
func (p Preferences) NotifyFolders(accountID string) []string {
	inbox := []string{"INBOX"}
	raw, ok := p[NotifyFoldersPrefix+accountID]
	if !ok {
		return inbox
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		return inbox
	}
	if names == nil {
		names = []string{}
	}
	return names
}
