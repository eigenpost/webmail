package sieve

import (
	"strings"
	"testing"
)

const (
	guardsCRLF = `not exists "list-id",` + "\r\n          " +
		`not header :contains "precedence" ["bulk", "list", "junk"],` + "\r\n          " +
		`not header :matches "auto-submitted" "auto-*"`
	testFooter = "# imapio:auto-reply end\r\n"
)

// mustBlock is AutoReplyBlock for an auto-reply known to encode.
func mustBlock(t *testing.T, a AutoReply, address string) string {
	t.Helper()
	block, err := AutoReplyBlock(a, address)
	if err != nil {
		t.Fatalf("AutoReplyBlock(%+v): %v", a, err)
	}
	return block
}

// TestAutoReplyBlock is the block's text (contracts/essentials.md §1): the
// header's JSON, the guards, the two currentdate tests first, `if false` when
// off, and :from and :addresses when there is an address.
func TestAutoReplyBlock(t *testing.T) {
	const vacation = `  vacation :days 7 :subject "Away" :from "alice@example.com" :addresses ["alice@example.com"] "Back on the 13th.";` + "\r\n}\r\n"
	tests := []struct {
		name    string
		a       AutoReply
		address string
		want    string
	}{
		{
			name:    "on, with dates",
			a:       AutoReply{On: true, Subject: "Away", Body: "Back on the 13th.", Start: "2026-11-02", End: "2026-11-13", Days: 7},
			address: "alice@example.com",
			want: `# imapio:auto-reply {"on":true,"subject":"Away","body":"Back on the 13th.","start":"2026-11-02","end":"2026-11-13","days":7}` + "\r\n" +
				`require ["vacation", "date", "relational"];` + "\r\n" +
				`if allof (currentdate :value "ge" "date" "2026-11-02",` + "\r\n          " +
				`currentdate :value "le" "date" "2026-11-13",` + "\r\n          " +
				guardsCRLF + ") {\r\n" + vacation + testFooter,
		},
		{
			name:    "on, no dates: allof of the three guards",
			a:       AutoReply{On: true, Subject: "Away", Body: "Back on the 13th.", Days: 7},
			address: "alice@example.com",
			want: `# imapio:auto-reply {"on":true,"subject":"Away","body":"Back on the 13th.","days":7}` + "\r\n" +
				`require ["vacation"];` + "\r\n" +
				"if allof (" + guardsCRLF + ") {\r\n" + vacation + testFooter,
		},
		{
			name:    "on, only a start",
			a:       AutoReply{On: true, Subject: "Away", Body: "Back on the 13th.", Start: "2026-11-02", Days: 7},
			address: "alice@example.com",
			want: `# imapio:auto-reply {"on":true,"subject":"Away","body":"Back on the 13th.","start":"2026-11-02","days":7}` + "\r\n" +
				`require ["vacation", "date", "relational"];` + "\r\n" +
				`if allof (currentdate :value "ge" "date" "2026-11-02",` + "\r\n          " +
				guardsCRLF + ") {\r\n" + vacation + testFooter,
		},
		{
			name:    "on, only an end",
			a:       AutoReply{On: true, Subject: "Away", Body: "Back on the 13th.", End: "2026-11-13", Days: 7},
			address: "alice@example.com",
			want: `# imapio:auto-reply {"on":true,"subject":"Away","body":"Back on the 13th.","end":"2026-11-13","days":7}` + "\r\n" +
				`require ["vacation", "date", "relational"];` + "\r\n" +
				`if allof (currentdate :value "le" "date" "2026-11-13",` + "\r\n          " +
				guardsCRLF + ") {\r\n" + vacation + testFooter,
		},
		{
			name:    "off keeps the text, with `if false` as its test",
			a:       AutoReply{On: false, Subject: "Away", Body: "Back on the 13th.", Start: "2026-11-02", End: "2026-11-13", Days: 7},
			address: "alice@example.com",
			want: `# imapio:auto-reply {"on":false,"subject":"Away","body":"Back on the 13th.","start":"2026-11-02","end":"2026-11-13","days":7}` + "\r\n" +
				`require ["vacation"];` + "\r\n" +
				"if false {\r\n" + vacation + testFooter,
		},
		{
			name: "no address: no :from, no :addresses",
			a:    AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 3},
			want: `# imapio:auto-reply {"on":true,"subject":"Away","body":"Back.","days":3}` + "\r\n" +
				`require ["vacation"];` + "\r\n" +
				"if allof (" + guardsCRLF + ") {\r\n" +
				`  vacation :days 3 :subject "Away" "Back.";` + "\r\n}\r\n" + testFooter,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustBlock(t, tt.a, tt.address); got != tt.want {
				t.Fatalf("block =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// TestAutoReplyBlock_Escaping: strings use Sieve quoted-string escaping, body
// line breaks are CRLF inside the string, and the header keeps the text.
func TestAutoReplyBlock_Escaping(t *testing.T) {
	tests := []struct {
		name        string
		subject     string
		body        string
		wantSubject string
		wantBody    string
	}{
		{name: "the contract's body", subject: "Away", body: `He said "hi"\ ok`, wantSubject: `"Away"`, wantBody: `"He said \"hi\"\\ ok"`},
		{name: "subject", subject: `A "b" \c`, body: "x", wantSubject: `"A \"b\" \\c"`, wantBody: `"x"`},
		{name: "a body ending in a backslash", subject: "s", body: `ok\`, wantSubject: `"s"`, wantBody: `"ok\\"`},
		{name: "LF", subject: "s", body: "one\ntwo", wantSubject: `"s"`, wantBody: "\"one\r\ntwo\""},
		{name: "CRLF", subject: "s", body: "one\r\ntwo", wantSubject: `"s"`, wantBody: "\"one\r\ntwo\""},
		{name: "CR", subject: "s", body: "one\rtwo", wantSubject: `"s"`, wantBody: "\"one\r\ntwo\""},
		{name: "not ASCII", subject: "Déjà", body: "à bientôt", wantSubject: `"Déjà"`, wantBody: `"à bientôt"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := AutoReply{On: true, Subject: tt.subject, Body: tt.body, Days: 7}
			block := mustBlock(t, a, "")
			want := "  vacation :days 7 :subject " + tt.wantSubject + " " + tt.wantBody + ";\r\n"
			if !strings.Contains(block, want) {
				t.Fatalf("block =\n%q\nwant it to contain\n%q", block, want)
			}
			if got, ok := ParseAutoReply(block); !ok || got != a {
				t.Fatalf("ParseAutoReply = %+v, %v; want %+v", got, ok, a)
			}
		})
	}
}

// TestAutoReplyBlock_HeaderIsCompactJSON: nothing but JSON's own escaping, so
// <, > and & stay as written and a line break can't end the header.
func TestAutoReplyBlock_HeaderIsCompactJSON(t *testing.T) {
	block := mustBlock(t, AutoReply{On: true, Subject: "<a> & b", Body: "one\ntwo", Days: 7}, "")
	header, _, _ := strings.Cut(block, "\r\n")
	want := `# imapio:auto-reply {"on":true,"subject":"<a> & b","body":"one\ntwo","days":7}`
	if header != want {
		t.Fatalf("header = %q, want %q", header, want)
	}
}

// TestInsertAutoReply is the block table's Script before / Script after rows,
// plus the other shapes a person's script can start with.
func TestInsertAutoReply(t *testing.T) {
	block := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "alice@example.com")
	tests := []struct {
		name   string
		before string
		want   string
	}{
		{name: "no script: the block alone", before: "", want: block},
		{
			name:   "one require, then a rule",
			before: "require [\"fileinto\"];\r\nif header :contains \"subject\" \"x\" { fileinto \"X\"; }",
			want:   "require [\"fileinto\"];\r\n" + block + "if header :contains \"subject\" \"x\" { fileinto \"X\"; }",
		},
		{
			name:   "a comment, two requires, then keep",
			before: "# my rules\r\nrequire \"fileinto\";\r\nrequire \"imap4flags\";\r\nkeep;",
			want:   "# my rules\r\nrequire \"fileinto\";\r\nrequire \"imap4flags\";\r\n" + block + "keep;",
		},
		{name: "comments only", before: "# one\r\n# two\r\n", want: "# one\r\n# two\r\n" + block},
		{name: "a rule first", before: "keep;\r\n", want: block + "keep;\r\n"},
		{name: "a bracket comment", before: "/* mine; */\r\nrequire \"fileinto\";\r\nkeep;", want: "/* mine; */\r\nrequire \"fileinto\";\r\n" + block + "keep;"},
		{name: "LF line endings", before: "require \"fileinto\";\nkeep;\n", want: "require \"fileinto\";\n" + block + "keep;\n"},
		{name: "no line break after the require", before: `require "fileinto";`, want: "require \"fileinto\";\r\n" + block},
		{name: "require in capitals", before: "REQUIRE \"fileinto\";\r\nkeep;", want: "REQUIRE \"fileinto\";\r\n" + block + "keep;"},
		{name: "a require split over lines", before: "require [\"fileinto\",\r\n  \"imap4flags\"];\r\nkeep;", want: "require [\"fileinto\",\r\n  \"imap4flags\"];\r\n" + block + "keep;"},
		{name: "a semicolon inside a require's string", before: "require \"a;b\";\r\nkeep;", want: "require \"a;b\";\r\n" + block + "keep;"},
		{name: "a word that starts with require", before: "requires;\r\n", want: block + "requires;\r\n"},
		{name: "an unterminated require is left alone", before: "require \"x\r\n", want: block + "require \"x\r\n"},
		{name: "a comment after the rules stays there", before: "keep;\r\n# end\r\n", want: block + "keep;\r\n# end\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InsertAutoReply(tt.before, block); got != tt.want {
				t.Fatalf("script =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// TestInsertAutoReply_ReplacesInPlace is the table's "script with block, off"
// row: the same place, the same text, `if false {` as its test.
func TestInsertAutoReply_ReplacesInPlace(t *testing.T) {
	on := AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}
	off := on
	off.On = false
	onBlock := mustBlock(t, on, "alice@example.com")
	offBlock := mustBlock(t, off, "alice@example.com")
	const head, rules = "require [\"fileinto\"];\r\n", "if true { fileinto \"X\"; }\r\n"

	got := InsertAutoReply(head+onBlock+rules, offBlock)
	if got != head+offBlock+rules {
		t.Fatalf("script =\n%q\nwant\n%q", got, head+offBlock+rules)
	}
	if !strings.Contains(got, "if false {\r\n") || strings.Contains(got, "allof") {
		t.Fatalf("test is not `if false`:\n%s", got)
	}
	if strings.Count(got, autoReplyHeader+"{") != 1 || strings.Count(got, autoReplyFooter) != 1 {
		t.Fatalf("want exactly one block:\n%s", got)
	}
	back, ok := ParseAutoReply(got)
	if !ok || back != off {
		t.Fatalf("ParseAutoReply = %+v, %v; want %+v", back, ok, off)
	}
}

// TestParseAutoReply: a block reads back as saved; broken markers read as no
// block (the table's last row), and so as off.
func TestParseAutoReply(t *testing.T) {
	a := AutoReply{On: true, Subject: "Away", Body: "one\r\ntwo", Start: "2026-11-02", End: "2026-11-13", Days: 12}
	block := mustBlock(t, a, "alice@example.com")
	header, afterHeader, _ := strings.Cut(block, "\r\n")
	withoutFooter := strings.TrimSuffix(block, testFooter)
	tests := []struct {
		name   string
		script string
		want   AutoReply
		wantOK bool
	}{
		{name: "alone", script: block, want: a, wantOK: true},
		{name: "among rules", script: "require \"fileinto\";\r\n" + block + "keep;\r\n", want: a, wantOK: true},
		{name: "footer at the end with no line break", script: strings.TrimSuffix(block, "\r\n"), want: a, wantOK: true},
		{name: "LF line endings", script: strings.ReplaceAll(block, "\r\n", "\n"), want: a, wantOK: true},
		{name: "two headers, one footer: the last one starts it", script: `# imapio:auto-reply {"on":false}` + "\r\n" + block, want: a, wantOK: true},
		{name: "no script", script: ""},
		{name: "a script without a block", script: "keep;\r\n"},
		{name: "no footer", script: withoutFooter},
		{name: "no header", script: afterHeader},
		{name: "footer before the header", script: testFooter + withoutFooter},
		{name: "header without JSON", script: "# imapio:auto-reply off\r\n" + afterHeader},
		{name: "header with broken JSON", script: strings.Replace(header, `"days":12}`, `"days":`, 1) + "\r\n" + afterHeader},
		{name: "a misspelt footer", script: withoutFooter + "# imapio:auto-reply ended\r\n"},
		{name: "marker not at the start of its line", script: " " + block},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseAutoReply(tt.script)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("ParseAutoReply = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// A body may hold any text, including lines that look like the markers: they
// are inside the quoted string, so they neither end nor start a block.
func TestAutoReply_MarkerLinesInTheBody(t *testing.T) {
	bodies := map[string]string{
		"footer":               "before\n# imapio:auto-reply end\nafter",
		"header":               "before\n# imapio:auto-reply {\"on\":false}\nafter",
		"both":                 "# imapio:auto-reply {\"on\":false}\n# imapio:auto-reply end\n",
		"footer after a quote": "said \"hi\"\n# imapio:auto-reply end\nand \\\"bye\\\"\\",
	}
	const head, rules = "require [\"fileinto\"];\r\n", "keep;\r\n"
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			a := AutoReply{On: true, Subject: "Away", Body: body, Days: 7}
			block := mustBlock(t, a, "")
			script := InsertAutoReply(head+rules, block)
			if script != head+block+rules {
				t.Fatalf("insert =\n%q", script)
			}
			if got, ok := ParseAutoReply(script); !ok || got != a {
				t.Fatalf("ParseAutoReply = %+v, %v; want %+v", got, ok, a)
			}
			if got := RemoveAutoReply(script); got != head+rules {
				t.Fatalf("RemoveAutoReply = %q, want %q", got, head+rules)
			}
			offBlock := mustBlock(t, AutoReply{Subject: "Away", Body: body, Days: 7}, "")
			if got := InsertAutoReply(script, offBlock); got != head+offBlock+rules {
				t.Fatalf("replacing =\n%q\nwant\n%q", got, head+offBlock+rules)
			}
		})
	}
}

func TestRemoveAutoReply(t *testing.T) {
	block := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "")
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{name: "the block alone", script: block, want: ""},
		{name: "restores the person's script exactly", script: "# my rules\r\nrequire \"fileinto\";\r\n" + block + "keep;", want: "# my rules\r\nrequire \"fileinto\";\r\nkeep;"},
		{name: "no block", script: "keep;\r\n", want: "keep;\r\n"},
		{name: "broken markers are not touched", script: strings.TrimSuffix(block, testFooter), want: strings.TrimSuffix(block, testFooter)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RemoveAutoReply(tt.script); got != tt.want {
				t.Fatalf("RemoveAutoReply = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExtractAutoReply(t *testing.T) {
	block := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "")

	got, rest, ok := ExtractAutoReply("require \"fileinto\";\r\n" + block + "keep;")
	if !ok || got != block || rest != "require \"fileinto\";\r\nkeep;" {
		t.Fatalf("ExtractAutoReply = %q, %q, %v", got, rest, ok)
	}

	// A footer with no line break after it: the block gains one, so the next
	// script's rules don't run on from the comment.
	got, rest, ok = ExtractAutoReply(strings.TrimSuffix(block, "\r\n"))
	if !ok || got != block || rest != "" {
		t.Fatalf("no line break: ExtractAutoReply = %q, %q, %v", got, rest, ok)
	}

	if got, rest, ok := ExtractAutoReply("keep;\r\n"); ok || got != "" || rest != "keep;\r\n" {
		t.Fatalf("no block: ExtractAutoReply = %q, %q, %v", got, rest, ok)
	}
}

// TestMoveAutoReply: activating another script takes the block with it.
func TestMoveAutoReply(t *testing.T) {
	block := mustBlock(t, AutoReply{On: true, Subject: "Away", Body: "Back.", Days: 7}, "alice@example.com")
	other := mustBlock(t, AutoReply{On: false, Subject: "Older", Body: "Old.", Days: 1}, "alice@example.com")
	tests := []struct {
		name      string
		from      string
		to        string
		wantFrom  string
		wantTo    string
		wantMoved bool
	}{
		{
			name:      "to a script with requires",
			from:      "require \"fileinto\";\r\n" + block + "keep;\r\n",
			to:        "require \"imap4flags\";\r\ndiscard;\r\n",
			wantFrom:  "require \"fileinto\";\r\nkeep;\r\n",
			wantTo:    "require \"imap4flags\";\r\n" + block + "discard;\r\n",
			wantMoved: true,
		},
		{name: "to an empty script", from: block, to: "", wantFrom: "", wantTo: block, wantMoved: true},
		{
			name:      "over a block already there",
			from:      block,
			to:        other + "keep;\r\n",
			wantFrom:  "",
			wantTo:    block + "keep;\r\n",
			wantMoved: true,
		},
		{name: "nothing to move", from: "keep;\r\n", to: "discard;\r\n", wantFrom: "keep;\r\n", wantTo: "discard;\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, moved := MoveAutoReply(tt.from, tt.to)
			if from != tt.wantFrom || to != tt.wantTo || moved != tt.wantMoved {
				t.Fatalf("MoveAutoReply = %q, %q, %v; want %q, %q, %v", from, to, moved, tt.wantFrom, tt.wantTo, tt.wantMoved)
			}
		})
	}
}
