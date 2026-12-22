package inbound

import (
	"strings"
	"testing"
)

func TestParseMultipartQuotedPrintableAndReplyTrim(t *testing.T) {
	raw := "From: =?utf-8?q?Jos=C3=A9?= <jose@corp.example>\r\n" +
		"Subject: Re: [INC-000042] Printer on 3rd floor\r\n" +
		"Message-ID: <abc@corp.example>\r\n" +
		"In-Reply-To: <ticket-01a23c58-029c-7140-9013-3d87a99442b8@example.com>\r\n" +
		"Authentication-Results: mx.example.com; dmarc=pass header.from=corp.example\r\n" +
		"Content-Type: multipart/alternative; boundary=BB\r\n\r\n" +
		"--BB\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"Thanks, that fixed it =E2=9C=94\r\n\r\nOn Mon, 3 Dec 2026 at 10:00, Support <support@example.com> wrote:\r\n> Try turning it off\r\n" +
		"--BB\r\nContent-Type: text/html\r\n\r\n<p>html version</p>\r\n--BB--\r\n"
	m, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if m.From.Address != "jose@corp.example" || m.From.Name != "José" {
		t.Fatalf("from %+v", m.From)
	}
	if got := TrimReply(m.Text); got != "Thanks, that fixed it ✔" {
		t.Fatalf("trimmed %q", got)
	}
	if m.TicketRef() != "01a23c58-029c-7140-9013-3d87a99442b8" {
		t.Fatalf("thread header should win: %q", m.TicketRef())
	}
	if m.Title() != "Printer on 3rd floor" {
		t.Fatalf("title %q", m.Title())
	}
	if !m.Authenticated() || m.Automated() {
		t.Fatal("auth/automated misjudged")
	}
}

func TestSubjectRefBase64AndHTMLOnly(t *testing.T) {
	raw := "From: a@b.example\r\nSubject: [inc-7] help\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		"PHA+SGVsbG88YnI+d29ybGQ8L3A+PHNjcmlwdD5ldmlsKCk8L3NjcmlwdD4=\r\n"
	m, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if m.TicketRef() != "INC-7" {
		t.Fatalf("ref %q", m.TicketRef())
	}
	if strings.Contains(m.Text, "evil") || !strings.Contains(m.Text, "Hello") || strings.Contains(m.Text, "<") {
		t.Fatalf("html not reduced to text: %q", m.Text)
	}
}

func TestTrimReplyStyles(t *testing.T) {
	cases := map[string]string{
		"Yes please.\n\n-- \nJo Smith\nCEO":                                          "Yes please.",
		"Done.\n\n-----Original Message-----\nFrom: x\nSent: y":                      "Done.",
		"Fixed.\n\nFrom: Support <s@x>\nSent: Monday\nTo: me\nSubject: hi\n\nquoted": "Fixed.",
		"> only quoted text":                   "> only quoted text", // never return empty
		"Line one\n> inline quote\nline three": "Line one\n> inline quote\nline three",
		"Reply\nOn Tue, 1 Jan 2030 at 09:00, Someone Long <someone@example.com>\nwrote:\n> hi": "Reply",
	}
	for in, want := range cases {
		if got := TrimReply(in); got != want {
			t.Errorf("TrimReply(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuthenticationAndAutomation(t *testing.T) {
	mk := func(from, ar, extra string) *Message {
		m, err := Parse([]byte("From: " + from + "\r\nSubject: x\r\n" + ar + extra + "\r\nplain"))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if mk("a@corp.example", "", "").Authenticated() {
		t.Fatal("no Authentication-Results must not authenticate")
	}
	if !mk("a@corp.example", "Authentication-Results: mx; dkim=pass header.d=corp.example\r\n", "").Authenticated() {
		t.Fatal("aligned dkim should pass")
	}
	if mk("ceo@corp.example", "Authentication-Results: mx; dkim=pass header.d=evil.example; spf=pass\r\n", "").Authenticated() {
		t.Fatal("dkim by another domain must not authenticate the From domain")
	}
	if mk("a@corp.example", "Authentication-Results: mx; dmarc=fail\r\n", "").Authenticated() {
		t.Fatal("dmarc fail")
	}
	for _, extra := range []string{"Auto-Submitted: auto-replied\r\n", "Precedence: bulk\r\n"} {
		if !mk("a@corp.example", "", extra).Automated() {
			t.Fatalf("%q should be automated", extra)
		}
	}
	if mk("a@corp.example", "", "Auto-Submitted: no\r\n").Automated() {
		t.Fatal("Auto-Submitted: no is a human")
	}
	if !mk("MAILER-DAEMON@x.example", "", "").Automated() {
		t.Fatal("bounce")
	}
	if _, err := Parse([]byte("Subject: x\r\n\r\nno sender")); err == nil {
		t.Fatal("missing From must fail")
	}
}

// Only what the receiving server itself reports may vouch for the sender.
func TestForgedAuthenticationResults(t *testing.T) {
	const from = "From: ceo@corp.example\r\n"
	fail := "Authentication-Results: mx.example.com; dmarc=fail header.from=corp.example"
	for name, headers := range map[string]string{
		"a second header, sent with the message": from + fail + "\r\nAuthentication-Results: mx.example.com; dmarc=pass header.from=corp.example\r\n",
		"inside a comment":                       from + fail + " (policy; dmarc=pass header.from=corp.example)\r\n",
		"inside a nested comment":                from + fail + " (a (b) ; dmarc=pass)\r\n",
		"inside a quoted string":                 from + "Authentication-Results: mx; spf=pass smtp.mailfrom=\"x; dmarc=pass\"@evil.example\r\n",
		"an escaped quote":                       from + "Authentication-Results: mx; spf=pass smtp.mailfrom=\"x\\\"; dmarc=pass\"@evil.example\r\n",
		"as another method's property":           from + "Authentication-Results: mx; spf=pass smtp.mailfrom=dmarc=pass@evil.example\r\n",
		"for another domain":                     from + "Authentication-Results: mx; dmarc=pass header.from=evil.example\r\n",
		"dkim signed by a lookalike":             from + "Authentication-Results: mx; dkim=pass header.d=notcorp.example\r\n",
	} {
		m, err := Parse([]byte(headers + "Subject: x\r\n\r\nplain"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Authenticated() {
			t.Errorf("%s: must not authenticate", name)
		}
	}
	for name, ar := range map[string]string{
		"dmarc with a comment": "mx; spf=fail (no) smtp.mailfrom=x@y; dmarc=pass (p=REJECT sp=NONE) header.from=corp.example",
		"parent domain":        "mx; dmarc=pass header.from=example",
		"dkim identity":        "mx; dkim=pass header.i=@corp.example header.s=s1",
		"dkim after a failure": "mx; dkim=fail header.d=list.example; dkim = pass header.d=corp.example",
	} {
		m, err := Parse([]byte(from + "Authentication-Results: " + ar + "\r\nSubject: x\r\n\r\nplain"))
		if err != nil {
			t.Fatal(err)
		}
		if !m.Authenticated() {
			t.Errorf("%s: should authenticate", name)
		}
	}
	if _, err := Parse([]byte(from + "From: other@evil.example\r\nSubject: x\r\n\r\nplain")); err == nil {
		t.Error("two From headers must be refused")
	}
}
