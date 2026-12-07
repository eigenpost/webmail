package imap

import "testing"

// The HTML-to-text vectors of the compose contract, which a signature's
// HTML goes through for a plain-text draft, plus what a whole body needs.
func TestHTMLToText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ html, want string }{
		{`<p>Hi</p><p>Bye</p>`, "Hi\n\nBye"},
		{`<p>a<br>b</p>`, "a\nb"},
		{`<p><strong>x</strong> <em>y</em> <u>z</u></p>`, "x y z"},
		{`<ul><li>a</li><li>b</li></ul>`, "- a\n- b"},
		{`<ol><li>a</li><li>b</li></ol>`, "1. a\n2. b"},
		{`<ul><li>a<ul><li>b</li></ul></li></ul>`, "- a\n  - b"},
		{`<p><a href="https://example.com">site</a></p>`, "site <https://example.com>"},
		{`<p><a href="https://example.com">https://example.com</a></p>`, "https://example.com"},
		{`<blockquote><p>q</p><p>r</p></blockquote>`, "> q\n>\n> r"},
		{`<p>Alice</p>`, "Alice"},
		{`<p>&lt;tag&gt; &amp;</p>`, "<tag> &"},
		{`<blockquote><table><tr><td>A</td><td>B</td></tr></table></blockquote>`, "> A B"},

		{`<p>Before</p><ul><li>a</li></ul><p>After</p>`, "Before\n\n- a\n\nAfter"},
		{`<p>x</p><blockquote><p>q</p></blockquote><p>y</p>`, "x\n\n> q\n\ny"},
		{`<blockquote>a<blockquote>b</blockquote></blockquote>`, "> a\n>> b"},
		{`<p><a href="https://example.com/?a=1&amp;b=2">go</a></p>`, "go <https://example.com/?a=1&b=2>"},
		{`<a href="mailto:bob@example.org">bob@example.org</a>`, "bob@example.org"},
		{`<a href="javascript:steal()">x</a>`, "x"},
		{"<p>a\x03b</p>", "ab"},
		{`<html><head><title>t</title></head><body><p>Hello <b>Alice</b></p><script>steal()</script><p>Bye</p></body></html>`, "Hello Alice\n\nBye"},
	} {
		if got := HTMLToText(tt.html); got != tt.want {
			t.Errorf("HTMLToText(%q) = %q, want %q", tt.html, got, tt.want)
		}
	}
}
