package mailbox

import (
	"bufio"
	"errors"
	"github.com/sghanna/yhmcli/internal/model"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

const plainStructure = `("TEXT" "PLAIN" ("CHARSET" "UTF-8") NIL NIL "7BIT" 12 1 NIL NIL NIL)`
const attachedStructure = `("APPLICATION" "PDF" ("NAME" "report.pdf") NIL NIL "BASE64" 12 NIL ("INLINE" ("FILENAME" "report.pdf")) NIL)`

func TestAttachmentStructures(t *testing.T) {
	tests := []struct {
		s    string
		want bool
		bad  bool
	}{
		{plainStructure, false, false}, {attachedStructure, true, false},
		{`("IMAGE" "PNG" NIL NIL NIL "BASE64" 10 NIL ("ATTACHMENT" NIL))`, true, false},
		{`("TEXT" "PLAIN" ("NAME*0*" "utf-8''notes") NIL NIL "7BIT" 12 1)`, true, false},
		{`(` + plainStructure + attachedStructure + ` "MIXED" NIL NIL)`, true, false},
		{`("MESSAGE" "RFC822" NIL NIL NIL "7BIT" 100 NIL ` + attachedStructure + ` 4 NIL NIL)`, true, false},
		{`("TEXT" "PLAIN")`, false, true}, {`NIL`, false, true},
	}
	for _, tt := range tests {
		p := imapValues{text: tt.s}
		v, e := p.value(0)
		if e != nil {
			t.Fatal(e)
		}
		got, e := attachmentBody(v)
		if (e != nil) != tt.bad || got != tt.want {
			t.Errorf("%s: %v %v", tt.s, got, e)
		}
	}
	p := imapValues{text: `("APPLICATION" "PDF" ("NAME" {5}) NIL NIL "BASE64" 12 NIL NIL)`, literals: [][]byte{[]byte("a.pdf")}}
	v, e := p.value(0)
	if e != nil {
		t.Fatal(e)
	}
	if got, e := attachmentBody(v); !got || e != nil {
		t.Fatalf("literal filename: %v %v", got, e)
	}
}
func TestBoundedHeaderOnlyAttachmentSearch(t *testing.T) {
	w := newWire()
	w.structures = map[uint32]string{101: plainStructure, 102: attachedStructure}
	b := w.start(t)
	result, e := b.listing(&model.Options{Path: "mail.search", Folder: "INBOX", HasAttachment: true, NoBody: true, Query: "report", ScanLimit: 10, Top: 25})
	if e != nil {
		t.Fatal(e)
	}
	rows := result["results"].([]model.Row)
	if len(rows) != 1 || rows[0]["hasAttachments"] != true {
		t.Fatalf("rows %#v", rows)
	}
	for _, cmd := range w.commands {
		if strings.Contains(cmd, "BODY.PEEK[]") || strings.Contains(cmd, " TEXT ") {
			t.Fatalf("body access %s", cmd)
		}
	}
	joined := strings.Join(w.commands, "\n")
	if !strings.Contains(joined, "BODY.PEEK[HEADER]") || !strings.Contains(joined, "BODYSTRUCTURE") || !strings.Contains(joined, `OR FROM "report" SUBJECT "report"`) {
		t.Fatal(joined)
	}
}
func TestBoundedSeedReserveAndValidity(t *testing.T) {
	w := newWire()
	b := w.start(t)
	id := encodeID(testAccount, "INBOX", 777, 101)
	result, e := b.listing(&model.Options{Path: "mail.thread", ID: id, ScanLimit: 1, Top: 50})
	if e != nil {
		t.Fatal(e)
	}
	rows := result["results"].([]model.Row)
	if len(rows) != 1 || rows[0]["id"] != id {
		t.Fatalf("%#v", result)
	}
	for _, cmd := range w.commands {
		if strings.Contains(cmd, "BODY.PEEK[]") {
			t.Fatal(cmd)
		}
	}
	_, e = b.listing(&model.Options{Path: "mail.thread", ID: encodeID(testAccount, "INBOX", 778, 101), ScanLimit: 1, Top: 50})
	if e == nil {
		t.Fatal("stale UIDVALIDITY accepted")
	}
}
func TestBoundedUnknownAttachmentWarns(t *testing.T) {
	w := newWire()
	w.structures = map[uint32]string{101: plainStructure}
	b := w.start(t)
	result, e := b.listing(&model.Options{Path: "mail.search", Folder: "INBOX", HasAttachment: true, ScanLimit: 10, Top: 25})
	if e != nil {
		t.Fatal(e)
	}
	if result["warning"] == nil {
		t.Fatalf("missing warning %#v", result)
	}
}

func TestBoundedSeedScopeAndQueryValidation(t *testing.T) {
	w := newWire()
	b := w.start(t)
	_, e := b.listing(&model.Options{Path: "mail.thread", ID: encodeID(testAccount, "Secret", 777, 101), Folders: []string{"INBOX"}, Set: map[string]bool{"folder": true}, ScanLimit: 10, Top: 50})
	if e == nil || !strings.Contains(e.Error(), "outside") {
		t.Fatalf("scope error: %v", e)
	}
	for _, cmd := range w.commands {
		if strings.HasPrefix(cmd, "EXAMINE ") || strings.HasPrefix(cmd, "UID FETCH ") {
			t.Fatalf("accessed excluded seed: %s", cmd)
		}
	}
	_, e = b.listing(&model.Options{Path: "mail.search", NoBody: true, Query: "café", Folder: "INBOX", ScanLimit: 10, Top: 25})
	if e == nil || !strings.Contains(e.Error(), "ASCII") {
		t.Fatalf("query error: %v", e)
	}
}

func TestInterruptedReadRetiresSession(t *testing.T) {
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	c := &client{conn: a, reader: bufio.NewReader(a), timeout: time.Second}
	go func() {
		defer z.Close()
		_, _ = bufio.NewReader(z).ReadString('\n')
		_, _ = io.WriteString(z, "* 1 FETCH (BODY[HEADER] {100}\r\nPartial")
	}()
	if _, err := c.command("read", "UID FETCH 1 (BODY.PEEK[HEADER])", nil); err == nil || !c.broken {
		t.Fatal(err)
	}
	before := c.tag
	if _, err := c.command("select", "EXAMINE Archive", nil); !errors.Is(err, errTransport) || c.tag != before {
		t.Fatal("connection reused", err)
	}
}
