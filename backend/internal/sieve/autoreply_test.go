package sieve

import (
	"strings"
	"testing"
)

// The second row of contracts/essentials.md's block table: the block goes
// after the script's require line, before its rules.
func TestInsertAutoReplyAfterRequire(t *testing.T) {
	head := "require [\"fileinto\"];\r\n"
	rules := "if header :contains \"subject\" \"x\" { fileinto \"X\"; }"
	a := AutoReply{On: true, Subject: "Away", Body: "He said \"hi\"\\ ok", Days: 7}
	block, err := AutoReplyBlock(a, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	got := InsertAutoReply(head+rules, block)
	if got != head+block+rules {
		t.Fatalf("script =\n%s", got)
	}
	if !strings.Contains(block, `"He said \"hi\"\\ ok";`) {
		t.Errorf("body not escaped:\n%s", block)
	}
	back, ok := ParseAutoReply(got)
	if !ok || back != a {
		t.Errorf("ParseAutoReply = %+v, %v; want %+v", back, ok, a)
	}
	if RemoveAutoReply(got) != head+rules {
		t.Errorf("RemoveAutoReply = %q", RemoveAutoReply(got))
	}
}
