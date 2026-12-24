package message

// Copy to internal/message/zz_findings_test.go, then:
//   go test -count=1 -run 'TestFinding' ./internal/message
// Each test states the behavior a reader would expect. On v1.0.0-beta.2 they fail.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func fcrlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

const ftop = "From: a@example.org\nTo: me@example.test\nSubject: T\nMessage-ID: <1@example.org>\nMIME-Version: 1.0\n"
const fpdf = "Content-Type: application/pdf; name=r.pdf\nContent-Disposition: attachment; filename=r.pdf\nContent-Transfer-Encoding: base64\n\nJVBERg=="
const fimg = "Content-Type: image/jpeg; name=p.jpg\nContent-Disposition: inline; filename=p.jpg\nContent-Transfer-Encoding: base64\n\n/9j/4AAQ"

func fmixed(parts ...string) []byte {
	return fcrlf(ftop + "Content-Type: multipart/mixed; boundary=x\n\n--x\n" + strings.Join(parts, "\n--x\n") + "\n--x--\n")
}

// shownOrFlagged passes when the text is in the body or the reader is warned.
func shownOrFlagged(t *testing.T, raw []byte, format, want string) {
	t.Helper()
	r, e := Details(raw, format)
	if e != nil {
		t.Fatalf("unreadable: %v", e)
	}
	if !strings.Contains(fmt.Sprint(r["body"]), want) && r["warning"] == nil {
		t.Errorf("%q is missing from the body and nothing says so. body=%q hasAttachments=%v", want, r["body"], r["hasAttachments"])
	}
}

// B: only the first text part is shown.
func TestFindingB(t *testing.T) {
	t.Run("text after inline photo", func(t *testing.T) {
		shownOrFlagged(t, fmixed("Content-Type: text/plain\n\nBefore", fimg, "Content-Type: text/plain\n\nreply by Friday"), "text", "reply by Friday")
	})
	t.Run("html after pdf, default view", func(t *testing.T) {
		shownOrFlagged(t, fmixed("Content-Type: text/html\n\n<p>Before</p>", fpdf, "Content-Type: text/html\n\n<p>reply by Friday</p>"), "full", "reply by Friday")
	})
	t.Run("reply quotes all text", func(t *testing.T) {
		out, e := Compose(&model.Options{Path: "mail.reply", Account: account, Body: "ok"}, fmixed("Content-Type: text/plain\n\nBefore", fimg, "Content-Type: text/plain\n\nreply by Friday"))
		if e != nil {
			t.Fatal(e)
		}
		p, _ := parse(out)
		if !strings.Contains(body(p, "text"), "reply by Friday") {
			t.Errorf("quote drops text: %q", body(p, "text"))
		}
	})
	t.Run("unnamed pdf is listed", func(t *testing.T) {
		d, e := Downloads(&model.Options{}, fmixed("Content-Type: text/plain\n\nHello", "Content-Type: application/pdf\nContent-Transfer-Encoding: base64\n\nJVBERg=="))
		if e != nil {
			t.Fatal(e)
		}
		if len(d["results"].([]model.Row)) == 0 && d["warning"] == nil {
			t.Error("a PDF part without a name is neither listed nor mentioned")
		}
	})
}

// C: table cells and headings run together.
func TestFindingC(t *testing.T) {
	for _, c := range []struct{ html, bad string }{
		{"<table><tr><td>1</td><td>25.00</td></tr></table>", "125.00"},
		{"<table><tr><th>Total</th><th>25.00</th></tr></table>", "Total25.00"},
		{"<h1>Order</h1><span>123</span>", "Order123"},
	} {
		r, e := Details(fcrlf(ftop+"Content-Type: text/html\n\n"+c.html), "text")
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(r["body"].(string), c.bad) {
			t.Errorf("%s reads as %q", c.html, r["body"])
		}
	}
}

// D: attachments in quoted-printable change when forwarded or resent.
func TestFindingD(t *testing.T) {
	want := []byte("a\nb\r\nc\rd\x00\xff")
	src := fmixed("Content-Type: text/plain\n\nHello", "Content-Type: application/octet-stream; name=d.bin\nContent-Disposition: attachment; filename=d.bin\nContent-Transfer-Encoding: quoted-printable\n\na=0Ab=0D=0Ac=0Dd=00=FF")
	for _, path := range []string{"mail.forward", "mail.drafts.send", "mail.drafts.update"} {
		t.Run(path, func(t *testing.T) {
			in := src
			o := &model.Options{Path: path, Account: account, Set: map[string]bool{}}
			if path == "mail.forward" {
				o.To = []string{"b@example.org"}
			} else {
				in = bytes.Replace(src, []byte("From: a@example.org"), []byte("From: "+account), 1)
				o.Set["subject"], o.Subject = true, "New"
			}
			out, e := Compose(o, in)
			if e != nil {
				t.Fatal(e)
			}
			p, _ := parse(out)
			if path == "mail.forward" {
				p = p.children[len(p.children)-1].children[0]
			}
			if got := p.children[1].data; !bytes.Equal(got, want) {
				t.Errorf("attachment bytes changed: %q, was %q", got, want)
			}
		})
	}
}

// E: one bad part makes the whole message unreadable.
func TestFindingE(t *testing.T) {
	cases := map[string][]byte{
		"plain footer after base64 text":   fcrlf(ftop + "Content-Transfer-Encoding: base64\n\nSGVsbG8=\n-- \nlist footer\n"),
		"stray character in an attachment": fmixed("Content-Type: text/plain\n\nHello", strings.Replace(fpdf, "JVBERg==", "JVB!ERg==", 1)),
		"form feed in quoted-printable":    fcrlf(ftop + "Content-Transfer-Encoding: quoted-printable\n\nHello\x0cworld\n"),
		"empty attached message":           fmixed("Content-Type: text/plain\n\nHello", "Content-Type: message/rfc822\n\n"),
		"nested multipart, no boundary":    fmixed("Content-Type: text/plain\n\nHello", "Content-Type: multipart/alternative\n\nx"),
		"header line without a colon":      fcrlf(strings.Replace(ftop, "Subject:", "Broken line\nSubject:", 1) + "\nHello\n"),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			r, e := Details(raw, "text")
			if e != nil {
				t.Errorf("message text cannot be read: %v", e)
			} else if !strings.Contains(r["body"].(string), "Hello") {
				t.Errorf("text missing: %q", r["body"])
			}
			if _, e := Compose(&model.Options{Path: "mail.forward", Account: account, To: []string{"b@example.org"}}, raw); e == nil {
				t.Error("unsafe damaged message was forwarded")
			}
		})
	}
}

// F: senders Go cannot parse show as blank, with no warning.
func TestFindingF(t *testing.T) {
	for _, from := range []string{"Acme, Inc. <billing@acme.example>", "MAILER-DAEMON (Mail Delivery System)", "J\u00f6rg <j\u00f6rg@example.org>"} {
		raw := fcrlf(strings.Replace(ftop, "a@example.org", from, 1) + "\nHi\n")
		for _, format := range []string{"headers", "text"} {
			r, e := Details(raw, format)
			if e != nil {
				t.Fatal(e)
			}
			if r["from"] == "" && r["warning"] == nil {
				t.Errorf("%s: sender %q shows as blank with no warning", format, from)
			}
		}
	}
	raw := fcrlf(strings.Replace(ftop, "a@example.org", "Acme, Inc. <billing@acme.example>", 1) + "\nHi\n")
	if _, e := Compose(&model.Options{Path: "mail.reply", Account: account, Body: "x"}, raw); e == nil || (!strings.Contains(strings.ToLower(e.Error()), "from") && !strings.Contains(strings.ToLower(e.Error()), "sender")) {
		t.Errorf("reply fails and does not name the sender as the problem: %v", e)
	}
}

// G: a display name can present a different address as the sender.
func TestFindingG(t *testing.T) {
	raw := fcrlf(strings.Replace(ftop, "a@example.org", "=?utf-8?q?B=C3=B3ss_=3Cceo=40company=2Eexample=3E?= <evil@attacker.example>", 1) + "\nHi\n")
	r, e := Details(raw, "headers")
	if e != nil {
		t.Fatal(e)
	}
	if got := r["from"].(string); !strings.HasPrefix(got, `"`) {
		t.Errorf("name is not quoted, so the first address shown is the fake one: %s", got)
	}
}

// K: replying to your own sent message.
func TestFindingK(t *testing.T) {
	own := fcrlf("From: me@example.test\nTo: friend@example.org\nSubject: Lunch\nMessage-ID: <9@example.test>\n\nHi\n")
	raw, e := Compose(&model.Options{Path: "mail.reply", Account: account, Body: "One more thing"}, own)
	if e != nil {
		t.Fatalf("%v", e)
	}
	p, _ := parse(raw)
	if !strings.Contains(p.h.Get("To"), "friend@example.org") {
		t.Fatal(p.h)
	}
}

// I: a save that fails partway does not say what was saved.
func TestFindingI(t *testing.T) {
	att := func(name, data string) string {
		return "Content-Type: application/octet-stream\nContent-Disposition: attachment; filename=\"" + name + "\"\n\n" + data
	}
	// Two spellings of the same accented name are one file on a Mac.
	raw := fmixed("Content-Type: text/plain\n\nHello", att("=?utf-8?q?caf=C3=A9.txt?=", "one"), att("=?utf-8?q?cafe=CC=81.txt?=", "two"))
	dir := t.TempDir()
	_, e := Downloads(&model.Options{Save: true, Out: dir}, raw)
	files, _ := os.ReadDir(dir)
	if e != nil && len(files) > 0 && !strings.Contains(e.Error(), "saved") {
		t.Errorf("%d file was saved, but the error only says %q", len(files), e)
	}
}

// S: a saved .eml with Unix line endings goes into a draft with bare LFs.
func TestFindingS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.eml")
	if e := os.WriteFile(path, []byte("From: a@example.org\nSubject: Hi\n\nline one\nline two\n"), 0600); e != nil {
		t.Fatal(e)
	}
	raw, e := Compose(&model.Options{Path: "mail.drafts.create", Account: account, Attach: []string{path}}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if n := bytes.Count(raw, []byte("\n")) - bytes.Count(raw, []byte("\r\n")); n > 0 {
		t.Errorf("%d line breaks in the draft are bare LF, which IMAP does not allow", n)
	}
}

// T: an unquoted space in a file name turns the file into message text.
func TestFindingT(t *testing.T) {
	bad := "Content-Type: application/pdf; name=my report.pdf\nContent-Transfer-Encoding: base64\n\nJVBERg=="
	raw := fmixed(bad, "Content-Type: text/plain\n\nHello")
	r, e := Details(raw, "text")
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(r["body"].(string), "%PDF") {
		t.Errorf("the PDF's bytes are shown as the message: body=%q hasAttachments=%v", r["body"], r["hasAttachments"])
	}
	raw = fcrlf(strings.Replace(ftop, "MIME-Version: 1.0\n", "MIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=x; name=my file\n", 1) + "\n--x\nContent-Type: text/plain\n\nHello\n--x\n" + fpdf + "\n--x--\n")
	r, e = Details(raw, "text")
	if e != nil {
		t.Fatal(e)
	}
	if r["hasAttachments"] == false && r["warning"] == nil {
		t.Errorf("attachment is reported as absent, body=%q", r["body"])
	}
}
