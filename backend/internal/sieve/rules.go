package sieve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rule is one filter: when its conditions match (all of them, or any),
// its actions run. The rules' JSON on the block's header is what Eigenpost
// reads back; the Sieve under it is generated from them on every save.
type Rule struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	On         bool        `json:"on"`
	Match      string      `json:"match"`
	Conditions []Condition `json:"conditions"`
	Actions    []Action    `json:"actions"`
}

// Condition compares one header of the message with Value.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Action is one thing a rule does. Folder is set for move, Address for
// forward.
type Action struct {
	Type    string `json:"type"`
	Folder  string `json:"folder,omitempty"`
	Address string `json:"address,omitempty"`
}

// Condition fields, operators, match modes and action types.
const (
	FieldFrom    = "from"
	FieldToCc    = "to_cc"
	FieldSubject = "subject"
	FieldList    = "list"

	OpContains    = "contains"
	OpNotContains = "not_contains"
	OpIs          = "is"

	MatchAll = "all"
	MatchAny = "any"

	ActionMove    = "move"
	ActionRead    = "read"
	ActionFlag    = "flag"
	ActionDelete  = "delete"
	ActionForward = "forward"
	ActionStop    = "stop"
)

// The rules' limits.
const (
	MaxRules           = 200
	MaxConditions      = 10
	MaxActions         = 6
	MaxValueLength     = 500
	MaxRuleNameLength  = 100
	maxAddressLength   = 254
	rulesHeaderVersion = 1
)

// unicodeCasemap is the comparator that matches without regard to case
// beyond ASCII, so "Rechnungen" and "RECHNUNGEN" match alike.
const (
	unicodeCasemap          = "i;unicode-casemap"
	unicodeCasemapExtension = "comparator-" + unicodeCasemap
)

// ValidateRules checks rules against the limits; the error's text says what
// is wrong, for the person.
func ValidateRules(rules []Rule) error {
	if len(rules) > MaxRules {
		return fmt.Errorf("at most %d rules", MaxRules)
	}
	for i, r := range rules {
		if err := validateRule(r); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	return nil
}

func validateRule(r Rule) error {
	switch {
	case r.Match != MatchAll && r.Match != MatchAny:
		return errors.New(`match must be "all" or "any"`)
	case utf8.RuneCountInString(r.Name) > MaxRuleNameLength:
		return fmt.Errorf("the name is over %d characters", MaxRuleNameLength)
	case hasControl(r.Name):
		return errors.New("the name has a control character")
	case len(r.Conditions) < 1 || len(r.Conditions) > MaxConditions:
		return fmt.Errorf("1 to %d conditions", MaxConditions)
	case len(r.Actions) < 1 || len(r.Actions) > MaxActions:
		return fmt.Errorf("1 to %d actions", MaxActions)
	}
	for _, c := range r.Conditions {
		if err := validateCondition(c); err != nil {
			return err
		}
	}
	filed := 0
	for i, a := range r.Actions {
		if err := validateAction(a); err != nil {
			return err
		}
		if a.Type == ActionMove || a.Type == ActionDelete {
			filed++
		}
		if a.Type == ActionStop && i != len(r.Actions)-1 {
			return errors.New("stop must be the last action")
		}
	}
	if filed > 1 {
		return errors.New("at most one move or delete")
	}
	return nil
}

func validateCondition(c Condition) error {
	switch c.Field {
	case FieldFrom, FieldToCc, FieldSubject, FieldList:
	default:
		return fmt.Errorf("unknown field %q", c.Field)
	}
	switch c.Op {
	case OpContains, OpNotContains, OpIs:
	default:
		return fmt.Errorf("unknown op %q", c.Op)
	}
	n := utf8.RuneCountInString(c.Value)
	switch {
	case !utf8.ValidString(c.Value):
		return errors.New("a value is not valid UTF-8")
	case n < 1:
		return errors.New("a value is required")
	case n > MaxValueLength:
		return fmt.Errorf("a value is over %d characters", MaxValueLength)
	case hasControl(c.Value):
		return errors.New("a value has a control character")
	}
	return nil
}

func validateAction(a Action) error {
	switch a.Type {
	case ActionMove:
		if a.Folder == "" || hasControl(a.Folder) || !utf8.ValidString(a.Folder) {
			return errors.New("move needs a folder")
		}
	case ActionForward:
		if !validAddress(a.Address) {
			return errors.New("forward needs one valid address")
		}
	case ActionRead, ActionFlag, ActionDelete, ActionStop:
	default:
		return fmt.Errorf("unknown action %q", a.Type)
	}
	return nil
}

// validAddress reports whether s is one bare address, without a name or
// angle brackets.
func validAddress(s string) bool {
	if s == "" || len(s) > maxAddressLength || hasControl(s) {
		return false
	}
	parsed, err := mail.ParseAddress(s)
	return err == nil && parsed.Name == "" && parsed.Address == s
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

// ActionUnavailableError is an action the mail server's Sieve can't run.
type ActionUnavailableError struct {
	Action    string
	Extension string
}

func (e *ActionUnavailableError) Error() string {
	return fmt.Sprintf("sieve: %s needs the %q extension", e.Action, e.Extension)
}

// CheckActions returns an *ActionUnavailableError for the first action in
// rules that ext can't run. Rules that are off count too: their text must
// still compile.
func CheckActions(rules []Rule, ext Extensions) error {
	for _, r := range rules {
		for _, a := range r.Actions {
			need := ""
			switch a.Type {
			case ActionMove, ActionDelete:
				need = "fileinto"
			case ActionRead, ActionFlag:
				need = "imap4flags"
			}
			if need != "" && !ext.Has(need) {
				return &ActionUnavailableError{Action: a.Type, Extension: need}
			}
		}
	}
	return nil
}

// HasDelete reports whether any rule deletes, so the caller knows to find
// the Trash folder.
func HasDelete(rules []Rule) bool {
	for _, r := range rules {
		for _, a := range r.Actions {
			if a.Type == ActionDelete {
				return true
			}
		}
	}
	return false
}

// RulesRequire returns the extensions the generated rules need, given what
// ext offers, in a fixed order.
func RulesRequire(rules []Rule, ext Extensions) []string {
	var fileinto, move, flags, forward, casemap bool
	for _, r := range rules {
		for _, c := range r.Conditions {
			casemap = casemap || c.Field != FieldList
		}
		for _, a := range r.Actions {
			switch a.Type {
			case ActionMove:
				fileinto, move = true, true
			case ActionDelete:
				fileinto = true
			case ActionRead, ActionFlag:
				flags = true
			case ActionForward:
				forward = true
			}
		}
	}
	var out []string
	add := func(when bool, name string) {
		if when {
			out = append(out, name)
		}
	}
	add(fileinto, "fileinto")
	add(move && ext.Has("mailbox"), "mailbox")
	add(flags, "imap4flags")
	add(forward && ext.Has("copy"), "copy")
	add(casemap && ext.Has(unicodeCasemapExtension), unicodeCasemapExtension)
	return out
}

// rulesHeader is the JSON on the rules block's header line.
type rulesHeader struct {
	V     int    `json:"v"`
	Rules []Rule `json:"rules"`
}

// RulesBlock returns the rules block: the header with the rules' JSON, each
// rule's Sieve in order, and the footer, every line ending in CRLF. ext
// decides the optional forms (fileinto :create, redirect :copy, the Unicode
// comparator); trash is the folder delete files into. Rules are expected to
// have passed ValidateRules.
func RulesBlock(rules []Rule, ext Extensions, trash string) (string, error) {
	if rules == nil {
		rules = []Rule{}
	}
	if HasDelete(rules) && trash == "" {
		return "", errors.New("sieve: rules: delete needs a Trash folder")
	}
	var header bytes.Buffer
	enc := json.NewEncoder(&header)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rulesHeader{V: rulesHeaderVersion, Rules: rules}); err != nil {
		return "", fmt.Errorf("sieve: rules header: %w", err)
	}

	g := generator{
		create:  ext.Has("mailbox"),
		copy:    ext.Has("copy"),
		casemap: ext.Has(unicodeCasemapExtension),
		trash:   trash,
	}
	var b strings.Builder
	b.WriteString(blockHeaderPrefix(blockRules))
	b.WriteString(strings.TrimRight(header.String(), "\n"))
	b.WriteString("\r\n")
	for _, r := range rules {
		lines := g.rule(r)
		indent := ""
		if !r.On {
			// Off keeps the rule's text, so turning it on again changes
			// nothing else, and it never runs.
			b.WriteString("if false {\r\n")
			indent = "  "
		}
		for _, l := range lines {
			b.WriteString(indent)
			b.WriteString(l)
			b.WriteString("\r\n")
		}
		if !r.On {
			b.WriteString("}\r\n")
		}
	}
	b.WriteString(blockFooter(blockRules))
	b.WriteString("\r\n")
	return b.String(), nil
}

// generator writes one rule's Sieve with the server's optional forms.
type generator struct {
	create, copy, casemap bool
	trash                 string
}

func (g generator) rule(r Rule) []string {
	tests := make([]string, len(r.Conditions))
	for i, c := range r.Conditions {
		tests[i] = g.test(c)
	}
	test := tests[0]
	if len(tests) > 1 {
		of := "allof"
		if r.Match == MatchAny {
			of = "anyof"
		}
		test = of + " (" + strings.Join(tests, ", ") + ")"
	}
	lines := []string{"if " + test + " {"}
	// Flags go first, whatever order the person listed them in: addflag only
	// marks the copies filed after it, so "move, then flag" would file the
	// message unflagged.
	for _, a := range r.Actions {
		if a.Type == ActionRead || a.Type == ActionFlag {
			lines = append(lines, g.action(a)...)
		}
	}
	for _, a := range r.Actions {
		if a.Type != ActionRead && a.Type != ActionFlag {
			lines = append(lines, g.action(a)...)
		}
	}
	return append(lines, "}")
}

// test is one condition. :contains and :is take the value literally (only
// :matches has wildcards), so it needs nothing but string quoting.
func (g generator) test(c Condition) string {
	match := ":contains"
	if c.Op == OpIs {
		match = ":is"
	}
	comparator := ""
	if g.casemap {
		comparator = `:comparator "` + unicodeCasemap + `" `
	}
	var t string
	switch c.Field {
	case FieldFrom:
		t = "address :all " + comparator + match + ` "from" `
	case FieldToCc:
		t = "address :all " + comparator + match + ` ["to", "cc"] `
	case FieldSubject:
		t = "header " + comparator + match + ` "subject" `
	case FieldList:
		t = "header " + match + ` "list-id" `
	}
	t += sieveString(c.Value)
	if c.Op == OpNotContains {
		t = "not " + t
	}
	return t
}

func (g generator) action(a Action) []string {
	switch a.Type {
	case ActionMove:
		if g.create {
			return []string{"  fileinto :create " + sieveString(a.Folder) + ";"}
		}
		return []string{"  fileinto " + sieveString(a.Folder) + ";"}
	case ActionDelete:
		// Into Trash, never :create: a missing Trash isn't made by a filter.
		return []string{"  fileinto " + sieveString(g.trash) + ";"}
	case ActionRead:
		return []string{`  addflag "\\Seen";`}
	case ActionFlag:
		return []string{`  addflag "\\Flagged";`}
	case ActionForward:
		if g.copy {
			return []string{"  redirect :copy " + sieveString(a.Address) + ";"}
		}
		// Without :copy, redirect cancels the implicit keep.
		return []string{"  redirect " + sieveString(a.Address) + ";", "  keep;"}
	case ActionStop:
		return []string{"  stop;"}
	}
	return nil
}

// ReadRules reads the rules from the block's header in script. ok is false
// when there is no block, or its header can't be read: hand edits elsewhere
// never change what Eigenpost reads.
func ReadRules(script string) ([]Rule, bool) {
	start, end, ok := findBlock(script, blockRules)
	if !ok {
		return []Rule{}, false
	}
	var h rulesHeader
	if err := json.Unmarshal([]byte(blockJSON(script[start:end], blockRules)), &h); err != nil || h.V != rulesHeaderVersion {
		return []Rule{}, false
	}
	if h.Rules == nil {
		h.Rules = []Rule{}
	}
	return h.Rules, true
}

// InsertRules puts block into script, replacing the rules block where it is
// or adding it after the auto-reply, and makes Eigenpost's require line name
// require. Every other byte of script stays as it was.
func InsertRules(script, block string, require []string) string {
	out, ok := replaceBlock(script, blockRules, block)
	if !ok {
		out = insertBlock(script, blockRules, block)
	}
	return setRequire(out, require)
}
