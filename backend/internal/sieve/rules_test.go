package sieve

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// allExt is a server offering every optional form the rules use.
var allExt = Extensions{"fileinto", "mailbox", "imap4flags", "copy", "comparator-i;unicode-casemap", "vacation"}

func mustRulesBlock(t *testing.T, rules []Rule, ext Extensions, trash string) string {
	t.Helper()
	block, err := RulesBlock(rules, ext, trash)
	if err != nil {
		t.Fatalf("RulesBlock: %v", err)
	}
	return block
}

// ruleLines is the Sieve between the block's header and footer.
func ruleLines(t *testing.T, block string) string {
	t.Helper()
	_, body, ok := strings.Cut(block, "\r\n")
	if !ok || !strings.HasSuffix(body, "# imapio:rules end\r\n") {
		t.Fatalf("not a rules block: %q", block)
	}
	return strings.TrimSuffix(body, "# imapio:rules end\r\n")
}

func one(field, op, value string, actions ...Action) Rule {
	return Rule{ID: "r1", Name: "n", On: true, Match: MatchAll, Conditions: []Condition{{Field: field, Op: op, Value: value}}, Actions: actions}
}

// TestRulesBlock_Vectors is every generation vector of the filters
// contract, line for line, CRLF-ended.
func TestRulesBlock_Vectors(t *testing.T) {
	anyOf := Rule{ID: "r5", On: true, Match: MatchAny, Conditions: []Condition{
		{Field: FieldFrom, Op: OpIs, Value: "a@example.org"},
		{Field: FieldFrom, Op: OpIs, Value: "b@example.org"},
	}, Actions: []Action{{Type: ActionDelete}}}
	anyOfOff := anyOf
	anyOfOff.On = false
	const anyOfIf = `if anyof (address :all :comparator "i;unicode-casemap" :is "from" "a@example.org", address :all :comparator "i;unicode-casemap" :is "from" "b@example.org") {`

	tests := []struct {
		name string
		rule Rule
		ext  Extensions
		want []string
	}{
		{
			// addflag only marks what is filed after it, so flags lead.
			name: "move then flag: the flag comes first",
			rule: one(FieldSubject, OpContains, "x", Action{Type: ActionMove, Folder: "News"}, Action{Type: ActionFlag}),
			ext:  allExt,
			want: []string{`if header :comparator "i;unicode-casemap" :contains "subject" "x" {`, `  addflag "\\Flagged";`, `  fileinto :create "News";`, `}`},
		},
		{
			name: "from contains, move (mailbox offered)",
			rule: one(FieldFrom, OpContains, "a@example.com", Action{Type: ActionMove, Folder: "News"}),
			ext:  allExt,
			want: []string{`if address :all :comparator "i;unicode-casemap" :contains "from" "a@example.com" {`, `  fileinto :create "News";`, `}`},
		},
		{
			name: "subject is, read and flag",
			rule: one(FieldSubject, OpIs, `Invoice "Q1"`, Action{Type: ActionRead}, Action{Type: ActionFlag}),
			ext:  allExt,
			want: []string{`if header :comparator "i;unicode-casemap" :is "subject" "Invoice \"Q1\"" {`, `  addflag "\\Seen";`, `  addflag "\\Flagged";`, `}`},
		},
		{
			name: "to_cc not_contains, stop",
			rule: one(FieldToCc, OpNotContains, "x", Action{Type: ActionStop}),
			ext:  allExt,
			want: []string{`if not address :all :comparator "i;unicode-casemap" :contains ["to", "cc"] "x" {`, `  stop;`, `}`},
		},
		{
			name: "list contains, forward (copy offered)",
			rule: one(FieldList, OpContains, "dev.example.org", Action{Type: ActionForward, Address: "bob@example.org"}),
			ext:  allExt,
			want: []string{`if header :contains "list-id" "dev.example.org" {`, `  redirect :copy "bob@example.org";`, `}`},
		},
		{
			name: "any of two, delete to Trash",
			rule: anyOf,
			ext:  allExt,
			want: []string{anyOfIf, `  fileinto "Trash";`, `}`},
		},
		{
			name: "the same rule off",
			rule: anyOfOff,
			ext:  allExt,
			want: []string{`if false {`, "  " + anyOfIf, `    fileinto "Trash";`, `  }`, `}`},
		},
		{
			name: "forward without copy",
			rule: one(FieldList, OpContains, "dev.example.org", Action{Type: ActionForward, Address: "bob@example.org"}),
			ext:  Extensions{"fileinto", "comparator-i;unicode-casemap"},
			want: []string{`if header :contains "list-id" "dev.example.org" {`, `  redirect "bob@example.org";`, `  keep;`, `}`},
		},
		{
			name: "a value with a backslash, * and ?",
			rule: one(FieldSubject, OpContains, `a\b*?`, Action{Type: ActionStop}),
			ext:  allExt,
			want: []string{`if header :comparator "i;unicode-casemap" :contains "subject" "a\\b*?" {`, `  stop;`, `}`},
		},
		{
			name: "move without mailbox: no :create",
			rule: one(FieldFrom, OpContains, "a@example.com", Action{Type: ActionMove, Folder: "News"}),
			ext:  Extensions{"fileinto", "comparator-i;unicode-casemap"},
			want: []string{`if address :all :comparator "i;unicode-casemap" :contains "from" "a@example.com" {`, `  fileinto "News";`, `}`},
		},
		{
			name: "no Unicode comparator offered: the default one",
			rule: one(FieldFrom, OpIs, "a@example.com", Action{Type: ActionStop}),
			ext:  Extensions{"fileinto"},
			want: []string{`if address :all :is "from" "a@example.com" {`, `  stop;`, `}`},
		},
		{
			name: "all of two",
			rule: Rule{On: true, Match: MatchAll, Conditions: []Condition{
				{Field: FieldFrom, Op: OpContains, Value: "a"},
				{Field: FieldSubject, Op: OpContains, Value: "b"},
			}, Actions: []Action{{Type: ActionStop}}},
			ext:  allExt,
			want: []string{`if allof (address :all :comparator "i;unicode-casemap" :contains "from" "a", header :comparator "i;unicode-casemap" :contains "subject" "b") {`, `  stop;`, `}`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ruleLines(t, mustRulesBlock(t, []Rule{tt.rule}, tt.ext, "Trash"))
			want := strings.Join(tt.want, "\r\n") + "\r\n"
			if got != want {
				t.Fatalf("rule =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestRulesBlock_Header(t *testing.T) {
	block := mustRulesBlock(t, []Rule{one(FieldFrom, OpContains, "<a> & b", Action{Type: ActionRead})}, allExt, "")
	header, _, _ := strings.Cut(block, "\r\n")
	want := `# imapio:rules {"v":1,"rules":[{"id":"r1","name":"n","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"<a> & b"}],"actions":[{"type":"read"}]}]}`
	if header != want {
		t.Fatalf("header =\n%s\nwant\n%s", header, want)
	}

	empty := mustRulesBlock(t, nil, allExt, "")
	if want := "# imapio:rules {\"v\":1,\"rules\":[]}\r\n# imapio:rules end\r\n"; empty != want {
		t.Fatalf("no rules = %q, want %q", empty, want)
	}

	if _, err := RulesBlock([]Rule{one(FieldFrom, OpContains, "a", Action{Type: ActionDelete})}, allExt, ""); err == nil {
		t.Fatal("delete with no Trash: want an error")
	}
}

// TestReadRules_RoundTrip: what is saved reads back identical, through a
// whole script, special and non-ASCII characters included.
func TestReadRules_RoundTrip(t *testing.T) {
	values := []string{`He said "hi"`, `back\slash`, `a\b*?`, `*`, `?`, `"`, `\`, `\"`, "Rechnungen", "請求書", "émoji 📬", "# imapio:rules end", "# imapio:auto-reply end", "text:", "/* not a comment */"}
	var rules []Rule
	for i, v := range values {
		r := one(FieldSubject, OpContains, v, Action{Type: ActionMove, Folder: "Ordner/" + v}, Action{Type: ActionForward, Address: "bob@example.org"})
		r.ID, r.Name, r.On = "r"+string(rune('a'+i)), v, i%2 == 0
		rules = append(rules, r)
	}
	rules = append(rules, Rule{ID: "z", Name: "", On: true, Match: MatchAny, Conditions: []Condition{
		{Field: FieldFrom, Op: OpIs, Value: "alice@example.com"},
		{Field: FieldList, Op: OpNotContains, Value: "list.example.net"},
	}, Actions: []Action{{Type: ActionDelete}, {Type: ActionFlag}, {Type: ActionStop}}})
	if err := ValidateRules(rules); err != nil {
		t.Fatalf("ValidateRules: %v", err)
	}

	block := mustRulesBlock(t, rules, allExt, "Papierkorb")
	before := "# mine\r\nrequire \"fileinto\";\r\nkeep;\r\n"
	script := InsertRules(before, block, RulesRequire(rules, allExt))
	got, ok := ReadRules(script)
	if !ok || !reflect.DeepEqual(got, rules) {
		t.Fatalf("ReadRules = %+v, %v\nwant %+v", got, ok, rules)
	}

	// Saving what was read changes nothing.
	again := InsertRules(script, mustRulesBlock(t, got, allExt, "Papierkorb"), RulesRequire(got, allExt))
	if again != script {
		t.Fatalf("second save changed the script:\n%q\nwant\n%q", again, script)
	}
}

func TestReadRules_Unreadable(t *testing.T) {
	block := mustRulesBlock(t, []Rule{one(FieldFrom, OpContains, "a", Action{Type: ActionStop})}, allExt, "")
	header, rest, _ := strings.Cut(block, "\r\n")
	tests := map[string]string{
		"no script":     "",
		"no block":      "keep;\r\n",
		"no footer":     strings.TrimSuffix(block, "# imapio:rules end\r\n"),
		"broken JSON":   strings.TrimSuffix(header, "}") + "\r\n" + rest,
		"other version": strings.Replace(header, `{"v":1`, `{"v":2`, 1) + "\r\n" + rest,
		"in a string":   "if header :contains \"subject\" \"\r\n" + block + "\" { stop; }\r\n",
	}
	for name, script := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := ReadRules(script)
			if ok || got == nil || len(got) != 0 {
				t.Fatalf("ReadRules = %+v, %v; want an empty list, false", got, ok)
			}
		})
	}
}

func TestValidateRules(t *testing.T) {
	ok := func() Rule {
		return one(FieldFrom, OpContains, "a@example.com", Action{Type: ActionMove, Folder: "News"}, Action{Type: ActionRead})
	}
	rep := func(n int, v Condition) []Condition {
		out := make([]Condition, n)
		for i := range out {
			out[i] = v
		}
		return out
	}
	cond := Condition{Field: FieldFrom, Op: OpContains, Value: "a"}
	tests := []struct {
		name   string
		change func(*Rule)
		valid  bool
	}{
		{name: "valid", change: func(*Rule) {}, valid: true},
		{name: "any", change: func(r *Rule) { r.Match = MatchAny }, valid: true},
		{name: "unknown match", change: func(r *Rule) { r.Match = "some" }},
		{name: "a name of 100", change: func(r *Rule) { r.Name = strings.Repeat("é", 100) }, valid: true},
		{name: "a name of 101", change: func(r *Rule) { r.Name = strings.Repeat("é", 101) }},
		{name: "a name with a line break", change: func(r *Rule) { r.Name = "a\nb" }},
		{name: "no conditions", change: func(r *Rule) { r.Conditions = nil }},
		{name: "10 conditions", change: func(r *Rule) { r.Conditions = rep(10, cond) }, valid: true},
		{name: "11 conditions", change: func(r *Rule) { r.Conditions = rep(11, cond) }},
		{name: "no actions", change: func(r *Rule) { r.Actions = nil }},
		{name: "6 actions", change: func(r *Rule) {
			r.Actions = []Action{{Type: ActionRead}, {Type: ActionFlag}, {Type: ActionRead}, {Type: ActionFlag}, {Type: ActionMove, Folder: "X"}, {Type: ActionStop}}
		}, valid: true},
		{name: "7 actions", change: func(r *Rule) {
			r.Actions = []Action{{Type: ActionRead}, {Type: ActionFlag}, {Type: ActionRead}, {Type: ActionFlag}, {Type: ActionRead}, {Type: ActionFlag}, {Type: ActionStop}}
		}},
		{name: "unknown field", change: func(r *Rule) { r.Conditions[0].Field = "body" }},
		{name: "unknown op", change: func(r *Rule) { r.Conditions[0].Op = "matches" }},
		{name: "an empty value", change: func(r *Rule) { r.Conditions[0].Value = "" }},
		{name: "a value of 500", change: func(r *Rule) { r.Conditions[0].Value = strings.Repeat("請", 500) }, valid: true},
		{name: "a value of 501", change: func(r *Rule) { r.Conditions[0].Value = strings.Repeat("請", 501) }},
		{name: "a value with a tab", change: func(r *Rule) { r.Conditions[0].Value = "a\tb" }},
		{name: "a value with CR", change: func(r *Rule) { r.Conditions[0].Value = "a\rb" }},
		{name: "a value that isn't UTF-8", change: func(r *Rule) { r.Conditions[0].Value = "a\xffb" }},
		{name: "unknown action", change: func(r *Rule) { r.Actions[1].Type = "reject" }},
		{name: "move without a folder", change: func(r *Rule) { r.Actions[0].Folder = "" }},
		{name: "two moves", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionMove, Folder: "Y"} }},
		{name: "move and delete", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionDelete} }},
		{name: "stop last", change: func(r *Rule) { r.Actions = append(r.Actions, Action{Type: ActionStop}) }, valid: true},
		{name: "stop first", change: func(r *Rule) { r.Actions = append([]Action{{Type: ActionStop}}, r.Actions...) }},
		{name: "forward", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionForward, Address: "bob@example.org"} }, valid: true},
		{name: "forward without an address", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionForward} }},
		{name: "forward to a name and address", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionForward, Address: "Bob <bob@example.org>"} }},
		{name: "forward to two", change: func(r *Rule) {
			r.Actions[1] = Action{Type: ActionForward, Address: "bob@example.org, alice@example.org"}
		}},
		{name: "forward to no address", change: func(r *Rule) { r.Actions[1] = Action{Type: ActionForward, Address: "bob"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ok()
			tt.change(&r)
			if err := ValidateRules([]Rule{r}); (err == nil) != tt.valid {
				t.Fatalf("ValidateRules = %v, want valid %v", err, tt.valid)
			}
		})
	}

	many := make([]Rule, MaxRules+1)
	for i := range many {
		many[i] = ok()
	}
	if err := ValidateRules(many[:MaxRules]); err != nil {
		t.Fatalf("200 rules: %v", err)
	}
	if err := ValidateRules(many); err == nil {
		t.Fatal("201 rules: want an error")
	}
	if err := ValidateRules(nil); err != nil {
		t.Fatalf("no rules: %v", err)
	}
}

func TestCheckActions(t *testing.T) {
	read := []Rule{one(FieldFrom, OpContains, "a", Action{Type: ActionRead})}
	off := read[0]
	off.On = false
	var unavailable *ActionUnavailableError
	if err := CheckActions(read, Extensions{"fileinto"}); !errors.As(err, &unavailable) || unavailable.Extension != "imap4flags" {
		t.Fatalf("read without imap4flags = %v", err)
	}
	if err := CheckActions([]Rule{off}, Extensions{"fileinto"}); err == nil {
		t.Fatal("an off rule must still be checked")
	}
	if err := CheckActions([]Rule{one(FieldFrom, OpContains, "a", Action{Type: ActionDelete})}, Extensions{"imap4flags"}); !errors.As(err, &unavailable) || unavailable.Extension != "fileinto" {
		t.Fatalf("delete without fileinto = %v", err)
	}
	if err := CheckActions(read, Extensions{"IMAP4FLAGS"}); err != nil {
		t.Fatalf("extension names ignore case: %v", err)
	}
	if err := CheckActions([]Rule{one(FieldFrom, OpContains, "a", Action{Type: ActionForward, Address: "bob@example.org"}, Action{Type: ActionStop})}, nil); err != nil {
		t.Fatalf("forward and stop need nothing: %v", err)
	}
}

func TestRulesRequire(t *testing.T) {
	move := Action{Type: ActionMove, Folder: "X"}
	fwd := Action{Type: ActionForward, Address: "bob@example.org"}
	tests := []struct {
		name  string
		rules []Rule
		ext   Extensions
		want  []string
	}{
		{name: "none", want: nil},
		{name: "a list stop", rules: []Rule{one(FieldList, OpIs, "a", Action{Type: ActionStop})}, ext: allExt, want: nil},
		{name: "move, all offered", rules: []Rule{one(FieldFrom, OpIs, "a", move)}, ext: allExt, want: []string{"fileinto", "mailbox", "comparator-i;unicode-casemap"}},
		{name: "move, no mailbox", rules: []Rule{one(FieldList, OpIs, "a", move)}, ext: Extensions{"fileinto"}, want: []string{"fileinto"}},
		{name: "delete: no mailbox needed", rules: []Rule{one(FieldList, OpIs, "a", Action{Type: ActionDelete})}, ext: allExt, want: []string{"fileinto"}},
		{name: "read and flag", rules: []Rule{one(FieldList, OpIs, "a", Action{Type: ActionRead}, Action{Type: ActionFlag})}, ext: allExt, want: []string{"imap4flags"}},
		{name: "forward with copy", rules: []Rule{one(FieldList, OpIs, "a", fwd)}, ext: allExt, want: []string{"copy"}},
		{name: "forward without copy", rules: []Rule{one(FieldList, OpIs, "a", fwd)}, ext: Extensions{"fileinto"}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RulesRequire(tt.rules, tt.ext); !slices.Equal(got, tt.want) {
				t.Fatalf("RulesRequire = %q, want %q", got, tt.want)
			}
		})
	}
}
