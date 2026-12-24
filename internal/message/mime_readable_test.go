package message

import (
	"github.com/sghanna/yhmcli/internal/model"
	"os"
	"strings"
	"testing"
)

func TestReadableMIMESiblingRecovery(t *testing.T) {
	bad := "Content-Type: application/pdf; name=broken.pdf\nContent-Transfer-Encoding: base64\n\n!!"
	raw := fmixed("Content-Type: text/plain\n\nBefore", bad, "Bad header\n\njunk", "Content-Type: text/html\n\n<p>After</p>", fpdf)
	row, err := Details(raw, "text")
	if err != nil || row["warning"] == nil || !strings.Contains(row["body"].(string), "Before") || !strings.Contains(row["body"].(string), "After") {
		t.Fatalf("lost siblings or warning: %v %v", row, err)
	}
	listing, err := Downloads(&model.Options{}, raw)
	if err != nil {
		t.Fatal(err)
	}
	files := listing["results"].([]model.Row)
	if len(files) != 3 || files[0]["available"] != false || files[1]["available"] != false {
		t.Fatalf("missing damaged metadata: %v", files)
	}
	dir := t.TempDir()
	if _, err = Downloads(&model.Options{AttachmentID: "1", Out: dir}, raw); err == nil {
		t.Fatal("saved broken attachment")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("broken bytes left on disk")
	}
	if _, err = Downloads(&model.Options{AttachmentID: "3", Out: dir}, raw); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dir + "/r.pdf")
	if err != nil || string(got) != "%PDF" {
		t.Fatalf("good attachment changed %q %v", got, err)
	}
}

func TestReadableAlternativeAndMixedBody(t *testing.T) {
	alternative := "Content-Type: multipart/alternative; boundary=a\n\n--a\nContent-Type: text/plain\n\nSame words\n--a\nContent-Type: text/html\n\n<p>Same words</p>\n--a--"
	raw := fmixed(alternative, "Content-Type: text/plain\n\nAfter", "Content-Type: text/plain; name=note.txt\n\nAttachment words")
	for _, format := range []string{"text", "html", "full"} {
		row, err := Details(raw, format)
		if err != nil {
			t.Fatal(err)
		}
		text := row["body"].(string)
		if strings.Count(text, "Same words") != 1 || !strings.Contains(text, "After") || strings.Contains(text, "Attachment words") {
			t.Fatalf("bad body selection %s: %q", format, text)
		}
	}
}

func TestUnreadableHeaderStaysError(t *testing.T) {
	if _, err := Details([]byte("bad header\r\n\r\nbody"), "text"); err == nil {
		t.Fatal("accepted wholly malformed headers")
	}
}

func TestIncompleteMIMEOutgoingFailsClosed(t *testing.T) {
	raw := fmixed("Content-Type: text/plain\n\nGood", "Content-Type: application/octet-stream; name=a.bin\nContent-Transfer-Encoding: quoted-printable\n\nmeaningful=")
	if _, err := Compose(&model.Options{Path: "mail.forward", Account: account, To: []string{"b@example.org"}}, raw); err == nil {
		t.Fatal("forwarded ambiguous truncated payload")
	}
}
