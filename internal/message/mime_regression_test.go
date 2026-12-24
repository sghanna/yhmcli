package message

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestMIMERegressionConversationLinks(t *testing.T) {
	for _, tc := range []struct{ headers, want string }{
		{"In-Reply-To: <parent@example.test>\r\n", "<parent@example.test>"},
		{"References: prose\r\nReferences: <root@example.test>\r\nIn-Reply-To: <parent@example.test>\r\n", "<root@example.test>"},
		{"In-Reply-To: prose\r\nIn-Reply-To: <parent@example.test>\r\n", "<parent@example.test>"},
		{"", "<self@example.test>"},
	} {
		for _, format := range []string{"headers", "full"} {
			row, err := Details([]byte("Message-ID: <self@example.test>\r\n"+tc.headers+"\r\nbody"), format)
			if err != nil || row["conversationId"] != tc.want {
				t.Errorf("%s: got %v, %v; want %s", format, row, err, tc.want)
			}
		}
	}
}

func TestMIMERegressionUnchangedEmbeddedDownloads(t *testing.T) {
	inner := "X-Z: retained\r\nSubject: folded\r\n\tvalue\r\nBcc: private@example.test\r\nContent-Type: multipart/mixed; boundary=original\r\n\r\n--original\r\nContent-Type: text/plain\r\n\r\nbody\r\n--original--\r\n"
	raw := []byte("Content-Type: multipart/mixed; boundary=outer\r\n\r\n--outer\r\nContent-Type: message/rfc822\r\n\r\n" + inner + "\r\n--outer\r\nContent-Type: message/global\r\n\r\n" + inner + "\r\n--outer--\r\n")
	dir := t.TempDir()
	_, err := Downloads(&model.Options{Save: true, Out: dir}, raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"message-1.eml", "message-2.eml"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, []byte(inner)) {
			t.Errorf("%s not preserved: %q, %v", name, got, err)
		}
	}
}

func TestMIMERegressionEncodingRecovery(t *testing.T) {
	for _, encoded := range []string{"Y W\tJjZA", "YWJjZA==", "YWJjZA\r\n"} {
		p, err := parse([]byte("Content-Transfer-Encoding: base64\r\n\r\n" + encoded))
		if err != nil {
			t.Errorf("%q: %v", encoded, err)
			continue
		}
		if string(p.data) != "abcd" {
			t.Errorf("%q: %q", encoded, p.data)
		}
	}
	for _, encoded := range []string{"YWJjZA!", "YWJjZ", "YWJjZA=", "YWJjZA==YWJj"} {
		if _, err := parse([]byte("Content-Transfer-Encoding: base64\r\n\r\n" + encoded)); err == nil {
			t.Errorf("accepted corrupt input %q", encoded)
		}
	}
	raw := []byte("Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=a.bin\r\n\r\nall attachment bytes")
	p, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	files := attachments(p)
	if len(files) != 1 || string(files[0].data) != "all attachment bytes" {
		t.Fatalf("lost incomplete part: %#v", files)
	}
}

func TestMIMERegressionDraftBodyAddsMIMEVersion(t *testing.T) {
	raw, err := Compose(&model.Options{Path: "mail.drafts.update", Account: "me@example.test", Body: "updated"}, []byte("From: me@example.test\r\n\r\nold"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := parse(raw)
	if err != nil || p.h.Get("MIME-Version") != "1.0" {
		t.Fatalf("missing MIME-Version: %q, %v", raw, err)
	}
}

func TestMIMERegressionTruncatedEncodedAttachments(t *testing.T) {
	for _, tc := range []struct{ encoding, data string }{
		{"base64", "YWJjZA!"}, {"base64", "YWJjZ"},
		{"quoted-printable", "meaningful="}, {"quoted-printable", "meaningful= \t"},
	} {
		raw := []byte("Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=a.bin\r\nContent-Transfer-Encoding: " + tc.encoding + "\r\n\r\n" + tc.data)
		listing, err := Downloads(&model.Options{}, raw)
		if tc.encoding == "base64" {
			if err == nil {
				t.Errorf("accepted malformed base64 attachment %q", tc.data)
			}
		} else if err != nil || listing["warning"] == nil {
			t.Errorf("expected a warning for an ambiguous soft break: %v, %v", listing, err)
		}
	}
}

func TestMIMERegressionStrippedEmbeddedDownloadNeverUsesOriginal(t *testing.T) {
	raw := []byte("Content-Type: message/rfc822\r\n\r\nFrom: a@example.test\r\nContent-Type: message/global\r\n\r\nFrom: b@example.test\r\nBcc: hidden@example.test\r\nResent-Bcc: resent-hidden@example.test\r\n\r\nbody")
	p, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	stripBlind(p)
	files := attachments(p)
	if len(files) != 1 || bytes.Contains(files[0].data, []byte("hidden@example.test")) {
		t.Fatal("original blind headers returned after stripping")
	}
	for _, path := range []string{"mail.forward", "mail.drafts.update", "mail.drafts.send"} {
		source := []byte("From: me@example.test\r\nTo: to@example.test\r\nBcc: outer-hidden@example.test\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nbody\r\n--x\r\n" + string(raw) + "\r\n--x--\r\n")
		composed, err := Compose(&model.Options{Path: path, Account: "me@example.test", To: []string{"to@example.test"}, Body: "changed"}, source)
		if err != nil {
			t.Fatal(path, err)
		}
		outgoing, err := parse(composed)
		if err != nil {
			t.Fatal(err)
		}
		// Deliver removes blind headers only after deriving the SMTP envelope.
		stripBlind(outgoing)
		if bytes.Contains(outgoing.wire(), []byte("hidden@example.test")) {
			t.Fatal(path, "leaked nested blind headers")
		}
	}
}

func TestMIMERegressionIncompleteDraftPreservesAttachment(t *testing.T) {
	source := []byte("From: me@example.test\r\nTo: to@example.test\r\nBcc: outer-hidden@example.test\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nold body\r\n--x\r\nContent-Type: message/rfc822\r\n\r\nFrom: inner@example.test\r\nBcc: hidden@example.test\r\nResent-Bcc: resent-hidden@example.test\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=payload.bin\r\n\r\nAAEC/w")
	for _, path := range []string{"mail.drafts.update", "mail.drafts.send", "mail.forward"} {
		raw, err := Compose(&model.Options{Path: path, Account: "me@example.test", To: []string{"to@example.test"}, Body: "replacement"}, source)
		if err != nil {
			t.Fatal(path, err)
		}
		p, err := parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		stripBlind(p)
		wire := p.wire()
		if bytes.Contains(wire, []byte("hidden@example.test")) {
			t.Fatal(path, "blind headers leaked")
		}
		round, err := parse(wire)
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		var visit func(*part)
		visit = func(q *part) {
			if q.filename() == "payload.bin" && bytes.Equal(q.data, []byte{0, 1, 2, 255}) {
				found = true
			}
			for _, c := range q.children {
				visit(c)
			}
		}
		visit(round)
		if !found {
			t.Fatal(path, "lost recovered payload")
		}
	}
}

func TestIncompleteMessageWarnsOnReadAndDownload(t *testing.T) {
	for _, prefix := range []string{"", "Content-Type: message/rfc822\r\n\r\n"} {
		raw := []byte(prefix + "Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nlast part")
		detail, err := Details(raw, "full")
		if err != nil || detail["warning"] == nil {
			t.Errorf("read: %v %v", detail, err)
		}
		listing, err := Downloads(&model.Options{}, raw)
		if err != nil || listing["warning"] == nil {
			t.Errorf("download: %v %v", listing, err)
		}
	}
}

func TestNamedEmbeddedDownloadPreservesDecodedSource(t *testing.T) {
	inner := []byte("X-Last: z\r\nSubject: exact\r\n\tfolding\r\nBcc: hidden@example.org\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nA=20B\r\n")
	raw := []byte("Content-Type: message/global\r\nContent-Disposition: attachment; filename=original.eml\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(inner))
	dir := t.TempDir()
	_, err := Downloads(&model.Options{Out: dir, AttachmentID: "1"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "original.eml"))
	if err != nil || !bytes.Equal(got, inner) {
		t.Fatalf("download changed: %q, %v", got, err)
	}
}

func TestTransferEncodingCompatibility(t *testing.T) {
	const qp = "Content-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nhello="
	const mixed = "Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\n" + qp + "\r\n--x\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=r.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERg==\r\n--x--\r\n"
	for _, tc := range []struct {
		source string
		warn   bool
	}{
		{qp, true}, {qp + " \t", true}, {mixed, true},
		{"Content-Transfer-Encoding: base64\r\n\r\naGVsbG9=", false},
		{"Content-Transfer-Encoding: base64\r\n\r\naGVsbG9", false},
	} {
		row, err := Details([]byte(tc.source), "text")
		if err != nil || row["body"] != "hello" || (row["warning"] != nil) != tc.warn {
			t.Errorf("body %v, warning %v, err %v", row["body"], row["warning"], err)
		}
	}
	dir := t.TempDir()
	files, err := Downloads(&model.Options{Save: true, Out: dir}, []byte(mixed))
	if err != nil || files["warning"] == nil {
		t.Fatalf("PDF retrieval: %v %v", files, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "r.pdf"))
	if err != nil || string(got) != "%PDF" {
		t.Fatal(got, err)
	}
}
