package sieve

import (
	"strings"
	"testing"
)

// withoutEigenpost is script without Eigenpost's require line and rules block:
// what a rules save must leave byte for byte as it was.
func withoutEigenpost(t *testing.T, script string) string {
	t.Helper()
	if start, end, ok := findRequireLine(script); ok {
		script = script[:start] + script[end:]
	}
	return removeBlock(script, blockRules)
}

// TestInsertRules_SampleScripts saves rules twice into each sample script:
// everything but Eigenpost's require line and rules block stays byte for byte,
// the auto-reply included, and the result reads back as saved.
func TestInsertRules_SampleScripts(t *testing.T) {
	autoReply := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back \"soon\"\n# imapio:rules end\n", Days: 7}, "alice@example.com")
	first := []Rule{one(FieldFrom, OpContains, "news@example.com", Action{Type: ActionMove, Folder: "News"}, Action{Type: ActionRead})}
	second := []Rule{
		one(FieldList, OpContains, "dev.example.org", Action{Type: ActionForward, Address: "bob@example.org"}),
		one(FieldSubject, OpIs, "x", Action{Type: ActionDelete}),
	}
	second[1].ID = "r2"

	samples := map[string]string{
		"no script":           "",
		"only the auto-reply": autoReply,
		"auto-reply with foreign text before and after": "# my script\r\nrequire [\"fileinto\"];\r\n" + autoReply +
			"if header :contains \"subject\" \"y\" { fileinto \"Y\"; }\r\n# the end\r\n",
		"Unix line ends":           "# mine\nrequire \"fileinto\";\n" + strings.ReplaceAll(autoReply, "\r\n", "\n") + "keep;\n",
		"no line break at the end": "require \"fileinto\";\r\n" + strings.TrimSuffix(autoReply, "\r\n"),
		"a marker inside a string": "require [\"fileinto\"];\r\n" +
			"if header :contains \"subject\" \"\r\n# imapio:rules {\\\"v\\\":1,\\\"rules\\\":[]}\r\n# imapio:rules end\r\n\" { keep; }\r\n",
		"a marker inside a text literal": "require [\"vacation\"];\r\n" +
			"if true { vacation text:\r\n# imapio:rules {\"v\":1,\"rules\":[]}\r\n# imapio:require\r\n# imapio:rules end\r\n.\r\n; }\r\n",
		"a marker inside a bracket comment": "/*\r\n# imapio:rules {\"v\":1,\"rules\":[]}\r\n# imapio:rules end\r\n*/\r\nkeep;\r\n",
		"a foreign require line":            "require [\"fileinto\"]; # mine\r\nkeep;\r\n",
	}
	for name, before := range samples {
		t.Run(name, func(t *testing.T) {
			ar, _, hadAutoReply := ExtractAutoReply(before)
			outside := before
			if !strings.HasSuffix(before, "\n") && before != "" {
				// The rules block starts on its own line.
				outside += "\r\n"
			}
			script := before
			for _, rules := range [][]Rule{first, second, nil, first} {
				script = InsertRules(script, mustRulesBlock(t, rules, allExt, "Trash"), RulesRequire(rules, allExt))
				if got := withoutEigenpost(t, script); got != outside {
					t.Fatalf("outside text changed:\n%q\nwant\n%q", got, outside)
				}
				got, ok := ReadRules(script)
				if want := len(rules); !ok || len(got) != want {
					t.Fatalf("ReadRules = %+v, %v; want %d rules", got, ok, want)
				}
				if back, _, ok := ExtractAutoReply(script); ok != hadAutoReply || back != ar {
					t.Fatalf("auto-reply = %q, %v; want %q", back, ok, ar)
				}
				if strings.Count(script, "# imapio:rules end") != strings.Count(before, "# imapio:rules end")+1 {
					t.Fatalf("want one rules block added:\n%s", script)
				}
				if need := RulesRequire(rules, allExt); len(need) > 0 && !strings.HasPrefix(script, "require [") {
					t.Fatalf("the require line is not first:\n%s", script)
				}
			}
		})
	}
}

// TestInsertRules_Layout is docs/api/filters-and-auto-reply.md#script-layout: the require line
// first, the auto-reply, then the rules, then the rest.
func TestInsertRules_Layout(t *testing.T) {
	autoReply := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "")
	rules := []Rule{one(FieldFrom, OpContains, "a@example.com", Action{Type: ActionMove, Folder: "News"}, Action{Type: ActionRead})}
	block := mustRulesBlock(t, rules, allExt, "")
	const require = `require ["fileinto", "mailbox", "imap4flags", "comparator-i;unicode-casemap"]; # imapio:require` + "\r\n"

	got := InsertRules(autoReply+"keep;\r\n", block, RulesRequire(rules, allExt))
	if want := require + autoReply + block + "keep;\r\n"; got != want {
		t.Fatalf("script =\n%q\nwant\n%q", got, want)
	}

	// The auto-reply saved afterwards goes before the rules, and turning it
	// off and on keeps everything else.
	noAutoReply := InsertRules("keep;\r\n", block, RulesRequire(rules, allExt))
	if want := require + block + "keep;\r\n"; noAutoReply != want {
		t.Fatalf("no auto-reply =\n%q\nwant\n%q", noAutoReply, want)
	}
	if got := InsertAutoReply(noAutoReply, autoReply); got != require+autoReply+block+"keep;\r\n" {
		t.Fatalf("auto-reply added =\n%q", got)
	}

	// Rules that need nothing drop the require line.
	stopOnly := []Rule{one(FieldList, OpIs, "a", Action{Type: ActionStop})}
	got = InsertRules(require+autoReply+block+"keep;\r\n", mustRulesBlock(t, stopOnly, allExt, ""), RulesRequire(stopOnly, allExt))
	if want := autoReply + mustRulesBlock(t, stopOnly, allExt, "") + "keep;\r\n"; got != want {
		t.Fatalf("no require =\n%q\nwant\n%q", got, want)
	}
}

// A rules block moved by hand stays where it is.
func TestInsertRules_ReplacesInPlace(t *testing.T) {
	rules := []Rule{one(FieldList, OpIs, "a", Action{Type: ActionStop})}
	old := mustRulesBlock(t, nil, allExt, "")
	before := "keep;\r\n" + old + "discard;\r\n"
	block := mustRulesBlock(t, rules, allExt, "")
	if got := InsertRules(before, block, nil); got != "keep;\r\n"+block+"discard;\r\n" {
		t.Fatalf("script =\n%q", got)
	}
}

func TestStateAfter(t *testing.T) {
	tests := []struct {
		line  string
		start lexState
		want  lexState
	}{
		{`keep;`, lexCode, lexCode},
		{`if header "a`, lexCode, lexString},
		{`b\" still" {`, lexString, lexCode},
		{`# a "quote in a comment`, lexCode, lexCode},
		{`/* "x" `, lexCode, lexBracketComment},
		{`done */ "open`, lexBracketComment, lexString},
		{`vacation text:`, lexCode, lexText},
		{`vacation TEXT: # note`, lexCode, lexText},
		{`vacation text: "x"`, lexCode, lexCode},
		{`context:`, lexCode, lexCode},
		{`..`, lexText, lexText},
		{`.`, lexText, lexCode},
	}
	for _, tt := range tests {
		if got := stateAfter(tt.line, tt.start); got != tt.want {
			t.Errorf("stateAfter(%q, %d) = %d, want %d", tt.line, tt.start, got, tt.want)
		}
	}
}
