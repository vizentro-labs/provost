// Package inbound parses incoming email for the email-to-ticket endpoint. It is
// pure (no I/O) so the tricky parts, MIME decoding, reply trimming and sender
// authentication, are unit-testable.
package inbound

import (
	"bytes"
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxBody = 100000 // matches the ticket comment limit

type Message struct {
	From          *mail.Address
	Subject       string
	Text          string
	MessageID     string
	InReplyTo     []string
	References    []string
	AutoSubmitted string
	Precedence    string
	AuthResults   string
}

var ErrNoSender = errors.New("message has no valid From address")

// Parse reads a raw RFC 5322 message.
func Parse(raw []byte) (*Message, error) {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	out := &Message{
		Subject:       decodeHeader(m.Header.Get("Subject")),
		MessageID:     strings.TrimSpace(m.Header.Get("Message-Id")),
		AutoSubmitted: strings.ToLower(strings.TrimSpace(m.Header.Get("Auto-Submitted"))),
		Precedence:    strings.ToLower(strings.TrimSpace(m.Header.Get("Precedence"))),
		AuthResults:   strings.Join(m.Header["Authentication-Results"], "; "),
		InReplyTo:     msgIDs(m.Header.Get("In-Reply-To")),
		References:    msgIDs(m.Header.Get("References")),
	}
	if a, err := mail.ParseAddress(m.Header.Get("From")); err == nil {
		out.From = a
	} else {
		return nil, ErrNoSender
	}
	out.Text = bodyText(headerFn(m.Header), m.Body)
	return out, nil
}

func headerFn(h mail.Header) func(string) string { return func(k string) string { return h.Get(k) } }

func decodeHeader(s string) string {
	d := new(mime.WordDecoder)
	if v, err := d.DecodeHeader(s); err == nil {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(s)
}

var idRe = regexp.MustCompile(`<[^<>\s]+>`)

func msgIDs(s string) []string { return idRe.FindAllString(s, -1) }

// IDs extracts <message-id> tokens from a header value.
func IDs(s string) []string { return msgIDs(s) }

// Settings are a workspace's email-to-ticket switches.
type Settings struct {
	Enabled, AutoCreate, RequireAuth bool
	DefaultKind                      string
}

// bodyText returns the best plain-text rendering of an entity.
func bodyText(get func(string) string, body io.Reader) string {
	ct, params, err := mime.ParseMediaType(get("Content-Type"))
	if err != nil || ct == "" {
		ct = "text/plain"
	}
	enc := strings.ToLower(strings.TrimSpace(get("Content-Transfer-Encoding")))
	switch {
	case strings.HasPrefix(ct, "multipart/"):
		mr := multipart.NewReader(io.LimitReader(body, 5<<20), params["boundary"])
		var plain, htm string
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			if cd := p.Header.Get("Content-Disposition"); strings.HasPrefix(strings.ToLower(cd), "attachment") {
				continue
			}
			t := bodyText(func(k string) string { return p.Header.Get(k) }, p)
			pct, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
			switch {
			case strings.HasPrefix(pct, "multipart/"):
				if plain == "" {
					plain = t
				}
			case pct == "text/html":
				if htm == "" {
					htm = t
				}
			case pct == "text/plain" || pct == "":
				if plain == "" {
					plain = t
				}
			}
		}
		if plain != "" {
			return plain
		}
		return htm
	case ct == "text/plain":
		return decodeText(body, enc, params["charset"])
	case ct == "text/html":
		return htmlToText(decodeText(body, enc, params["charset"]))
	}
	return ""
}

func decodeText(r io.Reader, enc, charset string) string {
	r = io.LimitReader(r, 2<<20)
	switch enc {
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, &stripNL{r})
	}
	b, _ := io.ReadAll(r)
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "windows-1252", "us-ascii":
		if !utf8.Valid(b) {
			rs := make([]rune, len(b))
			for i, c := range b {
				rs[i] = rune(c)
			}
			return string(rs)
		}
	}
	return strings.ToValidUTF8(string(b), "�")
}

// stripNL drops CR/LF from base64 text so line-wrapped bodies decode.
type stripNL struct{ r io.Reader }

func (s *stripNL) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	j := 0
	for i := 0; i < n; i++ {
		if p[i] != '\r' && p[i] != '\n' {
			p[j] = p[i]
			j++
		}
	}
	return j, err
}

var (
	tagRe    = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	brRe     = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/tr|/li)\s*/?>`)
	anyTagRe = regexp.MustCompile(`<[^>]*>`)
	blankRe  = regexp.MustCompile(`\n{3,}`)
)

// htmlToText is a deliberately crude fallback for HTML-only mail.
func htmlToText(s string) string {
	s = tagRe.ReplaceAllString(s, "")
	s = brRe.ReplaceAllString(s, "\n")
	s = anyTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return blankRe.ReplaceAllString(strings.TrimSpace(s), "\n\n")
}

var (
	wroteRe    = regexp.MustCompile(`(?i)^(on .{5,200} wrote:|le .{5,200} a écrit\s?:|am .{5,200} schrieb .*:)\s*$`)
	origMsgRe  = regexp.MustCompile(`(?i)^-{2,}\s*(original message|forwarded message)\s*-{2,}\s*$|^_{20,}$`)
	fromHdrRe  = regexp.MustCompile(`(?i)^(from|von|de):\s.+`)
	sentHdrRe  = regexp.MustCompile(`(?i)^(sent|date|gesendet|envoyé):\s.+`)
	sigDelimRe = regexp.MustCompile(`^-- ?$`)
)

// TrimReply cuts quoted history and signatures so a reply becomes just the new
// text. It errs towards keeping text: if nothing would remain, the original is
// returned.
func TrimReply(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	cut := len(lines)
	for i, l := range lines {
		t := strings.TrimRight(l, " \t")
		if wroteRe.MatchString(strings.TrimSpace(t)) || origMsgRe.MatchString(strings.TrimSpace(t)) || sigDelimRe.MatchString(t) {
			cut = i
			break
		}
		// Outlook style: "From: ..." followed within two lines by "Sent:/Date:".
		if fromHdrRe.MatchString(t) {
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				if sentHdrRe.MatchString(strings.TrimRight(lines[j], " \t")) {
					cut = i
					break
				}
			}
			if cut == i {
				break
			}
		}
		// "On Mon, X wrote:" wrapped over two lines.
		if i+1 < len(lines) && strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), "on ") && wroteRe.MatchString(strings.TrimSpace(t)+" "+strings.TrimSpace(lines[i+1])) {
			cut = i
			break
		}
	}
	kept := lines[:cut]
	for len(kept) > 0 && (strings.TrimSpace(kept[len(kept)-1]) == "" || strings.HasPrefix(strings.TrimSpace(kept[len(kept)-1]), ">")) {
		kept = kept[:len(kept)-1]
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if out == "" {
		out = strings.TrimSpace(text)
	}
	if len(out) > maxBody {
		out = strings.ToValidUTF8(out[:maxBody], "")
	}
	return out
}

var (
	refRe    = regexp.MustCompile(`(?i)\[((?:INC|REQ|PRB|CHG)-\d{1,12})\]`)
	threadRe = regexp.MustCompile(`(?i)<ticket-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})@`)
	prefixRe = regexp.MustCompile(`(?i)^\s*((re|fwd?|aw|wg|sv|tr)\s*:\s*)+`)
)

// TicketRef finds the ticket a message belongs to: first our own thread
// Message-ID in In-Reply-To/References (hard to forge blindly), then a
// "[INC-000123]" tag in the subject. It returns "" for a new conversation.
func (m *Message) TicketRef() string {
	for _, id := range append(append([]string{}, m.InReplyTo...), m.References...) {
		if g := threadRe.FindStringSubmatch(id); g != nil {
			return g[1]
		}
	}
	if g := refRe.FindStringSubmatch(m.Subject); g != nil {
		return strings.ToUpper(g[1])
	}
	return ""
}

// Title is the subject without reply prefixes or ticket tags.
func (m *Message) Title() string {
	t := prefixRe.ReplaceAllString(m.Subject, "")
	t = strings.TrimSpace(refRe.ReplaceAllString(t, ""))
	if t == "" {
		t = "(no subject)"
	}
	if r := []rune(t); len(r) > 200 {
		t = string(r[:200])
	}
	return t
}

// Automated reports whether the message looks machine-generated (bounces,
// vacation replies, mailing lists), which must never create tickets or the two
// systems would reply to each other forever.
func (m *Message) Automated() bool {
	if m.AutoSubmitted != "" && m.AutoSubmitted != "no" {
		return true
	}
	switch m.Precedence {
	case "bulk", "junk", "list", "auto_reply":
		return true
	}
	local := strings.ToLower(m.From.Address)
	return strings.HasPrefix(local, "mailer-daemon@") || strings.HasPrefix(local, "postmaster@") || strings.HasPrefix(local, "no-reply@") || strings.HasPrefix(local, "noreply@")
}

var (
	dmarcPass = regexp.MustCompile(`(?i)\bdmarc=pass\b`)
	dkimPass  = regexp.MustCompile(`(?i)\bdkim=pass\b[^;]*?header\.(?:d|i)=@?([A-Za-z0-9.\-]+)`)
)

// Authenticated reports whether the Authentication-Results header (added by
// the receiving mail server, not by the sender) shows the From domain passed
// DMARC, or a DKIM signature by that domain or its parent. The caller of the
// inbound endpoint is trusted to supply this header from its own MTA.
func (m *Message) Authenticated() bool {
	if m.AuthResults == "" || m.From == nil {
		return false
	}
	if dmarcPass.MatchString(m.AuthResults) {
		return true
	}
	at := strings.LastIndex(m.From.Address, "@")
	if at < 0 {
		return false
	}
	from := strings.ToLower(m.From.Address[at+1:])
	for _, g := range dkimPass.FindAllStringSubmatch(m.AuthResults, -1) {
		d := strings.ToLower(strings.TrimPrefix(g[1], "@"))
		if d == from || strings.HasSuffix(from, "."+d) || strings.HasSuffix(d, "."+from) {
			return true
		}
	}
	return false
}
