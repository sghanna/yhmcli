package message

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"github.com/sghanna/yhmcli/internal/model"
	"io"
	"math/big"
	"mime"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const account = "me@example.test"
const original = "From: Sender <sender@example.test>\r\nReply-To: Team <team@example.test>\r\nTo: me@example.test, friend@example.test\r\nCc: friend@example.test, other@example.test\r\nSubject: Hello\r\nMessage-ID: <child@example.test>\r\nReferences: <root@example.test>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nOriginal <content>\r\n"

func composeTest(t *testing.T, o *model.Options, src []byte) []byte {
	t.Helper()
	o.Account = account
	b, e := Compose(o, src)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestDetailsAndReply(t *testing.T) {
	r, e := Details([]byte(original), "full")
	if e != nil || r["conversationId"] != "<root@example.test>" || r["bodyType"] != "text" {
		t.Fatal(r, e)
	}
	raw := composeTest(t, &model.Options{Path: "mail.reply", ReplyAll: true, Body: "Thanks"}, []byte(original))
	p, e := parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(addresses(p, "To"), ",") != "\"Team\" <team@example.test>,friend@example.test" || p.h.Get("Cc") != "other@example.test" || p.h.Get("References") != "<root@example.test> <child@example.test>" {
		t.Fatalf("bad reply headers: %v", p.h)
	}
	if !strings.Contains(body(p, "text"), "> Original <content>") {
		t.Fatal("missing quote")
	}
}
func TestAddressesRejectInjection(t *testing.T) {
	for _, v := range []string{"bad", "a@", "a@example.test\r\nBcc: hidden@example.test", "ü@example.test", "a@example.test\t"} {
		if _, e := ValidateAddresses([]string{v}); e == nil {
			t.Fatalf("accepted %q", v)
		}
	}
	if _, e := ValidateAddresses([]string{"René <r@example.test>, other@example.test"}); e != nil {
		t.Fatal(e)
	}
}
func TestHTMLFallbackAndCharsets(t *testing.T) {
	p, e := parse([]byte("Content-Type: text/html; charset=utf-8\r\n\r\n<head>secret</head><p>Hello &amp; hi</p><script>bad()</script><div>Next<br>line</div>"))
	if e != nil {
		t.Fatal(e)
	}
	if got := body(p, "text"); got != "Hello & hi\n\nNext\nline" {
		t.Fatalf("%q", got)
	}
	p, e = parse([]byte("Content-Type: text/plain; charset=iso-8859-1\r\n\r\ncaf\xe9"))
	if e != nil || body(p, "text") != "café" {
		t.Fatal(e, body(p, "text"))
	}
}
func TestDraftPreservesAndUpdates(t *testing.T) {
	src := []byte("From: me@example.test\r\nTo: one@example.test\r\nCc: two@example.test\r\nBcc: hidden@example.test\r\nSubject: Old\r\nX-Custom: preserved\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nold\r\n--x\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=data.bin\r\nContent-Transfer-Encoding: base64\r\n\r\nAP8=\r\n--x--\r\n")
	raw := composeTest(t, &model.Options{Path: "mail.drafts.update", Subject: "New", Set: map[string]bool{"subject": true}}, src)
	p, _ := parse(raw)
	if p.h.Get("Bcc") != "hidden@example.test" || p.h.Get("X-Custom") != "preserved" || strings.TrimSpace(body(p, "text")) != "old" || !bytes.Equal(attachments(p)[0].data, []byte{0, 255}) {
		t.Fatal("changed omitted field")
	}
	raw = composeTest(t, &model.Options{Path: "mail.drafts.update", Body: "", CC: []string{""}, Set: map[string]bool{"body": true, "cc": true}}, raw)
	p, _ = parse(raw)
	if p.h.Get("Cc") != "" || strings.TrimSpace(body(p, "text")) != "" || len(attachments(p)) != 1 {
		t.Fatal("update failed")
	}
}
func TestBlindHeadersAndExport(t *testing.T) {
	dir := t.TempDir()
	source := []byte("From: inner@example.test\r\nBcc: hidden@example.test\r\nResent-Bcc: other-private@example.test\r\n\r\ninner")
	path := filepath.Join(dir, "inner.eml")
	if e := os.WriteFile(path, source, 0600); e != nil {
		t.Fatal(e)
	}
	raw := composeTest(t, &model.Options{Path: "mail.send", To: []string{"to@example.test"}, BCC: []string{"envelope@example.test"}, Attach: []string{path}}, nil)
	p, _ := parse(raw)
	if p.h.Get("Bcc") == "" {
		t.Fatal("envelope missing")
	}
	a := attachments(p)
	if len(a) != 1 || bytes.Contains(a[0].data, []byte("private@example")) || bytes.Contains(a[0].data, []byte("hidden@example")) {
		t.Fatal("blind copy leaked")
	}
	stored, _ := os.ReadFile(path)
	if !bytes.Equal(stored, source) {
		t.Fatal("edited source")
	}
	out := filepath.Join(dir, "output.eml")
	if _, e := Export(&model.Options{Out: out}, raw); e != nil {
		t.Fatal(e)
	}
	if _, e := Export(&model.Options{Out: out}, source); e == nil {
		t.Fatal("clobber allowed")
	}
	info, _ := os.Stat(out)
	if info.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
	link := filepath.Join(dir, "symlink")
	_ = os.Symlink(filepath.Join(dir, "missing"), link)
	if e := saveNew(link, source); e == nil {
		t.Fatal("followed symlink")
	}
}
func TestReviewAndConfirmation(t *testing.T) {
	o := &model.Options{Path: "mail.send", Account: account, To: []string{"a@example.test"}, BCC: []string{"b@example.test"}, Review: true, NoSend: true, NoWrite: true}
	raw := composeTest(t, o, nil)
	r, e := Deliver(o, "", raw)
	if e != nil || len(r["recipients"].([]string)) != 2 || o.Accepted {
		t.Fatal(r, e)
	}
	o.Review = false
	o.NoSend = false
	o.NoWrite = false
	o.ConfirmSend = func(model.Row) error { return errors.New("cancelled") }
	if _, e = Deliver(o, "", raw); e == nil || e.Error() != "cancelled" {
		t.Fatal(e)
	}
	for _, s := range []string{"From: stranger@example.test\r\nTo: a@example.test\r\n\r\nbody", "From: me@example.test\r\nResent-From: me@example.test\r\nTo: a@example.test\r\n\r\nbody"} {
		if _, e := Compose(&model.Options{Path: "mail.drafts.send", Account: account}, []byte(s)); e == nil {
			t.Fatal("invalid sender allowed")
		}
	}
}

func TestSMTPWirePartialAndRedaction(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint(partial), func(t *testing.T) {
			pub, key, e := ed25519.GenerateKey(rand.Reader)
			if e != nil {
				t.Fatal(e)
			}
			template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: smtpHost}, DNSNames: []string{smtpHost}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
			der, e := x509.CreateCertificate(rand.Reader, template, template, pub, key)
			if e != nil {
				t.Fatal(e)
			}
			cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
			pool := x509.NewCertPool()
			parsed, _ := x509.ParseCertificate(der)
			pool.AddCert(parsed)
			previous := dialSMTP
			defer func() { dialSMTP = previous }()
			payload := make(chan []byte, 1)
			errs := make(chan error, 1)
			dialSMTP = func(time.Duration) (net.Conn, error) {
				a, b := net.Pipe()
				server := tls.Server(b, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
				go func() {
					defer server.Close()
					_ = server.SetDeadline(time.Now().Add(5 * time.Second))
					w := bufio.NewWriter(server)
					r := textproto.NewReader(bufio.NewReader(server))
					write := func(s string) { _, _ = w.WriteString(s + "\r\n"); _ = w.Flush() }
					write("220 synthetic")
					for {
						line, e := r.ReadLine()
						if e != nil {
							errs <- e
							return
						}
						switch {
						case strings.HasPrefix(line, "EHLO"):
							write("250-synthetic\r\n250 AUTH PLAIN")
						case strings.HasPrefix(line, "AUTH PLAIN"):
							write("235 okay")
						case strings.HasPrefix(line, "MAIL FROM"):
							write("250 okay")
						case strings.HasPrefix(line, "RCPT TO"):
							if partial && strings.Contains(line, "blind@") {
								write("550 private server diagnostic")
							} else {
								write("250 okay")
							}
						case line == "DATA":
							write("354 send")
							data, e := r.ReadDotBytes()
							if e != nil {
								errs <- e
								return
							}
							payload <- data
							write("250 accepted")
						case line == "QUIT":
							write("221 bye")
							_, _ = io.Copy(io.Discard, server)
							errs <- nil
							return
						default:
							errs <- fmt.Errorf("unexpected command %s", line)
							return
						}
					}
				}()
				client := tls.Client(a, &tls.Config{RootCAs: pool, ServerName: smtpHost, MinVersion: tls.VersionTLS12})
				return client, nil
			}
			o := &model.Options{Path: "mail.send", Account: account, To: []string{"to@example.test"}, BCC: []string{"blind@example.test"}, Body: "Hello", ConfirmSend: func(model.Row) error { return nil }}
			raw := composeTest(t, o, nil)
			row, e := Deliver(o, "synthetic", raw)
			if partial {
				if e == nil || !strings.Contains(e.Error(), "Partial delivery") || strings.Contains(e.Error(), "private server") {
					t.Fatal(e)
				}
			} else if e != nil || row["status"] != "accepted" {
				t.Fatal(row, e)
			}
			if !o.Accepted {
				t.Fatal("acceptance missing")
			}
			if e := <-errs; e != nil {
				t.Fatal(e)
			}
			if bytes.Contains(<-payload, []byte("blind@example.test")) {
				t.Fatal("blind header leaked")
			}
		})
	}
}

func TestNestedBlindCopiesAndAmbiguousRecipients(t *testing.T) {
	inner := []byte("From: nested@example.test\r\nBcc: nested-secret@example.test\r\nResent-Bcc: prior-secret@example.test\r\n\r\ninner")
	nested, e := parse(inner)
	if e != nil {
		t.Fatal(e)
	}
	outer := newBody("outer", false)
	outer.h.Set("From", account)
	outer.h.Set("Bcc", "outer-secret@example.test")
	attachPart(outer, &part{h: textproto.MIMEHeader{"Content-Type": {"message/rfc822"}}, children: []*part{nested}})
	raw := composeTest(t, &model.Options{Path: "mail.forward", To: []string{"to@example.test"}}, outer.wire())
	p, e := parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	for _, a := range attachments(p) {
		if bytes.Contains(a.data, []byte("secret@example.test")) {
			t.Fatal("nested blind headers leaked")
		}
	}
	p, e = parse([]byte("From: me@example.test\r\nTo: a@example.test\r\nTo: b@example.test\r\n\r\nbody"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = envelope(p); e == nil {
		t.Fatal("ambiguous recipients allowed")
	}
}
func TestDownloadNamesAndNoClobber(t *testing.T) {
	p := newBody("cover", false)
	for _, name := range []string{"../../.private.bin", "C:\\private\\file.bin"} {
		attachPart(p, &part{h: textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}, "Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": name})}}, data: []byte{0, 255}})
	}
	dir := t.TempDir()
	row, e := Downloads(&model.Options{Save: true, Out: dir}, p.wire())
	if e != nil {
		t.Fatal(e)
	}
	rows := row["results"].([]model.Row)
	if rows[0]["name"] != "private.bin" || rows[1]["name"] != "file.bin" {
		t.Fatal(rows)
	}
	b, e := os.ReadFile(filepath.Join(dir, "private.bin"))
	if e != nil || !bytes.Equal(b, []byte{0, 255}) {
		t.Fatal(e, b)
	}
	if _, e = Downloads(&model.Options{Save: true, Out: dir}, p.wire()); e == nil {
		t.Fatal("attachment clobber allowed")
	}
}

func TestHeadersOnlyMultipartListing(t *testing.T) {
	raw := []byte("From: Reader <reader@example.org>\r\nSubject: A snowy morning\r\nContent-Type: multipart/mixed; boundary=post\r\n\r\n")
	row, err := Details(raw, "headers")
	if err != nil || row["subject"] != "A snowy morning" || row["body"] != nil {
		t.Fatal(row, err)
	}
}
