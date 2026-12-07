package main

// Mixed-direction test mail for localization (`-only=035`): Arabic subjects with
// English names and numbers in them, Arabic plain-text and HTML bodies, an Arabic
// display name on a Latin address, a body alternating English and Arabic, and a
// thread whose reply switches language. Right-to-left text next to left-to-right
// runs is where list rows, headers and the reader go wrong, so each message puts
// one such mix in a different place. Like the other -only sets it just appends;
// a rerun adds a second copy.

import (
	"bytes"
	"fmt"
	"mime"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

// messages035 returns the mixed-direction test messages for INBOX, oldest first.
func messages035(now time.Time) []seededMessage {
	at := func(minutesAgo int) string {
		return rfc2822Date(now.Add(-time.Duration(minutesAgo) * time.Minute))
	}
	seen := []imap.Flag{imap.FlagSeen}
	return []seededMessage{
		{folder: "INBOX", raw: arabicSubjectMessage(at(80), 0)},
		{folder: "INBOX", raw: arabicSubjectMessage(at(75), 1)},
		{folder: "INBOX", raw: arabicSubjectMessage(at(70), 2)},
		{folder: "INBOX", raw: arabicPlainMessage(at(60))},
		{folder: "INBOX", raw: arabicHTMLMessage(at(50))},
		{folder: "INBOX", raw: arabicSenderMessage(at(40))},
		{folder: "INBOX", raw: alternatingMessage(at(30))},
		{folder: "INBOX", flags: seen, raw: replyChainMessage(at(20), 0)},
		{folder: "INBOX", raw: replyChainMessage(at(10), 1)},
	}
}

// encodeHeader035 encodes a header value as RFC 2047 words when it is not plain
// ASCII. The mime package splits long text into several words of at most 75
// characters on whole characters, which a single hand-made word would not.
func encodeHeader035(s string) string {
	return mime.BEncoding.Encode("utf-8", s)
}

// mailbox035 is a From/To mailbox with an encoded display name and a Latin address.
func mailbox035(name, address string) string {
	return encodeHeader035(name) + " <" + address + ">"
}

// textPart035 is a quoted-printable UTF-8 part: its Content-Type and transfer
// encoding headers, a blank line, then the encoded body.
func textPart035(subtype, body string) string {
	return "Content-Type: text/" + subtype + "; charset=utf-8" + crlf +
		"Content-Transfer-Encoding: quoted-printable" + crlf +
		crlf +
		quotedPrintableString(strings.ReplaceAll(body, "\n", crlf))
}

// singlePart035 builds a one-part message from headers and a quoted-printable body.
func singlePart035(headers []header, subtype, body string) []byte {
	var buf bytes.Buffer
	for _, h := range headers {
		buf.WriteString(h.key + ": " + h.value + crlf)
	}
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString(textPart035(subtype, body))
	return buf.Bytes()
}

var arabicSubjects035 = []struct{ from, address, subject, body string }{
	{
		"Example Store", "orders@example.com",
		"طلبك رقم 48213 من Example Store قيد الشحن",
		"تم شحن طلبك رقم 48213 ويصل خلال 3 أيام عمل.\n",
	},
	{
		"Alice Example", "alice@example.org",
		"دعوة: اجتماع Project Atlas يوم 14 مارس الساعة 10:30",
		"نلتقي في القاعة 2 لمراجعة خطة Project Atlas للربع الثاني.\n",
	},
	{
		"Eigenpost Team", "team@example.com",
		"إصدار Eigenpost 2.4 متاح الآن مع 3 ميزات جديدة",
		"يضيف الإصدار 2.4 دعم اللغة العربية والكتابة من اليمين إلى اليسار.\n",
	},
}

// arabicSubjectMessage is the i-th short message whose subject runs right to left
// around English names and numbers.
func arabicSubjectMessage(date string, i int) []byte {
	m := arabicSubjects035[i]
	return singlePart035([]header{
		{"From", mailbox035(m.from, m.address)},
		{"To", "test@example.com"},
		{"Subject", encodeHeader035(m.subject)},
		{"Date", date},
		{"Message-ID", fmt.Sprintf("<subject-%d-035@example.com>", i)},
	}, "plain", m.body)
}

// arabicPlainMessage is a several-paragraph Arabic text body with a link and a
// number inside the sentences, so they sit in the middle of right-to-left lines.
func arabicPlainMessage(date string) []byte {
	body := "مرحباً،\n\n" +
		"نود إعلامك بأن صيانة الخادم ستبدأ يوم الخميس وتستمر قرابة 90 دقيقة. " +
		"خلال هذه الفترة قد يتأخر وصول الرسائل الجديدة.\n\n" +
		"يمكنك متابعة حالة الصيانة على الرابط https://status.example.com/maintenance/2026 " +
		"وسننشر هناك أي تحديث فور صدوره.\n\n" +
		"إذا واجهت مشكلة بعد انتهاء الصيانة، يرجى الرد على هذه الرسالة وذكر رقم التذكرة 7781.\n\n" +
		"مع التحية،\n" +
		"فريق الدعم\n"
	return singlePart035([]header{
		{"From", mailbox035("فريق الدعم", "support@example.com")},
		{"To", "test@example.com"},
		{"Subject", encodeHeader035("صيانة مجدولة للخادم")},
		{"Date", date},
		{"Message-ID", "<plain-035@example.com>"},
	}, "plain", body)
}

// arabicHTMLMessage is an Arabic newsletter whose markup sets dir="rtl" itself,
// with a plain-text alternative as mail apps send it.
func arabicHTMLMessage(date string) []byte {
	boundary := "RTL-BOUNDARY-035"
	text := "النشرة الأسبوعية\n\n" +
		"هذا الأسبوع: ثلاث مقالات جديدة عن تنظيم البريد، ونصائح لاستخدام المجلدات.\n"
	html := "<!DOCTYPE html>\n" +
		"<html lang=\"ar\" dir=\"rtl\"><head><meta charset=\"utf-8\"></head>\n" +
		"<body dir=\"rtl\" style=\"font-family: sans-serif;\">\n" +
		"<h1>النشرة الأسبوعية</h1>\n" +
		"<p>هذا الأسبوع: ثلاث مقالات جديدة عن تنظيم البريد، ونصائح لاستخدام المجلدات.</p>\n" +
		"<ul>\n" +
		"<li>كيف تبقي صندوق الوارد فارغاً في 10 دقائق يومياً</li>\n" +
		"<li>استخدام الفلاتر مع Sieve</li>\n" +
		"<li>اختصارات لوحة المفاتيح في Eigenpost</li>\n" +
		"</ul>\n" +
		"<p><a href=\"https://example.org/newsletter/42\">اقرأ العدد كاملاً</a></p>\n" +
		"</body></html>\n"

	var buf bytes.Buffer
	buf.WriteString("From: " + mailbox035("نشرة المثال", "newsletter@example.org") + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: " + encodeHeader035("النشرة الأسبوعية: العدد 42") + crlf)
	buf.WriteString("Date: " + date + crlf)
	buf.WriteString("Message-ID: <html-035@example.org>" + crlf)
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"" + crlf)
	buf.WriteString(crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString(textPart035("plain", text) + crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString(textPart035("html", html) + crlf)
	buf.WriteString("--" + boundary + "--" + crlf)
	return buf.Bytes()
}

// arabicSenderMessage is English mail from a sender whose display name is Arabic,
// so a right-to-left name sits beside a Latin address and an English subject.
func arabicSenderMessage(date string) []byte {
	return singlePart035([]header{
		{"From", mailbox035("سارة المثال", "sara@example.org")},
		{"To", "test@example.com"},
		{"Subject", "Slides for Thursday"},
		{"Date", date},
		{"Message-ID", "<sender-035@example.org>"},
	}, "plain", "Hi,\n\nThe slides for Thursday are ready. I'll share them before the call.\n\nSara\n")
}

// alternatingMessage switches direction paragraph by paragraph, as bilingual
// announcements do.
func alternatingMessage(date string) []byte {
	body := "Hello everyone,\n\n" +
		"مرحباً بالجميع،\n\n" +
		"The office will be closed on Sunday for the move to building 3.\n\n" +
		"سيُغلق المكتب يوم الأحد بسبب الانتقال إلى المبنى 3.\n\n" +
		"Please take your laptops home on Thursday.\n\n" +
		"يرجى أخذ أجهزة الحاسوب المحمولة إلى المنزل يوم الخميس.\n\n" +
		"Thanks / شكراً\n"
	return singlePart035([]header{
		{"From", "Office Example <office@example.com>"},
		{"To", "test@example.com"},
		{"Subject", encodeHeader035("Office move / انتقال المكتب")},
		{"Date", date},
		{"Message-ID", "<alternating-035@example.com>"},
	}, "plain", body)
}

func replyChainID(i int) string { return fmt.Sprintf("<delivery-%d-035@example.org>", i) }

// replyChainMessage is turn i of a two-message thread: an English question and
// an Arabic reply quoting it, so one conversation holds both directions.
func replyChainMessage(date string, i int) []byte {
	if i == 0 {
		return singlePart035([]header{
			{"From", "Alice Example <alice@example.org>"},
			{"To", "test@example.com, " + mailbox035("خالد المثال", "khalid@example.com")},
			{"Subject", "Delivery schedule"},
			{"Date", date},
			{"Message-ID", replyChainID(0)},
		}, "plain", "Hi Khalid,\n\nCan the 120 units arrive by the 20th?\n\nAlice\n")
	}
	body := "مرحباً Alice،\n\n" +
		"نعم، تصل الوحدات الـ 120 يوم 18 إن شاء الله.\n\n" +
		"خالد\n\n" +
		"> Hi Khalid,\n" +
		">\n" +
		"> Can the 120 units arrive by the 20th?\n" +
		">\n" +
		"> Alice\n"
	return singlePart035([]header{
		{"From", mailbox035("خالد المثال", "khalid@example.com")},
		{"To", "Alice Example <alice@example.org>, test@example.com"},
		{"Subject", "Re: Delivery schedule"},
		{"Date", date},
		{"Message-ID", replyChainID(1)},
		{"In-Reply-To", replyChainID(0)},
		{"References", replyChainID(0)},
	}, "plain", body)
}
