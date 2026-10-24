package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Preferences is one Imapio User's display choices (spec 020
// data-model.md): field name -> JSON value. Known fields hold valid values
// in their canonical encoding; any other field is kept as sent, so an older
// app never erases a newer app's choice. A field is either present or
// absent; there are no null values.
type Preferences map[string]json.RawMessage

// MaxPreferencesBytes is the largest a merged document may be, measured as
// its compact JSON encoding (EncodePreferences).
const MaxPreferencesBytes = 4096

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

// preferenceRules are the known fields (data-model.md "Preferences").
var preferenceRules = map[string]preferenceRule{
	"theme":        oneOf("light", "dark", "system"),
	"density":      oneOf("comfortable", "compact"),
	"clock":        oneOf("locale", "12h", "24h"),
	"sidebarWidth": wholeNumberIn(192, 320),
	"listWidth":    wholeNumberIn(288, 640),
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
		// json.Number would also take "400" (a quoted number); only a
		// number literal is a number here.
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
			return nil, reason
		}
		f, err := strconv.ParseFloat(string(trimmed), 64)
		if err != nil || math.Trunc(f) != f || f < float64(lowest) || f > float64(highest) {
			return nil, reason
		}
		return json.RawMessage(strconv.Itoa(int(f))), nil
	}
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
		if rule, known := preferenceRules[field]; known {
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
