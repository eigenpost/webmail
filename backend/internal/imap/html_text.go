package imap

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	// htmlBreakPattern matches the tags that end a line or a block, so a
	// whole body keeps its paragraphs where a preview collapses them. Lists
	// and quotes have their own passes, as their lines carry a marker.
	htmlBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>|</?(p|div|tr|table|h[1-6]|pre|hr|section|article|header|footer)\b[^>]*>`)
	// htmlTitlePattern drops a <title> outside <head>, which a sloppy
	// template can leave in the body.
	htmlTitlePattern = regexp.MustCompile(`(?is)<title[^>]*>.*?</title>`)
	// htmlListPattern is a list or list item tag, open or close.
	htmlListPattern = regexp.MustCompile(`(?i)<(/?)(ul|ol|li)\b[^>]*>`)
	// htmlQuotePattern is a blockquote tag, open or close.
	htmlQuotePattern = regexp.MustCompile(`(?i)<(/?)blockquote\b[^>]*>`)
	// htmlLinkPattern is a link with an address and its text.
	htmlLinkPattern = regexp.MustCompile(`(?is)<a\b[^>]*?\bhref\s*=\s*(?:"([^"]*)"|'([^']*)')[^>]*>(.*?)</a\s*>`)
	// lineSpacePattern is a run of spaces and tabs inside one line.
	lineSpacePattern = regexp.MustCompile(`[ \t\f\v\x{00a0}]+`)
	// markerChars are the placeholders below; taken out of the input first
	// so a message can't forge them.
	markerChars = regexp.MustCompile("[\x01-\x06]")
)

// Placeholders that survive tag stripping, entity decoding and line
// trimming, put back once the lines are final.
const (
	indentMark     = "\x01" // two spaces of list nesting
	quoteOpenMark  = "\x03" // a line of its own: a quote starts
	quoteCloseMark = "\x04" // a line of its own: a quote ends
	angleOpenMark  = "\x05" // "<" around a link's address
	angleCloseMark = "\x06" // ">" around a link's address
)

// HTMLToText returns the readable text of a whole HTML body, the way the
// previews read it but keeping line and paragraph breaks: the head,
// scripts, styles, comments and every tag are dropped, so no markup,
// script or remote image (an <img> is a tag, its address an attribute)
// survives, and entities are decoded. Lists read "- a" and "1. a", nested
// two spaces deeper; quotes read "> q"; a link reads "text <address>",
// or just the address when that is its text.
func HTMLToText(s string) string {
	s = markerChars.ReplaceAllString(s, "")
	s = htmlCommentPattern.ReplaceAllString(s, " ")
	s = htmlHeadPattern.ReplaceAllString(s, " ")
	s = htmlScriptPattern.ReplaceAllString(s, " ")
	s = htmlStylePattern.ReplaceAllString(s, " ")
	s = htmlTitlePattern.ReplaceAllString(s, " ")
	s = htmlUnclosedBlockPattern.ReplaceAllString(s, " ")
	// Line ends in the source are only layout; the tags say where lines end.
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	s = htmlLinkPattern.ReplaceAllStringFunc(s, linkText)
	s = listText(s)
	s = htmlQuotePattern.ReplaceAllStringFunc(s, func(tag string) string {
		if strings.HasPrefix(tag, "</") {
			return "\n" + quoteCloseMark + "\n"
		}
		return "\n" + quoteOpenMark + "\n"
	})
	s = htmlBreakPattern.ReplaceAllString(s, "\n")
	s = htmlTagPattern.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return layoutLines(strings.Split(s, "\n"))
}

// linkText is one link as text: "text <address>" for a web or mail
// address unlike its text, else the text alone.
func linkText(link string) string {
	m := htmlLinkPattern.FindStringSubmatch(link)
	href, inner := m[1]+m[2], m[3]
	address := strings.TrimSpace(html.UnescapeString(href))
	text := strings.TrimSpace(lineSpacePattern.ReplaceAllString(html.UnescapeString(htmlTagPattern.ReplaceAllString(inner, " ")), " "))
	lower := strings.ToLower(address)
	web := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	mail := strings.HasPrefix(lower, "mailto:")
	switch {
	case !web && !mail, address == text, mail && address[len("mailto:"):] == text:
		return inner
	case text == "":
		return angleOpenMark + href + angleCloseMark
	}
	return inner + " " + angleOpenMark + href + angleCloseMark
}

// listText writes each list item on a line of its own with its marker,
// indented by nesting.
func listText(s string) string {
	type list struct {
		ordered bool
		n       int
	}
	var open []list
	return htmlListPattern.ReplaceAllStringFunc(s, func(tag string) string {
		m := htmlListPattern.FindStringSubmatch(tag)
		closing, name := m[1] == "/", strings.ToLower(m[2])
		switch {
		case name == "li" && closing:
			return ""
		case name == "li":
			if len(open) == 0 {
				return "\n- "
			}
			top := &open[len(open)-1]
			marker := "- "
			if top.ordered {
				top.n++
				marker = strconv.Itoa(top.n) + ". "
			}
			return "\n" + strings.Repeat(indentMark, len(open)-1) + marker
		case closing:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
			if len(open) == 0 {
				return "\n"
			}
			return ""
		}
		open = append(open, list{ordered: name == "ol"})
		if len(open) == 1 {
			return "\n"
		}
		return ""
	})
}

// layoutLines trims each line, keeps at most one blank line in a row, none
// at either end or at the edges of a quote, and writes the quote and list
// markers.
func layoutLines(lines []string) string {
	type line struct {
		depth int
		text  string
	}
	var out []line
	trimBlank := func() {
		for len(out) > 0 && out[len(out)-1].text == "" {
			out = out[:len(out)-1]
		}
	}
	depth := 0
	for _, raw := range lines {
		text := strings.TrimSpace(lineSpacePattern.ReplaceAllString(raw, " "))
		switch text {
		case quoteOpenMark:
			depth++
			continue
		case quoteCloseMark:
			trimBlank()
			if depth > 0 {
				depth--
			}
			continue
		}
		if text == "" {
			// Not at the start, after another blank, or as a quote's first line.
			if len(out) == 0 || out[len(out)-1].text == "" || out[len(out)-1].depth < depth {
				continue
			}
		}
		out = append(out, line{depth: depth, text: text})
	}
	trimBlank()

	put := strings.NewReplacer(indentMark, "  ", angleOpenMark, "<", angleCloseMark, ">", quoteOpenMark, "", quoteCloseMark, "")
	var b strings.Builder
	for i, l := range out {
		if i > 0 {
			b.WriteByte('\n')
		}
		prefix := strings.Repeat(">", l.depth)
		switch {
		case l.depth == 0:
			b.WriteString(put.Replace(l.text))
		case l.text == "":
			b.WriteString(prefix)
		default:
			b.WriteString(prefix + " " + put.Replace(l.text))
		}
	}
	return b.String()
}
