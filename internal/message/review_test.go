package message

import (
	"bytes"
	"github.com/sghanna/yhmcli/internal/model"
	"mime"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
)

func TestHeaderlessMultipartRoundTrip(t *testing.T) {
	for _, value := range []string{"", "hello", "First\r\n\r\nSecond"} {
		t.Run(value, func(t *testing.T) {
			raw := []byte("Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\n\r\n" + value + "\r\n--x--\r\n")
			p, e := parse(raw)
			if e != nil {
				t.Fatal(e)
			}
			round, e := parse(p.wire())
			if e != nil {
				t.Fatal(e)
			}
			if len(round.children) != 1 || string(round.children[0].data) != value {
				t.Fatalf("body changed: %#v", round.children)
			}
		})
	}
}
func TestRootAttachmentBodyUpdate(t *testing.T) {
	for _, header := range []string{"Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=a.bin", "Content-Type: text/plain; name=note.txt", "Content-Type: message/rfc822"} {
		t.Run(header, func(t *testing.T) {
			data := "original bytes"
			if strings.Contains(header, "rfc822") {
				data = "From: nested@example.test\r\n\r\nnested body"
			}
			src := []byte("From: me@example.test\r\n" + header + "\r\n\r\n" + data)
			out := composeTest(t, &model.Options{Path: "mail.drafts.update", Body: "new"}, src)
			p, e := parse(out)
			if e != nil {
				t.Fatal(e)
			}
			files := attachments(p)
			if len(files) != 1 || !bytes.Equal(files[0].data, []byte(data)) {
				t.Fatalf("attachment changed: %#v", files)
			}
			if strings.TrimSpace(body(p, "text")) != "new" {
				t.Fatal("missing new body")
			}
		})
	}
}
func TestRelatedParametersAndBoundaryCollision(t *testing.T) {
	p, e := parse([]byte("Content-Type: multipart/related; type=\"text/html\"; start=\"<root>\"; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\nContent-ID: <root>\r\n\r\nhello\r\n--b--\r\n"))
	if e != nil {
		t.Fatal(e)
	}
	p.children[0].data = []byte("before\r\n--b\r\nafter")
	out := p.wire()
	round, e := parse(out)
	if e != nil {
		t.Fatal(e)
	}
	_, params := round.kind()
	if params["type"] != "text/html" || params["start"] != "<root>" {
		t.Fatal(params)
	}
	if len(round.children) != 1 || !bytes.Equal(round.children[0].data, p.children[0].data) {
		t.Fatal("boundary collision changed payload")
	}
}
func TestBodyUpdatePreservesUnnamedInlineAndBinary(t *testing.T) {
	p := newBody("old", false)
	p.h.Set("From", account)
	for _, h := range []textproto.MIMEHeader{{"Content-Type": {"image/png"}, "Content-Disposition": {"inline"}, "Content-Id": {"<asset>"}}, {"Content-Type": {"application/octet-stream"}}} {
		attachPart(p, &part{h: h, data: []byte{0, 255, 12}})
	}
	out := composeTest(t, &model.Options{Path: "mail.drafts.update", Body: "new"}, p.wire())
	round, e := parse(out)
	if e != nil {
		t.Fatal(e)
	}
	if len(round.children) != 3 || !bytes.Equal(round.children[1].data, []byte{0, 255, 12}) || round.children[1].h.Get("Content-ID") != "<asset>" || !bytes.Equal(round.children[2].data, []byte{0, 255, 12}) {
		t.Fatal("inline/nonbody content lost")
	}
}
func TestHTMLOptionalHeadAndRawText(t *testing.T) {
	for _, s := range []string{"<head><meta charset=utf-8><body><p>Hello</p></body>", "<head><title>Hi</title><p>Hello", `<script>var x = "<script>";</script><p>Hello</p>`, `<style>.x:after {content:"</head>"}</style><p>Hello</p>`} {
		if got := htmlText(s); got != "Hello" {
			t.Errorf("%q => %q", s, got)
		}
	}
}
func TestAddressRoundTripAndRecipientIdentity(t *testing.T) {
	for _, s := range []string{`"a@b"@example.test`, `"a,b"@example.test`, `"a b"@example.test`} {
		a, e := ValidateAddresses([]string{s})
		if e != nil {
			t.Fatal(e)
		}
		parsed, e := mail.ParseAddress(a[0])
		if e != nil {
			t.Fatal(e)
		}
		again, e := ValidateAddresses(a)
		if e != nil || again[0] != a[0] {
			t.Fatal("unstable quoting", a, again, e)
		}
		p := &part{h: textproto.MIMEHeader{"To": a}}
		recipients, e := envelope(p)
		if e != nil {
			t.Fatal(e)
		}
		envelopeAddress, e := mail.ParseAddress(recipients[0])
		if e != nil || envelopeAddress.Address != parsed.Address {
			t.Fatal("envelope changed mailbox", recipients, e)
		}
	}
	p := &part{h: textproto.MIMEHeader{"To": {"alice@example.test, alice@EXAMPLE.TEST, Alice@example.test"}}}
	r, e := envelope(p)
	if e != nil || len(r) != 2 || r[0] != "alice@example.test" || r[1] != "Alice@example.test" {
		t.Fatal(r, e)
	}
}
func TestReplyEmptyGroupsAndEmptyReplyTo(t *testing.T) {
	src := []byte("From: sender@example.test\r\nReply-To: \r\nTo: undisclosed-recipients:;\r\nCc: Sender@example.test\r\n\r\noriginal")
	out := composeTest(t, &model.Options{Path: "mail.reply", ReplyAll: true, Body: "reply"}, src)
	p, e := parse(out)
	if e != nil {
		t.Fatal(e)
	}
	r, e := envelope(p)
	if e != nil || len(r) != 2 {
		t.Fatal(r, e)
	}
	if _, e := ValidateAddresses([]string{""}); e == nil {
		t.Fatal("empty explicit address accepted")
	}
	if _, e := ValidateAddresses([]string{"not an address"}); e == nil {
		t.Fatal("invalid recipient accepted")
	}
}
func TestPreservesMultipartContentTypeParameters(t *testing.T) {
	for _, kind := range []string{"multipart/related", "multipart/report", "multipart/signed"} {
		p := &part{h: textproto.MIMEHeader{"Content-Type": {mime.FormatMediaType(kind, map[string]string{"boundary": "old", "type": "text/html", "start": "<root>", "protocol": "application/test", "micalg": "test"})}}, children: []*part{newBody("payload", false)}}
		round, e := parse(p.wire())
		if e != nil {
			t.Fatal(e)
		}
		_, params := round.kind()
		if params["start"] != "<root>" || params["type"] != "text/html" || params["protocol"] != "application/test" || params["micalg"] != "test" {
			t.Fatal(params)
		}
	}
}

func TestGlobalAttachedMessageBlindHeaders(t *testing.T) {
	src := []byte("Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\ncover\r\n--x\r\nContent-Type: message/global\r\n\r\nFrom: sender@example.test\r\nBcc: secret@example.test\r\n\r\ninner\r\n--x--\r\n")
	p, e := parse(src)
	if e != nil {
		t.Fatal(e)
	}
	stripBlind(p)
	out := p.wire()
	if bytes.Contains(out, []byte("secret@example.test")) {
		t.Fatal("message/global blind header leaked")
	}
	round, e := parse(out)
	if e != nil || len(attachments(round)) != 1 {
		t.Fatal(e)
	}
}
func TestHeaderAttachmentSummary(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   any
	}{{"Content-Type: multipart/mixed; boundary=missing", nil}, {"Content-Type: text/plain", false}, {"Content-Type: text/plain; name=a.txt", true}} {
		row, e := Details([]byte(tc.header+"\r\n\r\n"), "headers")
		if e != nil {
			t.Fatal(e)
		}
		v, present := row["hasAttachments"]
		if !present || v != tc.want {
			t.Fatal(row)
		}
	}
}
