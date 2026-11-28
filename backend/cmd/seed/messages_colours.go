package main

// Mail that brings its own colours (`-only=colours`), for checking dark mode: an Outlook reply
// with Word's styles, a signature colour and a shaded table; a Gmail message with a coloured font,
// a highlight and a quoted reply; a newsletter with a dark header band, a light hero, a blue
// button, a bordered card, a section over a background image and a grey footer; and notices in
// pale tints with dark text of the same hue. Like the other -only sets it just appends.

import (
	"bytes"
	"time"
)

func messagesColours(now time.Time) []seededMessage {
	at := func(minutesAgo int) string {
		return rfc2822Date(now.Add(-time.Duration(minutesAgo) * time.Minute))
	}
	return []seededMessage{
		{folder: "INBOX", raw: htmlMessageColours(at(40), "Outlook reply with a shaded table", "outlook", outlookColours)},
		{folder: "INBOX", raw: htmlMessageColours(at(30), "Gmail note with a highlight", "gmail", gmailColours)},
		{folder: "INBOX", raw: htmlMessageColours(at(20), "Newsletter with a dark header", "newsletter", newsletterColours)},
		{folder: "INBOX", raw: htmlMessageColours(at(10), "Notices in tints", "notices", noticeColours)},
	}
}

func htmlMessageColours(date, subject, id, html string) []byte {
	var buf bytes.Buffer
	buf.WriteString("From: Alice <alice@example.com>" + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: " + subject + crlf)
	buf.WriteString("Date: " + date + crlf)
	buf.WriteString("Message-ID: <colours-" + id + "@example.com>" + crlf)
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf)
	buf.WriteString("Content-Transfer-Encoding: quoted-printable" + crlf)
	buf.WriteString(crlf)
	buf.WriteString(quotedPrintableString(html))
	return buf.Bytes()
}

const outlookColours = `<html xmlns:o="urn:schemas-microsoft-com:office:office"><head><meta charset="utf-8">
<style>p.MsoNormal, li.MsoNormal, div.MsoNormal {margin:0cm; font-size:11.0pt; font-family:"Calibri",sans-serif;}
a:link, span.MsoHyperlink {color:#0563C1; text-decoration:underline;}
span.EmailStyle17 {font-family:"Calibri",sans-serif; color:windowtext;}
div.WordSection1 {page:WordSection1;}</style></head>
<body lang="EN-US" link="#0563C1" vlink="#954F72" style="word-wrap:break-word">
<div class="WordSection1">
<p class="MsoNormal">Hi Bob,</p><p class="MsoNormal">&nbsp;</p>
<p class="MsoNormal">The figures for the quarter are below. The <span style="background:yellow">highlighted</span> row needs your sign-off.</p>
<p class="MsoNormal">&nbsp;</p>
<table class="MsoTable15Grid4Accent1" border="1" cellspacing="0" cellpadding="0" style="border-collapse:collapse;border:none">
<tr><td style="border:solid #4472C4 1.0pt;background:#4472C4;padding:0 5.4pt"><p class="MsoNormal"><b><span style="color:white">Region</span></b></p></td>
<td style="border:solid #4472C4 1.0pt;background:#4472C4;padding:0 5.4pt"><p class="MsoNormal"><b><span style="color:white">Total</span></b></p></td></tr>
<tr><td style="border:solid #8EAADB 1.0pt;background:#D9E2F3;padding:0 5.4pt"><p class="MsoNormal">North</p></td>
<td style="border:solid #8EAADB 1.0pt;background:#D9E2F3;padding:0 5.4pt"><p class="MsoNormal">1,200</p></td></tr>
<tr><td style="border:solid #8EAADB 1.0pt;padding:0 5.4pt"><p class="MsoNormal">South</p></td>
<td style="border:solid #8EAADB 1.0pt;padding:0 5.4pt"><p class="MsoNormal"><span style="color:#C00000">-300</span></p></td></tr>
</table>
<p class="MsoNormal">&nbsp;</p>
<p class="MsoNormal"><b><span style="color:#1F3864">Alice Example</span></b></p>
<p class="MsoNormal"><span style="font-size:9.0pt;color:#7F7F7F">Finance | Example Ltd | <a href="https://example.com">example.com</a></span></p>
<p class="MsoNormal">&nbsp;</p>
<div style="border:none;border-top:solid #E1E1E1 1.0pt;padding:3.0pt 0cm 0cm 0cm">
<p class="MsoNormal"><b>From:</b> Bob &lt;bob@example.org&gt;<br><b>Sent:</b> Monday<br><b>Subject:</b> Quarter</p></div>
<p class="MsoNormal">&nbsp;</p><p class="MsoNormal">Could you send the figures?</p>
</div></body></html>`

const gmailColours = `<div dir="ltr"><div>Hi Bob,</div><div><br></div>
<div>The venue changed: <font color="#ff0000"><b>Room 4</b></font>, not Room 2. And <span style="background-color:rgb(255,255,0)">bring the badge</span>.</div>
<div><br></div><div>Thanks,</div>
<div><div dir="ltr" class="gmail_signature"><div dir="ltr"><font color="#888888">Alice<br>Events, Example Org</font></div></div></div>
<br><div class="gmail_quote"><div dir="ltr" class="gmail_attr">On Mon, Bob &lt;<a href="mailto:bob@example.org">bob@example.org</a>&gt; wrote:<br></div>
<blockquote class="gmail_quote" style="margin:0px 0px 0px 0.8ex;border-left:1px solid rgb(204,204,204);padding-left:1ex">
<div dir="ltr">Where is it this time?</div></blockquote></div></div>`

const newsletterColours = `<!DOCTYPE html><html><head><meta charset="utf-8">
<style>.btn{background:#0071e3;color:#ffffff;padding:12px 20px;border-radius:6px;text-decoration:none;display:inline-block}</style></head>
<body style="margin:0;background:#f2f2f2">
<table width="600" align="center" cellpadding="0" cellspacing="0" style="background:#ffffff">
<tr><td style="background:#111111;color:#ffffff;padding:20px;font:bold 20px sans-serif">Example Weekly</td></tr>
<tr><td style="background:#f4f4f4;padding:24px;font-family:sans-serif;color:#222">
<h1 style="margin:0 0 8px;color:#111">Three things this week</h1>
<p style="color:#555">Short notes on mail, folders and filters.</p>
<a class="btn" href="https://example.com/read">Read the issue</a></td></tr>
<tr><td style="padding:24px;font-family:sans-serif">
<div style="border:1px solid #dddddd;border-radius:8px;padding:16px"><h2 style="margin:0;color:#0b6e4f">Folders that work</h2>
<p style="color:#333">Keep the inbox for what still needs you.</p></div></td></tr>
<tr><td style="background-image:linear-gradient(#2a4d69,#14283a);background-color:#2a4d69;color:#ffffff;padding:24px;font-family:sans-serif">Over a gradient: stays as sent.</td></tr>
<tr><td style="background:#eeeeee;color:#999999;padding:16px;font:12px sans-serif">You get this because you asked to. <a href="https://example.com/unsubscribe" style="color:#999999">Unsubscribe</a></td></tr>
</table></body></html>`

const noticeColours = `<div style="font-family:sans-serif">
<div style="background:#fff3cd;color:#856404;border:1px solid #ffeeba;padding:12px;border-radius:4px">Your trial ends in 3 days.</div><br>
<div style="background:#d4edda;color:#155724;border:1px solid #c3e6cb;padding:12px;border-radius:4px">Payment received.</div><br>
<div style="background:#f8d7da;color:#721c24;border:1px solid #f5c6cb;padding:12px;border-radius:4px">The card was declined.</div><br>
<p style="color:#6c757d">Questions? Reply to this mail.</p></div>`
