package message

import (
	"bytes"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestOwnReplyRecipients(t *testing.T) {
	for _, tc := range []struct {
		from, replyTo string
		all           bool
		want          string
	}{
		{"Me <ME@example.test>", "", false, "a@example.org,b@example.org"},
		{"me@example.test", "", true, "a@example.org,b@example.org,c@example.org"},
		{"me@example.test", "route@example.org", false, "route@example.org"},
		{"sender@example.org", "", false, "sender@example.org"},
	} {
		raw := []byte("From: " + tc.from + "\r\nReply-To: " + tc.replyTo + "\r\nTo: a@example.org, me@example.test, b@example.org\r\nCc: a@example.org, c@example.org\r\nBcc: secret@example.org\r\n\r\nhello")
		out, err := Compose(&model.Options{Path: "mail.reply", Account: account, ReplyAll: tc.all, Body: "follow up"}, raw)
		if err != nil {
			t.Error(tc, err)
			continue
		}
		p, err := parse(out)
		if err != nil {
			t.Fatal(err)
		}
		got, err := envelope(p)
		if err != nil || strings.Join(got, ",") != tc.want {
			t.Errorf("%+v got %q, %v", tc, got, err)
		}
	}
}

func TestNoRecipientFallbackOnUntrustedReplyTo(t *testing.T) {
	for _, tc := range []struct{ headers, problem string }{
		{"From: outsider@example.org\r\nReply-To: me@example.test", "recipient"},
		{"From: Broken, Name <other@example.org>", "From"},
		{"From: other@example.org\r\nReply-To: malformed", "Reply-To"},
	} {
		_, err := Compose(&model.Options{Path: "mail.reply", Account: account, Body: "follow up"}, []byte(tc.headers+"\r\nTo: bystander@example.org\r\n\r\nhello"))
		if err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("expected %q problem, got %v", tc.problem, err)
		}
	}
}

func TestAttachedMessageWireLineEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unix.eml")
	payload := []byte{0, 1, 10, 13, 3, 255}
	inner := []byte("From: original@example.org\nBcc: secret@example.org\nContent-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/plain\n\nA\nB\r\nC\n--b\nContent-Type: application/octet-stream\nContent-Disposition: attachment; filename=data.bin\n\n")
	inner = append(inner, payload...)
	inner = append(inner, []byte("\n--b--\n")...)
	if err := os.WriteFile(path, inner, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := Compose(&model.Options{Path: "mail.drafts.create", Account: account, Attach: []string{path}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) || bytes.Contains(raw, []byte("secret@example.org")) {
		t.Error("invalid draft wire format")
	}
	p, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	files := attachments(p)
	if len(files) != 1 {
		t.Fatal(len(files))
	}
	if _, err = mail.ReadMessage(bytes.NewReader(files[0].data)); err != nil {
		t.Fatal(err)
	}
	q, err := parse(files[0].data)
	if err != nil {
		t.Fatal(err)
	}
	got := attachments(q)
	if len(got) != 1 || !bytes.Equal(got[0].data, payload) {
		t.Fatal("binary payload changed")
	}
}

func TestAttachedMessageTransferTypes(t *testing.T) {
	for _, tc := range []struct {
		name, kind, encoding, body string
		reject                     bool
	}{
		{"unknown", "application/octet-stream", "x-uuencode", "begin 644 a\n#0V%T\n\140\nend", true},
		{"status", "message/delivery-status", "7bit", "Reporting-MTA: dns; mx.example.org\n\nAction: failed\nStatus: 5.0.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "attached.eml")
			data := "From: author@example.org\nContent-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: " + tc.kind + "\nContent-Transfer-Encoding: " + tc.encoding + "\n\n" + tc.body + "\n--x--\n"
			if err := os.WriteFile(file, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			wire, err := Compose(&model.Options{Path: "mail.drafts.create", Account: account, Attach: []string{file}}, nil)
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "transfer encoding") || len(wire) > 0 {
					t.Fatalf("expected a transfer encoding error, got %v and %d bytes", err, len(wire))
				}
				return
			}
			if err != nil || !bytes.Contains(wire, []byte("Content-Transfer-Encoding: 7bit\r\n")) || !bytes.Contains(wire, []byte(strings.ReplaceAll(tc.body, "\n", "\r\n"))) {
				t.Fatalf("delivery report was recoded: %v, %q", err, wire)
			}
		})
	}
}
