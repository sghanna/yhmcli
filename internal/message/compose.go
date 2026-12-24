package message

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/sghanna/yhmcli/internal/model"
	"golang.org/x/net/html"
	"io"
	"mime"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func newBody(s string, rich bool) *part {
	k := "text/plain"
	if rich {
		k = "text/html"
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return &part{h: textproto.MIMEHeader{"Content-Type": {k + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}, data: []byte(s)}
}
func replaceBody(p *part, b *part) {
	p.h.Set("MIME-Version", "1.0")
	for k := range p.h {
		if strings.HasPrefix(strings.ToLower(k), "content-") {
			delete(p.h, k)
		}
	}
	for k, v := range b.h {
		p.h[k] = v
	}
	p.data = b.data
	p.children = b.children
}
func attachPart(p, c *part) {
	if p.h.Get("MIME-Version") == "" {
		p.h.Set("MIME-Version", "1.0")
	}
	kind, _ := p.kind()
	if kind != "multipart/mixed" {
		old := &part{h: textproto.MIMEHeader{}, data: p.data, children: p.children}
		for k, v := range p.h {
			if strings.HasPrefix(strings.ToLower(k), "content-") {
				old.h[k] = v
				delete(p.h, k)
			}
		}
		p.h.Set("Content-Type", "multipart/mixed")
		p.data = nil
		p.children = []*part{old}
	}
	p.children = append(p.children, c)
}

// Normalize transport lines only after parsing. Changing the raw message
// first could corrupt octets in an unencoded binary attachment.
func normalizeAttachedMessage(p *part) error {
	encoding := strings.ToLower(p.h.Get("Content-Transfer-Encoding"))
	switch encoding {
	case "", "7bit", "8bit", "binary", "base64", "quoted-printable":
	default:
		// An unknown encoding still holds encoded bytes. Replacing its label
		// would silently change the attachment received at the other end.
		return errors.New("Unsupported transfer encoding in attached message")
	}
	for _, child := range p.children {
		if err := normalizeAttachedMessage(child); err != nil {
			return err
		}
	}
	if len(p.children) != 0 || !bytes.ContainsAny(p.data, "\r\n") {
		return nil
	}
	if encoding == "base64" || encoding == "quoted-printable" {
		return nil // wireBody encodes these from decoded bytes.
	}
	kind, _ := p.kind()
	switch {
	case kind == "message/delivery-status", kind == "message/disposition-notification":
		// These reports consist of header fields. Keep their transport encoding.
	case strings.HasPrefix(kind, "message/"):
		// Other message subtypes may be opaque. Never relabel them as base64.
		return nil
	case !strings.HasPrefix(kind, "text/") || p.attachment():
		p.h.Set("Content-Transfer-Encoding", "base64")
		return nil
	}
	lines := bytes.ReplaceAll(p.data, []byte("\r\n"), []byte("\n"))
	lines = bytes.ReplaceAll(lines, []byte("\r"), []byte("\n"))
	p.data = bytes.ReplaceAll(lines, []byte("\n"), []byte("\r\n"))
	return nil
}

func addFiles(p *part, paths []string) error {
	pending := []*part{}
	for _, path := range paths {
		path = expand(path)
		data, e := readAttachment(path)
		if e != nil {
			return e
		}
		kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
		if strings.EqualFold(filepath.Ext(path), ".eml") {
			kind = "message/rfc822"
		}
		if kind == "" {
			kind = "application/octet-stream"
		}
		mediaType, _, _ := mime.ParseMediaType(kind)
		q := &part{h: textproto.MIMEHeader{"Content-Type": {kind}, "Content-Transfer-Encoding": {"base64"}, "Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": safeName(filepath.Base(path), "attachment")})}}, data: data}
		if isMessage(mediaType) {
			inner, e := parse(data)
			if e != nil {
				return errors.New("Unable to parse attached message")
			}
			stripBlind(inner)
			if err := normalizeAttachedMessage(inner); err != nil {
				return err
			}
			q.children = []*part{inner}
			q.h.Del("Content-Transfer-Encoding")
		}
		pending = append(pending, q)
	}
	for _, q := range pending {
		attachPart(p, q)
	}
	return nil
}
func senderValid(p *part, account string) error {
	a, e := ValidateAddresses(p.h.Values("From"))
	if e != nil || len(p.h.Values("From")) != 1 || len(a) != 1 {
		return errors.New("Draft sender must match the selected account without Resent headers")
	}
	address, _ := mail.ParseAddress(a[0])
	if !strings.EqualFold(address.Address, account) {
		return errors.New("Draft sender must match the selected account without Resent headers")
	}
	for k := range p.h {
		if strings.HasPrefix(strings.ToLower(k), "resent-") {
			return errors.New("Draft sender must match the selected account without Resent headers")
		}
	}
	return nil
}
func stamp(p *part, account string) error {
	p.h.Set("Date", time.Now().Format(time.RFC1123Z))
	if p.h.Get("Message-ID") == "" {
		var b [16]byte
		if _, e := rand.Read(b[:]); e != nil {
			return errors.New("Unable to create message identifier")
		}
		domain := strings.Split(account, "@")
		if len(domain) != 2 {
			return errors.New("Invalid account")
		}
		p.h.Set("Message-ID", "<"+hex.EncodeToString(b[:])+"@"+domain[1]+">")
	}
	return nil
}
func onlyAccount(values []string, account string) bool {
	if len(values) != 1 {
		return false
	}
	addr, err := mail.ParseAddress(values[0])
	return err == nil && strings.EqualFold(addr.Address, account)
}

func replyAddresses(src *part, key string) ([]string, error) {
	var values []string
	for _, value := range src.h.Values(key) {
		if strings.TrimSpace(value) != "" {
			values = append(values, value)
		}
	}
	addrs, err := ValidateAddresses(values)
	if err != nil {
		return nil, errors.New("Cannot parse the " + key + " header for this reply")
	}
	return addrs, nil
}

func Compose(o *model.Options, original []byte) ([]byte, error) {
	sender, e := ValidateAddresses([]string{o.Account})
	if e != nil || len(sender) != 1 {
		return nil, errors.New("One sender address is required")
	}
	var src *part
	if original != nil {
		src, e = parse(original)
		if e != nil {
			return nil, e
		}
	}
	if o.Path == "mail.drafts.send" {
		if src == nil {
			return nil, errors.New("Original draft is required")
		}
		if e = senderValid(src, o.Account); e != nil {
			return nil, e
		}
		if e = stamp(src, o.Account); e != nil {
			return nil, e
		}
		return src.checkedWire()
	}
	if o.Path == "mail.drafts.update" || o.Path == "mail.drafts.attach" {
		if src == nil {
			return nil, errors.New("Original draft is required")
		}
		if o.Path == "mail.drafts.attach" {
			if o.File == "" {
				return nil, errors.New("Attachment file is required")
			}
			if e = addFiles(src, []string{o.File}); e != nil {
				return nil, e
			}
			return src.checkedWire()
		}
		changed := false
		for key, values := range map[string][]string{"to": o.To, "cc": o.CC, "bcc": o.BCC} {
			if o.Set[key] || values != nil {
				changed = true
				src.h.Del(key)
				if len(values) == 1 && values[0] == "" {
					continue
				}
				a, e := ValidateRecipients(values)
				if e != nil {
					return nil, e
				}
				if len(a) > 0 {
					src.h.Set(key, strings.Join(a, ", "))
				}
			}
		}
		if o.Set["subject"] || o.Subject != "" {
			changed = true
			if !headerValid(o.Subject) {
				return nil, errors.New("Invalid header value")
			}
			src.h.Set("Subject", mime.QEncoding.Encode("utf-8", o.Subject))
		}
		if o.Set["body"] || o.Body != "" {
			changed = true
			if !bodyReplaceable(src) {
				return nil, errors.New("This draft has a complex MIME body. Edit its body in Yahoo instead")
			}
			files := preservedContent(src)
			replaceBody(src, newBody(o.Body, o.HTML))
			for _, a := range files {
				attachPart(src, a)
			}
		}
		if o.Attach != nil {
			changed = true
			if e = addFiles(src, o.Attach); e != nil {
				return nil, e
			}
		}
		if !changed {
			return nil, errors.New("Specify at least one field to update")
		}
		return src.checkedWire()
	}
	reply := o.Path == "mail.reply"
	forward := o.Path == "mail.forward"
	if (reply || forward) && src == nil {
		return nil, errors.New("Original message is required")
	}
	recipients := map[string][]string{}
	for key, values := range map[string][]string{"To": o.To, "Cc": o.CC, "Bcc": o.BCC} {
		a, e := ValidateRecipients(values)
		if e != nil {
			return nil, e
		}
		recipients[key] = a
	}
	if reply {
		if len(recipients["To"]) == 0 {
			recipients["To"], e = replyAddresses(src, "Reply-To")
			if e != nil {
				return nil, e
			}
			if len(recipients["To"]) == 0 {
				recipients["To"], e = replyAddresses(src, "From")
				if e != nil || len(recipients["To"]) == 0 {
					return nil, errors.New("Cannot determine the sender from the From header")
				}
			}
			// A Reply-To pointing at us alone does not prove we sent the
			// original message. Only use its recipients for our own mail.
			if onlyAccount(recipients["To"], o.Account) {
				from, err := replyAddresses(src, "From")
				if err != nil {
					return nil, err
				}
				if onlyAccount(from, o.Account) {
					recipients["To"], e = replyAddresses(src, "To")
					if e != nil {
						return nil, e
					}
				}
			}
		}
		if o.ReplyAll {
			for _, key := range []string{"To", "Cc"} {
				v, e := replyAddresses(src, key)
				if e != nil {
					return nil, e
				}
				recipients[key] = append(recipients[key], v...)
			}
		}
		self, _ := mail.ParseAddress(sender[0])
		seen := map[string]bool{}
		for _, key := range []string{"To", "Cc", "Bcc"} {
			unique := []string{}
			for _, v := range recipients[key] {
				a, _ := mail.ParseAddress(v)
				k := addressKey(a.Address)
				if !strings.EqualFold(a.Address, self.Address) && !seen[k] {
					seen[k] = true
					unique = append(unique, v)
				}
			}
			recipients[key] = unique
		}
	}
	if o.Path != "mail.drafts.create" && len(recipients["To"])+len(recipients["Cc"])+len(recipients["Bcc"]) == 0 {
		return nil, errors.New("At least one recipient is required")
	}
	subject := o.Subject
	if src != nil && !o.Set["subject"] && subject == "" {
		subject = cleanDerivedSubject(decode(src.h.Get("Subject")))
		prefix := "Fwd: "
		if reply {
			prefix = "Re: "
		}
		if !strings.HasPrefix(strings.ToLower(subject), strings.ToLower(prefix)) {
			subject = prefix + subject
		}
	}
	if !headerValid(subject) {
		return nil, errors.New("Invalid header value")
	}
	content := o.Body
	if !o.Set["body"] && content == "" {
		content = o.Comment
	}
	if reply {
		quote := body(src, "text")
		if o.HTML {
			content += "\n<blockquote><pre>" + html.EscapeString(quote) + "</pre></blockquote>"
		} else {
			content += "\n\n> " + strings.ReplaceAll(strings.TrimRight(strings.ReplaceAll(quote, "\r\n", "\n"), "\n"), "\n", "\n> ")
		}
	}
	p := newBody(content, o.HTML)
	p.h.Set("MIME-Version", "1.0")
	p.h.Set("From", sender[0])
	p.h.Set("Subject", mime.QEncoding.Encode("utf-8", subject))
	for _, key := range []string{"To", "Cc", "Bcc"} {
		if len(recipients[key]) > 0 {
			p.h.Set(key, strings.Join(recipients[key], ", "))
		}
	}
	if e = stamp(p, o.Account); e != nil {
		return nil, e
	}
	if reply && src.h.Get("Message-ID") != "" {
		id := src.h.Get("Message-ID")
		if !headerValid(id) {
			return nil, errors.New("Invalid header value")
		}
		p.h.Set("In-Reply-To", id)
		refs := refsRE.FindAllString(src.h.Get("References"), -1)
		found := false
		for _, r := range refs {
			found = found || r == id
		}
		if !found {
			refs = append(refs, id)
		}
		p.h.Set("References", strings.Join(refs, " "))
	}
	if forward {
		stripBlind(src)
		attachPart(p, &part{h: textproto.MIMEHeader{"Content-Type": {"message/rfc822"}, "Content-Disposition": {"attachment; filename=forwarded-message.eml"}}, children: []*part{src}})
	}
	if e = addFiles(p, o.Attach); e != nil {
		return nil, e
	}
	return p.checkedWire()
}

// preservedContent retains attachments and non-body inline data during a body edit.
// Copy root content separately so replacement never inserts a part into itself.
func preservedContent(root *part) []*part {
	plain, rich := findBody(root, "text/plain"), findBody(root, "text/html")
	out := []*part{}
	var visit func(*part)
	visit = func(p *part) {
		k, _ := p.kind()
		keep := p.attachment() || (!strings.HasPrefix(k, "multipart/") && p != plain && p != rich)
		if keep {
			q := &part{h: textproto.MIMEHeader{}, data: p.data, children: p.children}
			for key, values := range p.h {
				if strings.HasPrefix(strings.ToLower(key), "content-") {
					q.h[key] = append([]string(nil), values...)
				}
			}
			out = append(out, q)
			return
		}
		for _, c := range p.children {
			visit(c)
		}
	}
	visit(root)
	return out
}

// Refuse to flatten wrappers whose relationships cannot safely be reconstructed.
func bodyReplaceable(p *part) bool {
	if p.attachment() {
		return true
	}
	kind, _ := p.kind()
	if strings.HasPrefix(kind, "multipart/") && kind != "multipart/mixed" && kind != "multipart/alternative" {
		return false
	}
	for _, child := range p.children {
		if !bodyReplaceable(child) {
			return false
		}
	}
	return true
}

func cleanDerivedSubject(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

const maxAttachmentBytes = 25 << 20

func readAttachment(path string) ([]byte, error) {
	// Nonblocking open lets Stat reject FIFOs before any read can wait on them.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("Unable to read attachment")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Attachment must be a regular file")
	}
	if info.Size() > maxAttachmentBytes {
		return nil, errors.New("Attachment exceeds the 25 MiB local limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxAttachmentBytes+1))
	if err != nil {
		return nil, errors.New("Unable to read attachment")
	}
	if len(data) > maxAttachmentBytes {
		return nil, errors.New("Attachment exceeds the 25 MiB local limit")
	}
	return data, nil
}
