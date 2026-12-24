// Package message handles MIME locally and never retrieves remote content.
package message

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/sghanna/yhmcli/internal/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type part struct {
	h            textproto.MIMEHeader
	data         []byte
	children     []*part
	blindChanged bool
	incomplete   bool
	damaged      bool
	unsafeWrite  bool
}

const incompleteWarning = "A MIME part may be incomplete. Check the original message before relying on its contents."

var decoder = &mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
var refsRE = regexp.MustCompile(`<[^\x00-\x20\x7f<>]+>`)

func parse(raw []byte) (*part, error)                 { return parseDepth(raw, 0) }
func parseDepth(raw []byte, depth int) (*part, error) { return parseMode(raw, depth, false) }
func parseReadable(raw []byte) (*part, error)         { return parseMode(raw, 0, true) }
func parseMode(raw []byte, depth int, readable bool) (*part, error) {
	if depth > 50 {
		return nil, errors.New("MIME nesting too deep")
	}
	m, e := mail.ReadMessage(bytes.NewReader(raw))
	repaired := false
	if e != nil && readable {
		// Ignore malformed header lines only in the display path. Never repair outgoing mail.
		lines := bytes.SplitAfterSeq(raw, []byte("\n"))
		var clean bytes.Buffer
		headers := true
		for line := range lines {
			trimmed := bytes.TrimRight(line, "\r\n")
			if len(trimmed) == 0 {
				headers = false
			}
			if headers && len(trimmed) > 0 && trimmed[0] != ' ' && trimmed[0] != '\t' && !bytes.ContainsRune(trimmed, ':') {
				continue
			}
			clean.Write(line)
		}
		m, e = mail.ReadMessage(bytes.NewReader(clean.Bytes()))
		repaired = true
	}
	if e != nil || repaired && len(m.Header) == 0 {
		return nil, errors.New("Unable to parse message")
	}
	p := &part{h: textproto.MIMEHeader(m.Header), incomplete: repaired, damaged: repaired}
	p.data, e = io.ReadAll(m.Body)
	if e != nil {
		return nil, errors.New("Unable to read message")
	}
	var encoded []byte
	if readable && strings.EqualFold(p.h.Get("Content-Transfer-Encoding"), "base64") {
		encoded = append([]byte(nil), p.data...)
	}
	switch strings.ToLower(p.h.Get("Content-Transfer-Encoding")) {
	case "base64":
		p.data, e = decodeBase64(p.data)
	case "quoted-printable":
		// The multipart reader consumes the newline before a boundary.
		// A final soft break can therefore look like a truncated escape.
		// Keep the readable content and warn about the ambiguity.
		p.unsafeWrite = bytes.HasSuffix(bytes.TrimRight(p.data, " \t"), []byte("="))
		p.incomplete = p.incomplete || p.unsafeWrite
		p.data, e = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(p.data)))
	}
	if e != nil {
		if !readable {
			return nil, errors.New("Invalid MIME encoding")
		}
		if k, _ := p.kind(); k == "text/plain" || k == "text/html" {
			if strings.EqualFold(p.h.Get("Content-Transfer-Encoding"), "base64") {
				p.data, _ = io.ReadAll(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(encoded)))
			}
		} else {
			p.data = nil
		}
		p.incomplete = true
		p.damaged = true
		return p, nil
	}
	kind, params := p.kind()
	if strings.HasPrefix(kind, "multipart/") {
		if readable {
			return readMultipart(p, params["boundary"], depth)
		}
		r := multipart.NewReader(bytes.NewReader(p.data), params["boundary"])
		for {
			q, err := r.NextRawPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, errors.New("Invalid MIME multipart")
			}
			b, err := io.ReadAll(q)
			incomplete := errors.Is(err, io.ErrUnexpectedEOF)
			if err != nil && !incomplete {
				return nil, errors.New("Invalid MIME part")
			}
			child, err := parseMode(append(headerBytes(q.Header), b...), depth+1, readable)
			if err != nil {
				return nil, err
			}
			p.children = append(p.children, child)
			p.incomplete = p.incomplete || child.incomplete || incomplete
			// Recover an absent closing boundary only after preserving every byte
			// of the last part and successfully decoding its complete payload.
			if incomplete {
				break
			}
		}
	} else if isMessage(kind) {
		child, err := parseMode(p.data, depth+1, readable)
		if err != nil {
			if !readable {
				return nil, err
			}
			p.incomplete = true
			p.damaged = true
			p.data = nil
			return p, nil
		}
		p.children = []*part{child}
		p.incomplete = p.incomplete || child.incomplete
	}
	return p, nil
}

// Split only complete MIME delimiter lines, so a broken child header cannot
// prevent later siblings from being read. Strict outgoing parsing stays separate.
func readMultipart(p *part, boundary string, depth int) (*part, error) {
	if boundary == "" {
		p.incomplete, p.damaged = true, true
		return p, nil
	}
	marker := "--" + boundary
	var current bytes.Buffer
	started, closed := false, false
	appendChild := func(truncated bool) {
		raw := current.Bytes()
		if !truncated {
			raw = bytes.TrimSuffix(raw, []byte("\n"))
			raw = bytes.TrimSuffix(raw, []byte("\r"))
		}
		child, err := parseMode(raw, depth+1, true)
		if err != nil {
			child = &part{h: textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}}, damaged: true, incomplete: true}
		}
		child.incomplete = child.incomplete || truncated
		p.children = append(p.children, child)
		p.incomplete = p.incomplete || child.incomplete
		current.Reset()
	}
	for line := range bytes.SplitAfterSeq(p.data, []byte("\n")) {
		delimiter := string(bytes.TrimRight(line, "\r\n \t"))
		if delimiter == marker || delimiter == marker+"--" {
			if started {
				appendChild(false)
			}
			if delimiter == marker+"--" {
				closed = true
				break
			}
			started = true
		} else if started {
			current.Write(line)
		}
	}
	if !closed {
		if started {
			appendChild(true)
		}
		p.incomplete = true
	}
	if !started {
		p.damaged = true
		p.incomplete = true
	}
	return p, nil
}

// Accept MIME whitespace and omitted padding, but never return a decoded prefix
// when the input contains invalid alphabet, padding, or incomplete octets.
func decodeBase64(data []byte) ([]byte, error) {
	// parseDepth owns this buffer. Compact it without a second encoded copy.
	compact := data[:0]
	for _, c := range data {
		switch c {
		case ' ', '\t', '\r', '\n':
		default:
			compact = append(compact, c)
		}
	}
	enc := base64.RawStdEncoding
	if bytes.IndexByte(compact, '=') >= 0 {
		enc = base64.StdEncoding
	}
	decoded := make([]byte, enc.DecodedLen(len(compact)))
	n, err := enc.Decode(decoded, compact)
	if err != nil {
		return nil, err
	}
	return decoded[:n], nil
}

func (p *part) kind() (string, map[string]string) {
	k, params, e := mime.ParseMediaType(p.h.Get("Content-Type"))
	if (e != nil && !errors.Is(e, mime.ErrInvalidMediaParameter)) || k == "" {
		return "text/plain", map[string]string{}
	}
	if params == nil {
		params = map[string]string{}
	}
	return strings.ToLower(k), params
}
func (p *part) filename() string {
	_, d, _ := mime.ParseMediaType(p.h.Get("Content-Disposition"))
	if d["filename"] != "" {
		return decode(d["filename"])
	}
	_, v := p.kind()
	return decode(v["name"])
}
func (p *part) attachment() bool {
	k, _ := p.kind()
	d, _, _ := mime.ParseMediaType(p.h.Get("Content-Disposition"))
	return d == "attachment" || p.filename() != "" || isMessage(k) || (!strings.HasPrefix(k, "multipart/") && k != "text/plain" && k != "text/html")
}
func decode(s string) string {
	v, e := decoder.DecodeHeader(s)
	if e != nil {
		return s
	}
	return v
}
func headerBytes(h textproto.MIMEHeader) []byte {
	var b bytes.Buffer
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range h[k] {
			writeHeader(&b, k+": "+v)
		}
	}
	b.WriteString("\r\n")
	return b.Bytes()
}

// Fold only at existing whitespace, so unfolding preserves the field value.
// An indivisible token is kept intact rather than corrupting an address or ID.
func writeHeader(b *bytes.Buffer, line string) {
	for len(line) > 78 {
		cut := -1
		for i := 1; i < len(line) && i <= 78; i++ {
			if line[i] == ' ' || line[i] == '\t' {
				cut = i
			}
		}
		if cut < 0 {
			for i := 79; i < len(line); i++ {
				if line[i] == ' ' || line[i] == '\t' {
					cut = i
					break
				}
			}
		}
		if cut < 0 {
			break
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n")
		line = line[cut:]
	}
	b.WriteString(line)
	b.WriteString("\r\n")
}
func (p *part) wire() []byte {
	body := p.wireBody()
	return append(headerBytes(p.h), body...)
}

// Reject fields that cannot be folded without changing their meaning before
// a draft is saved or any SMTP connection is opened.
func (p *part) checkedWire() ([]byte, error) {
	data := p.wire()
	var check func(*part) error
	check = func(q *part) error {
		if q.damaged || q.unsafeWrite {
			return errors.New("Cannot write a message containing damaged or incomplete MIME parts")
		}
		for _, line := range bytes.Split(headerBytes(q.h), []byte("\r\n")) {
			if len(line) > 998 {
				return errors.New("Message header contains an overlong unbreakable value")
			}
		}
		for _, child := range q.children {
			if err := check(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(p); err != nil {
		return nil, err
	}
	return data, nil
}
func (p *part) wireBody() []byte {
	var body []byte
	k, params := p.kind()
	if strings.HasPrefix(k, "multipart/") {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		// A fresh random boundary cannot collide with a caller-supplied old delimiter.
		params["boundary"] = w.Boundary()
		p.h.Set("Content-Type", mime.FormatMediaType(k, params))
		for _, c := range p.children {
			data := c.wireBody()
			b.WriteString("--" + w.Boundary() + "\r\n")
			b.Write(headerBytes(c.h))
			b.Write(data)
			b.WriteString("\r\n")
		}
		b.WriteString("--" + w.Boundary() + "--\r\n")
		body = b.Bytes()
		p.h.Del("Content-Transfer-Encoding")
	} else {
		body = p.data
		if isMessage(k) && len(p.children) > 0 {
			body = p.children[0].wire()
			// Encapsulated RFC 822 messages cannot use base64 or quoted-printable.
			p.h.Del("Content-Transfer-Encoding")
		}
		switch strings.ToLower(p.h.Get("Content-Transfer-Encoding")) {
		case "base64":
			s := base64.StdEncoding.EncodeToString(body)
			var b strings.Builder
			for len(s) > 76 {
				b.WriteString(s[:76] + "\r\n")
				s = s[76:]
			}
			b.WriteString(s + "\r\n")
			body = []byte(b.String())
		case "quoted-printable":
			var b bytes.Buffer
			w := quotedprintable.NewWriter(&b)
			w.Binary = !strings.HasPrefix(k, "text/") || p.attachment()
			_, _ = w.Write(body)
			_ = w.Close()
			body = b.Bytes()
		}
	}
	return body
}
func stripBlind(p *part) {
	p.blindChanged = p.blindChanged || len(p.h.Values("Bcc")) > 0 || len(p.h.Values("Resent-Bcc")) > 0
	p.h.Del("Bcc")
	p.h.Del("Resent-Bcc")
	for _, c := range p.children {
		stripBlind(c)
		p.blindChanged = p.blindChanged || c.blindChanged
	}
}
func textContent(p *part) string {
	_, params := p.kind()
	r, e := charset.NewReaderLabel(params["charset"], bytes.NewReader(p.data))
	if e == nil {
		b, e := io.ReadAll(r)
		if e == nil {
			return strings.ToValidUTF8(string(b), "�")
		}
	}
	return strings.ToValidUTF8(string(p.data), "�")
}
func findBody(p *part, kind string) *part {
	if p.attachment() || p.damaged && len(p.data) == 0 && len(p.children) == 0 {
		return nil
	}
	k, _ := p.kind()
	if k == kind {
		return p
	}
	for _, c := range p.children {
		if v := findBody(c, kind); v != nil {
			return v
		}
	}
	return nil
}
func htmlText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	inHead := false
	hidden := ""
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		tok := z.Token()
		if hidden != "" {
			if tt == html.EndTagToken && tok.Data == hidden {
				hidden = ""
			}
			continue
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			switch tok.Data {
			case "head":
				inHead = true
				continue
			case "script", "style", "title":
				if tt == html.StartTagToken {
					hidden = tok.Data
				}
				continue
			}
			if inHead {
				switch tok.Data {
				case "html", "base", "basefont", "bgsound", "link", "meta", "noscript", "template":
					continue
				default:
					inHead = false
				}
			}
			switch tok.Data {
			case "p", "br", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6":
				b.WriteByte('\n')
			}
		case html.EndTagToken:
			if tok.Data == "head" {
				inHead = false
				continue
			}
			if !inHead {
				switch tok.Data {
				case "td", "th":
					b.WriteByte('\t')
				case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6":
					b.WriteByte('\n')
				}
			}
		case html.TextToken:
			if !inHead {
				b.WriteString(tok.Data)
			}
		}
	}
	return strings.TrimSpace(regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`).ReplaceAllString(b.String(), "\n\n"))
}

// bodyParts selects one representation of each alternative, preserving mixed order.
func bodyParts(p *part, kind string) []*part {
	if p.attachment() || p.damaged && len(p.children) == 0 && len(p.data) == 0 {
		return nil
	}
	k, _ := p.kind()
	if k == "text/plain" || k == "text/html" {
		return []*part{p}
	}
	if k == "multipart/alternative" {
		var fallback, preferred []*part
		for _, c := range p.children {
			selected := bodyParts(c, kind)
			if len(selected) > 0 {
				fallback = selected
			}
			if findBody(c, kind) != nil {
				preferred = selected
			}
		}
		if len(preferred) > 0 {
			return preferred
		}
		return fallback
	}
	var out []*part
	for _, c := range p.children {
		out = append(out, bodyParts(c, kind)...)
	}
	return out
}
func body(p *part, format string) string {
	kind := "text/plain"
	if format == "html" {
		kind = "text/html"
	}
	var chunks []string
	for _, v := range bodyParts(p, kind) {
		k, _ := v.kind()
		text := textContent(v)
		if k != kind {
			if format == "html" {
				text = "<pre>" + html.EscapeString(text) + "</pre>"
			} else {
				text = htmlText(text)
			}
		}
		chunks = append(chunks, text)
	}
	return strings.Join(chunks, "\n")
}
func headerValid(v string) bool {
	for _, r := range v {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
func ValidateAddresses(values []string) ([]string, error) {
	out := []string{}
	for _, v := range values {
		if !headerValid(v) {
			return nil, errors.New("Invalid address")
		}
		list, e := (&mail.AddressParser{WordDecoder: decoder}).ParseList(v)
		if e != nil {
			return nil, errors.New("Invalid address")
		}
		for _, a := range list {
			at := strings.LastIndex(a.Address, "@")
			if at <= 0 || at == len(a.Address)-1 {
				return nil, errors.New("Invalid address")
			}
			for _, r := range a.Address {
				if r > 127 || r < 32 || r == 127 {
					return nil, errors.New("Invalid address")
				}
			}
			out = append(out, formatAddress(a))
		}
	}
	return out, nil
}

// ValidateRecipients validates each explicit recipient flag separately. Incoming
// headers use ValidateAddresses, where empty groups and local domains are legal.
func ValidateRecipients(values []string) ([]string, error) {
	out := []string{}
	for _, value := range values {
		if trailingAddressComma(value) {
			return nil, errors.New("Invalid recipient")
		}
		parsed, err := ValidateAddresses([]string{value})
		if err != nil || len(parsed) == 0 {
			return nil, errors.New("Each recipient flag must contain an address")
		}
		for _, formatted := range parsed {
			a, err := mail.ParseAddress(formatted)
			if err != nil {
				return nil, errors.New("Invalid recipient")
			}
			at := strings.LastIndex(a.Address, "@")
			domain := a.Address[at+1:]
			if strings.HasPrefix(domain, "[") && strings.HasSuffix(domain, "]") {
				literal := strings.TrimPrefix(domain[1:len(domain)-1], "IPv6:")
				if net.ParseIP(literal) == nil {
					return nil, errors.New("Invalid recipient domain")
				}
			} else {
				labels := strings.Split(domain, ".")
				if len(labels) < 2 || len(domain) > 253 {
					return nil, errors.New("Recipient requires a complete domain name")
				}
				for _, label := range labels {
					if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
						return nil, errors.New("Invalid recipient domain")
					}
					for _, c := range label {
						if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
							return nil, errors.New("Invalid recipient domain")
						}
					}
				}
			}
		}
		out = append(out, parsed...)
	}
	return out, nil
}

// Ignore comments and quoted strings when finding a trailing list separator.
func trailingAddressComma(value string) bool {
	depth := 0
	quoted, escaped := false, false
	var last rune
	for _, c := range value {
		if escaped {
			escaped = false
			continue
		}
		if (quoted || depth > 0) && c == '\\' {
			escaped = true
			continue
		}
		if depth > 0 {
			if c == '(' {
				depth++
			}
			if c == ')' {
				depth--
			}
			continue
		}
		if c == '"' {
			quoted = !quoted
			last = c
			continue
		}
		if quoted {
			continue
		}
		if c == '(' {
			depth = 1
			continue
		}
		if !unicode.IsSpace(c) {
			last = c
		}
	}
	return last == ','
}
func formatAddress(a *mail.Address) string {
	if a.Name == "" {
		return mailboxAddress(a)
	}
	return a.String()
}
func addresses(p *part, key string) []string {
	a, e := ValidateAddresses(p.h.Values(key))
	if e != nil {
		return []string{}
	}
	for i, value := range a {
		parsed, err := (&mail.AddressParser{WordDecoder: decoder}).Parse(value)
		if err == nil && parsed.Name != "" {
			a[i] = strconv.Quote(parsed.Name) + " <" + mailboxAddress(parsed) + ">"
		}
	}
	return a
}
func Details(raw []byte, format string) (model.Row, error) {
	if format != "headers" && format != "full" && format != "text" && format != "html" && format != "" {
		return nil, errors.New("Unsupported message format")
	}
	var p *part
	if format == "headers" {
		// BODY.PEEK[HEADER] omits all MIME parts, even for multipart messages.
		m, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			return nil, errors.New("Unable to parse message headers")
		}
		p = &part{h: textproto.MIMEHeader(m.Header)}
	} else {
		var err error
		p, err = parseReadable(raw)
		if err != nil {
			return nil, err
		}
	}
	from := ""
	senderWarning := ""
	if a := addresses(p, "From"); len(a) > 0 {
		from = a[0]
	} else if p.h.Get("From") != "" {
		from = decode(p.h.Get("From"))
		senderWarning = "Unable to parse From sender header; showing the original decoded header."
	}
	var date any
	if d, e := mail.ParseDate(p.h.Get("Date")); e == nil {
		date = d.Format(time.RFC3339)
	}
	id := p.h.Get("Message-ID")
	conv := id
links:
	for _, field := range []string{"References", "In-Reply-To"} {
		for _, value := range p.h.Values(field) {
			if ref := refsRE.FindString(value); ref != "" {
				conv = ref
				break links
			}
		}
	}
	row := model.Row{"subject": decode(p.h.Get("Subject")), "from": from, "to": addresses(p, "To"), "cc": addresses(p, "Cc"), "sentDateTime": date, "internetMessageId": id, "conversationId": conv}
	if format == "headers" {
		kind, _ := p.kind()
		if strings.HasPrefix(kind, "multipart/") {
			row["hasAttachments"] = nil
		} else {
			row["hasAttachments"] = p.attachment()
		}
	}
	if format != "headers" {
		fmt := format
		if fmt != "html" && fmt != "text" {
			fmt = "text"
			if findBody(p, "text/html") != nil {
				fmt = "html"
			}
		}
		preview := []rune(strings.Join(strings.Fields(body(p, "text")), " "))
		if len(preview) > 255 {
			preview = preview[:255]
		}
		row["body"] = body(p, fmt)
		row["bodyType"] = fmt
		row["bodyPreview"] = string(preview)
		row["hasAttachments"] = len(attachments(p)) > 0
		if p.incomplete {
			row["warning"] = incompleteWarning
		}
	}
	if senderWarning != "" {
		if warning, ok := row["warning"].(string); ok {
			senderWarning += " " + warning
		}
		row["warning"] = senderWarning
	}
	return row, nil
}

type attachment struct {
	meta model.Row
	data []byte
	p    *part
}

func safeName(s, fallback string) string {
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune("/\\:", r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '.' })
	if s == "" {
		return fallback
	}
	return s
}
func attachments(p *part) []attachment {
	out := []attachment{}
	var visit func(*part)
	visit = func(p *part) {
		if p.attachment() {
			k, _ := p.kind()
			id := fmt.Sprint(len(out) + 1)
			fallback := "attachment-" + id
			if isMessage(k) {
				fallback = "message-" + id + ".eml"
			}
			data := p.data
			if isMessage(k) && len(p.children) > 0 && (p.blindChanged || p.children[0].blindChanged || p.data == nil) {
				data = p.children[0].wire()
			}
			meta := model.Row{"id": id, "name": safeName(p.filename(), fallback), "contentType": k, "size": len(data)}
			if p.damaged {
				meta["available"] = false
				meta["warning"] = incompleteWarning
			}
			out = append(out, attachment{meta, data, p})
			return
		}
		for _, c := range p.children {
			visit(c)
		}
	}
	visit(p)
	return out
}
func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		h, e := os.UserHomeDir()
		if e == nil {
			if p == "~" {
				return h
			}
			return filepath.Join(h, strings.TrimPrefix(p, "~/"))
		}
	}
	return p
}
func saveNew(path string, data []byte) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return errors.New("Output path unavailable or already exists. Choose a new path")
	}
	_, e = f.Write(data)
	ce := f.Close()
	if e != nil || ce != nil {
		_ = os.Remove(path)
		return errors.New("Unable to save output")
	}
	return nil
}
func Export(o *model.Options, raw []byte) (model.Row, error) {
	if o.Out == "" {
		return model.Row{"_raw": raw}, nil
	}
	if o.NoWrite {
		return nil, errors.New("Local save blocked by --no-write")
	}
	if e := saveNew(expand(o.Out), raw); e != nil {
		return nil, e
	}
	return model.Row{"id": o.ID, "saved": o.Out}, nil
}
func Downloads(o *model.Options, raw []byte) (model.Row, error) {
	p, e := parseReadable(raw)
	if e != nil {
		return nil, e
	}
	files := attachments(p)
	if p.incomplete && body(p, "text") == "" {
		good := false
		for _, a := range files {
			if !a.p.damaged {
				good = true
			}
		}
		if !good {
			return nil, errors.New("No readable MIME parts remain")
		}
	}
	if o.AttachmentID != "" {
		selected := []attachment{}
		for _, a := range files {
			if a.meta["id"] == o.AttachmentID {
				selected = append(selected, a)
			}
		}
		if len(selected) == 0 {
			return nil, errors.New("Attachment ID not found")
		}
		files = selected
	}
	if len(files) > 0 && (o.Save || o.AttachmentID != "") {
		if o.NoWrite {
			return nil, errors.New("Local save blocked by --no-write")
		}
		root := expand(o.Out)
		if root == "" {
			root = "."
		}
		if e = os.MkdirAll(root, 0700); e != nil {
			return nil, errors.New("Unable to create output directory")
		}
		seen := map[string]bool{}
		for _, a := range files {
			if a.p.damaged || a.p.incomplete {
				return nil, errors.New("Cannot save a damaged or incomplete attachment")
			}
			name := a.meta["name"].(string)
			if seen[strings.ToLower(name)] {
				return nil, errors.New("Duplicate names. Save one --attachment-id at a time")
			}
			seen[strings.ToLower(name)] = true
			if _, e := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(e) {
				return nil, errors.New("Output path unavailable or already exists")
			}
		}
		saved := []string{}
		for _, a := range files {
			path := filepath.Join(root, a.meta["name"].(string))
			if e = saveNew(path, a.data); e != nil {
				if len(saved) > 0 {
					return nil, fmt.Errorf("%w; already saved: %s", e, strings.Join(saved, ", "))
				}
				return nil, e
			}
			a.meta["saved"] = path
			saved = append(saved, path)
		}
	}
	rows := []model.Row{}
	for _, a := range files {
		rows = append(rows, a.meta)
	}
	result := model.Row{"results": rows}
	if p.incomplete {
		result["warning"] = incompleteWarning
	}
	return result, nil
}

// mailboxAddress keeps RFC quoted local parts intact in SMTP envelopes.
func mailboxAddress(a *mail.Address) string {
	v := (&mail.Address{Address: a.Address}).String()
	return strings.TrimSuffix(strings.TrimPrefix(v, "<"), ">")
}

// Domain names ignore case; local parts do not universally do so.
func addressKey(s string) string {
	at := strings.LastIndex(s, "@")
	if at < 0 {
		return s
	}
	return s[:at+1] + strings.ToLower(s[at+1:])
}

func isMessage(kind string) bool { return kind == "message/rfc822" || kind == "message/global" }
