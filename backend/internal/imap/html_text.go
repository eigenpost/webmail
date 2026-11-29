package imap

import (
	"html"
	"regexp"
	"strings"
)

var (
	// htmlBreakPattern matches the tags that end a line or a block, so a
	// whole body keeps its paragraphs where a preview collapses them.
	htmlBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>|</?(p|div|li|ul|ol|tr|table|h[1-6]|blockquote|pre|hr|section|article|header|footer)\b[^>]*>`)
	// htmlTitlePattern drops a <title> outside <head>, which a sloppy
	// template can leave in the body.
	htmlTitlePattern = regexp.MustCompile(`(?is)<title[^>]*>.*?</title>`)
	// lineSpacePattern is a run of spaces and tabs inside one line.
	lineSpacePattern = regexp.MustCompile(`[ \t\f\v\x{00a0}]+`)
	// blankLinesPattern is three or more line ends with only space between.
	blankLinesPattern = regexp.MustCompile(`\n(\s*\n){2,}`)
)

// HTMLToText returns the readable text of a whole HTML body, the way the
// previews read it but keeping line and paragraph breaks: the head,
// scripts, styles, comments and every tag are dropped, so no markup,
// script or remote image (an <img> is a tag, its address an attribute)
// survives, and entities are decoded.
func HTMLToText(s string) string {
	s = htmlCommentPattern.ReplaceAllString(s, " ")
	s = htmlHeadPattern.ReplaceAllString(s, " ")
	s = htmlScriptPattern.ReplaceAllString(s, " ")
	s = htmlStylePattern.ReplaceAllString(s, " ")
	s = htmlTitlePattern.ReplaceAllString(s, " ")
	s = htmlUnclosedBlockPattern.ReplaceAllString(s, " ")
	// Line ends in the source are only layout; the tags say where lines end.
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	s = htmlBreakPattern.ReplaceAllString(s, "\n")
	s = htmlTagPattern.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(lineSpacePattern.ReplaceAllString(line, " "))
	}
	s = strings.Join(lines, "\n")
	s = blankLinesPattern.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}
