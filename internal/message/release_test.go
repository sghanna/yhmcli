package message

import (
	"bytes"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestReleaseReplyExcludesMixedCaseSelf(t *testing.T) {
	raw := []byte("From: sender@example.test\r\nTo: Me@Example.Test\r\nCc: ME@example.test\r\n\r\nhello")
	out := composeTest(t, &model.Options{Path: "mail.reply", ReplyAll: true}, raw)
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	recipients, err := envelope(p)
	if err != nil || len(recipients) != 1 || recipients[0] != "sender@example.test" {
		t.Fatal(recipients, err)
	}
}

func TestReleaseInternationalAddresses(t *testing.T) {
	for _, tc := range []struct{ encoded, decoded string }{
		{"=?windows-1252?Q?Ren=E9?=", "René"},
		{"=?iso-8859-2?Q?=A3ukasz?=", "Łukasz"},
		{"=?GB2312?B?1tDOxA==?=", "中文"},
		{"=?utf-8?q?Ren=C3=A9?=", "René"},
	} {
		t.Run(tc.encoded, func(t *testing.T) {
			raw := []byte("From: " + tc.encoded + " <sender@example.test>\r\nTo: " + tc.encoded + " <other@example.test>\r\n\r\nhello")
			row, err := Details(raw, "headers")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(row["from"].(string), tc.decoded) || !strings.Contains(row["to"].([]string)[0], tc.decoded) {
				t.Fatal(row)
			}
			out := composeTest(t, &model.Options{Path: "mail.reply"}, raw)
			p, err := parse(out)
			if err != nil {
				t.Fatal(err)
			}
			a, err := mail.ParseAddress(p.h.Get("To"))
			if err != nil || a.Name != tc.decoded || a.Address != "sender@example.test" {
				t.Fatal(a, err)
			}
		})
	}
}

func TestReleaseFoldedHeaders(t *testing.T) {
	recipients := []string{}
	for i := 0; i < 60; i++ {
		recipients = append(recipients, fmt.Sprintf("Recipient %d <recipient%d@example.test>", i, i))
	}
	raw := []byte("From: sender@example.test\r\nMessage-ID: <child@example.test>\r\nReferences: " + strings.Repeat("<ancestor@example.test> ", 80) + "\r\nX-Long: " + strings.Repeat("word ", 600) + "\r\n\r\nbody")
	for _, tc := range []struct {
		name     string
		options  *model.Options
		original []byte
	}{
		{"recipients", &model.Options{Path: "mail.send", To: recipients}, nil},
		{"reply", &model.Options{Path: "mail.reply"}, raw},
		{"forward", &model.Options{Path: "mail.forward", To: []string{"other@example.test"}}, raw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := composeTest(t, tc.options, tc.original)
			for _, line := range bytes.Split(out, []byte("\r\n")) {
				if len(line) > 998 {
					t.Fatalf("line has %d bytes", len(line))
				}
			}
			p, err := parse(out)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "recipients" {
				a, err := mail.ParseAddressList(p.h.Get("To"))
				if err != nil || len(a) != 60 {
					t.Fatal(len(a), err)
				}
			}
			if tc.name == "reply" && len(refsRE.FindAllString(p.h.Get("References"), -1)) != 81 {
				t.Fatal("references lost")
			}
		})
	}
}

func TestReleaseEMLAttachmentAndMIMEVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "attached.EML")
	if err := os.WriteFile(path, []byte("From: inner@example.test\r\nBcc: hidden@example.test\r\nResent-Bcc: hidden2@example.test\r\n\r\ninner"), 0600); err != nil {
		t.Fatal(err)
	}
	out := composeTest(t, &model.Options{Path: "mail.drafts.attach", File: path}, []byte("From: me@example.test\r\n\r\noriginal"))
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if p.h.Get("MIME-Version") != "1.0" {
		t.Fatal("missing MIME-Version")
	}
	files := attachments(p)
	if len(files) != 1 || files[0].meta["contentType"] != "message/rfc822" || bytes.Contains(files[0].data, []byte("hidden")) {
		t.Fatal(files)
	}
}

func TestReleaseReferencesDiscardControls(t *testing.T) {
	for _, control := range []byte{0, 1, 8, 14, 31, 127} {
		raw := []byte("From: sender@example.test\r\nMessage-ID: <child@example.test>\r\nReferences: <good@example.test> <a" + string(control) + "b@example.test>\r\n\r\nhello")
		out := composeTest(t, &model.Options{Path: "mail.reply"}, raw)
		p, err := parse(out)
		if err != nil {
			t.Fatal(err)
		}
		if p.h.Get("References") != "<good@example.test> <child@example.test>" {
			t.Fatalf("unsafe references %q", p.h.Get("References"))
		}
	}
}

func TestReleaseEncodedAttachedMessage(t *testing.T) {
	p, err := parse([]byte("Content-Type: message/rfc822\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nFrom: sender@example.test\r\n\r\nhello=3Dworld"))
	if err != nil {
		t.Fatal(err)
	}
	out := p.wire()
	round, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if round.h.Get("Content-Transfer-Encoding") != "" || string(round.children[0].data) != "hello=world" {
		t.Fatalf("bad round trip %s", out)
	}
}

func TestReleaseUnbreakableHeaderRejected(t *testing.T) {
	_, err := Compose(&model.Options{Path: "mail.send", Account: account, To: []string{"other@example.test"}, Subject: strings.Repeat("x", 1000)}, nil)
	if err == nil {
		t.Fatal("unbreakable header accepted")
	}
	raw := []byte("From: sender@example.test\r\nX-Long: " + strings.Repeat("x", 1000) + "\r\n\r\nbody")
	_, err = Compose(&model.Options{Path: "mail.forward", Account: account, To: []string{"other@example.test"}}, raw)
	if err == nil {
		t.Fatal("unbreakable nested header accepted")
	}
}

func TestReleaseReplyIgnoresBlankSourceCC(t *testing.T) {
	out := composeTest(t, &model.Options{Path: "mail.reply", ReplyAll: true}, []byte("From: sender@example.test\r\nTo: undisclosed-recipients:;\r\nCc: \r\n\r\nbody"))
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	r, err := envelope(p)
	if err != nil || len(r) != 1 {
		t.Fatal(r, err)
	}
}
