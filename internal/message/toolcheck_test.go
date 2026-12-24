package message

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestExplicitRecipientsRejectEmptyGroups(t *testing.T) {
	for _, value := range []string{"g:;", "undisclosed-recipients:;", "a@example.test, ", "a@example.test, (comment)", "a@localhost", "a@-b.com", "a@b-.com"} {
		if _, err := ValidateRecipients([]string{value}); err == nil {
			t.Errorf("accepted %q", value)
		}
		for _, path := range []string{"mail.send", "mail.reply", "mail.forward", "mail.drafts.create", "mail.drafts.update"} {
			_, err := Compose(&model.Options{Path: path, Account: account, To: []string{value}, CC: []string{"valid@example.test"}}, []byte("From: sender@example.test\r\nTo: keep@example.test\r\n\r\nbody"))
			if err == nil {
				t.Errorf("%s accepted %q", path, value)
			}
		}
	}
	if _, err := ValidateRecipients([]string{"good@example.test", "g:;"}); err == nil {
		t.Fatal("empty repeated flag accepted")
	}
	for _, value := range []string{`"a,b"@example.test`, `"a@b"@example.test`, `"a b"@example.test`, `"Comma, Name" <a@example.test>`, `Friends: a@example.test, b@example.test;`, `a@[127.0.0.1]`} {
		if _, err := ValidateRecipients([]string{value}); err != nil {
			t.Errorf("rejected %q: %v", value, err)
		}
	}
}

func TestEmptyReplyToGroupFallsBack(t *testing.T) {
	out := composeTest(t, &model.Options{Path: "mail.reply", ReplyAll: true}, []byte("From: sender@example.test\r\nReply-To: g:;\r\nTo: undisclosed-recipients:;\r\n\r\nbody"))
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	r, err := envelope(p)
	if err != nil || len(r) != 1 || r[0] != "sender@example.test" {
		t.Fatal(r, err)
	}
}

func TestSelfClosingHiddenHTML(t *testing.T) {
	for _, tag := range []string{"script", "style", "title"} {
		if got := htmlText("<" + tag + "/>Hello world"); got != "Hello world" {
			t.Errorf("%s: %q", tag, got)
		}
	}
}

func TestDraftBodyPreservesSecondaryText(t *testing.T) {
	raw := []byte("From: me@example.test\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nprimary\r\n--x\r\nContent-Type: text/plain\r\n\r\nsecondary\r\n--x--\r\n")
	out := composeTest(t, &model.Options{Path: "mail.drafts.update", Body: "new"}, raw)
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.children) != 2 || string(p.children[1].data) != "secondary" {
		t.Fatalf("secondary text lost: %s", out)
	}
}

func TestDraftBodyRefusesComplexRelationships(t *testing.T) {
	for _, kind := range []string{"multipart/related", "multipart/signed", "multipart/encrypted", "multipart/report"} {
		raw := []byte("From: me@example.test\r\nContent-Type: " + kind + "; boundary=x; type=\"text/html\"\r\n\r\n--x\r\nContent-Type: text/html\r\n\r\nprimary\r\n--x\r\nContent-Type: image/png\r\nContent-ID: <asset>\r\n\r\nimage\r\n--x--\r\n")
		if _, err := Compose(&model.Options{Path: "mail.drafts.update", Account: account, Body: "new"}, raw); err == nil {
			t.Errorf("accepted %s body replacement", kind)
		}
	}
}

func TestDerivedSubjectNormalizesControls(t *testing.T) {
	for _, path := range []string{"mail.reply", "mail.forward"} {
		raw := []byte("From: sender@example.test\r\nSubject: =?utf-8?q?Part1=09Part2=00=7FPart3?=\r\n\r\nbody")
		out := composeTest(t, &model.Options{Path: path, To: []string{"other@example.test"}}, raw)
		p, err := parse(out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(decode(p.h.Get("Subject")), "Part1 Part2 Part3") {
			t.Fatal(p.h.Get("Subject"))
		}
	}
	if _, err := Compose(&model.Options{Path: "mail.send", Account: account, To: []string{"other@example.test"}, Subject: "user\tvalue"}, nil); err == nil {
		t.Fatal("unsafe explicit subject accepted")
	}
}

func TestAttachmentBoundsAndCharset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.txt")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	p := newBody("body", false)
	if err := addFiles(p, []string{path}); err != nil {
		t.Fatal(err)
	}
	_, params := p.children[1].kind()
	if params["charset"] == "" {
		t.Fatal("text attachment charset discarded")
	}
	if err := addFiles(p, []string{filepath.Dir(path)}); err == nil {
		t.Fatal("directory attachment accepted")
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(maxAttachmentBytes + 1)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	before := p.wire()
	if err := addFiles(p, []string{path}); err == nil {
		t.Fatal("oversize attachment accepted")
	}
	if !bytes.Equal(p.children[1].data, []byte("hello")) || len(before) == 0 {
		t.Fatal("failed attachment changed original")
	}
}

func TestAttachmentFIFORejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "attachment.pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readAttachment(path); err == nil {
		t.Fatal("FIFO accepted")
	}
}

func TestIncomingAddressRulesRemainLenient(t *testing.T) {
	for _, value := range []string{"g:;", "a@localhost", "a@example.test, "} {
		if _, err := ValidateAddresses([]string{value}); err != nil {
			t.Errorf("incoming %q rejected: %v", value, err)
		}
	}
	out := composeTest(t, &model.Options{Path: "mail.drafts.update", To: []string{""}}, []byte("From: me@example.test\r\nTo: keep@example.test\r\n\r\nbody"))
	p, err := parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if p.h.Get("To") != "" {
		t.Fatal("explicit draft clearing lost")
	}
}
