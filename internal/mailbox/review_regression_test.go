package mailbox

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestReviewFetchStructuralMetadata(t *testing.T) {
	for _, prefix := range []string{"* 1 FETCH (", "* 102 uidfetch ("} {
		t.Run(prefix, func(t *testing.T) {
			w := newWire()
			w.fetchReply = prefix + `FLAGS (\Seen UID 101 RFC822xSIZE 999) X-OTHER {3}` + "\r\nfoo" + ` BODY[] {5}` + "\r\nhello" + ` UID 102 INTERNALDATE "23-Dec-2026 10:00:00 +0000" RFC822.SIZE 5)`
			b := w.start(t)
			items, err := b.fetch([]uint32{101, 102}, true)
			if err != nil || len(items) != 1 || string(items[102].raw) != "hello" || !items[102].flags[`\seen`] {
				t.Fatalf("items %#v, error %v", items, err)
			}
			if got := b.details(items[102], "headers")["size"]; got != uint64(5) {
				t.Fatalf("size %v", got)
			}
		})
	}
}
func TestReviewUIDFetchConflict(t *testing.T) {
	w := newWire()
	w.fetchReply = `* 102 UIDFETCH (UID 101 FLAGS () BODY[] "hello")`
	b := w.start(t)
	items, err := b.fetch([]uint32{101, 102}, true)
	if err == nil && len(items) > 0 {
		t.Fatalf("conflicting UIDs accepted %#v", items)
	}
}
func TestReviewEmbeddedAttachments(t *testing.T) {
	for _, sub := range []string{"RFC822", "GLOBAL"} {
		w := newWire()
		w.fetchReply = fmt.Sprintf(`* 101 uidfetch (BODYSTRUCTURE ("MESSAGE" "%s" NIL NIL NIL "7BIT" 100 NIL %s 4 NIL NIL))`, sub, plainStructure)
		b := w.start(t)
		got, err := b.attachmentMetadata([]uint32{101})
		if err != nil || !got[101] {
			t.Errorf("%s: %v %v", sub, got, err)
		}
	}
}
func TestReviewOldestWindow(t *testing.T) {
	w := newWire()
	w.uids = []uint32{101, 102, 103, 104}
	b := w.start(t)
	out, err := b.listing(&model.Options{Path: "mail.search", Folder: "INBOX", NoBody: true, Order: "oldest", ScanLimit: 1, Top: 25})
	if err != nil {
		t.Fatal(err)
	}
	rows := out["results"].([]model.Row)
	if len(rows) != 1 || rows[0]["id"] != encodeID(testAccount, "INBOX", 777, 101) || out["complete"] != false {
		t.Fatalf("%#v", out)
	}
}
func TestReviewStaleSeedFirst(t *testing.T) {
	for _, folders := range [][]string{{"INBOX", "Sent", "Archive"}, {"Archive", "INBOX", "Sent"}} {
		w := newWire()
		b := w.start(t)
		_, err := b.listing(&model.Options{Path: "mail.thread", ID: encodeID(testAccount, "Archive", 778, 101), Folders: folders, ScanLimit: 1, Top: 50})
		if err == nil {
			t.Fatal("accepted stale seed")
		}
		for _, cmd := range w.commands {
			if strings.HasPrefix(cmd, "UID SEARCH") || strings.HasPrefix(cmd, "UID FETCH") || strings.HasPrefix(cmd, "EXAMINE") && cmd != `EXAMINE "Archive"` {
				t.Errorf("unexpected command %s", cmd)
			}
		}
	}
}
func TestReviewReversedPartialRange(t *testing.T) {
	for _, tc := range []struct {
		rangeText string
		oldest    bool
		valid     bool
	}{{"-2:-1", false, true}, {"2:1", true, true}, {"-3:-1", false, false}, {"1:2", false, false}} {
		w := newWire()
		w.searchReply = `* ESEARCH (TAG "{tag}") UID PARTIAL (` + tc.rangeText + ` 101)`
		b := w.start(t)
		ids, err := b.search([]string{"UNDELETED"}, 2, tc.oldest, 0)
		if tc.valid && (err != nil || len(ids) != 1) || !tc.valid && err == nil {
			t.Errorf("%s: %v %v", tc.rangeText, ids, err)
		}
	}
}

func TestReviewFetchFlagsCannotSupplyMetadata(t *testing.T) {
	for _, prefix := range []string{"* 1 FETCH (", "* 102 UIDFETCH ("} {
		w := newWire()
		w.fetchReply = prefix + `FLAGS (\Seen UID 101 RFC822.SIZE 999) UID 102 BODY[] "UID 101 RFC822.SIZE 888 INTERNALDATE \"01-Jan-2000 00:00:00 +0000\"" INTERNALDATE "23-Dec-2026 10:00:00 +0000" RFC822.SIZE 5)`
		b := w.start(t)
		items, err := b.fetch([]uint32{101, 102}, true)
		if err != nil || len(items) != 1 || items[102].uid != 102 {
			t.Fatalf("%#v %v", items, err)
		}
		row := b.details(items[102], "headers")
		if row["size"] != uint64(5) || row["receivedDateTime"] != "2026-12-23T10:00:00+00:00" {
			t.Fatal(row)
		}
	}
}
func TestReviewEmbeddedBodyClassification(t *testing.T) {
	for _, sub := range []string{"RFC822", "GLOBAL"} {
		p := imapValues{text: fmt.Sprintf(`("MESSAGE" "%s" NIL NIL NIL "7BIT" 100 NIL %s 4 NIL NIL)`, sub, plainStructure)}
		v, err := p.value(0)
		if err != nil {
			t.Fatal(err)
		}
		yes, err := attachmentBody(v)
		if err != nil || !yes {
			t.Fatalf("%s: %v %v", sub, yes, err)
		}
	}
}
func TestReviewFetchRejectsAmbiguousAttributes(t *testing.T) {
	for _, reply := range []string{
		`* 101 UIDFETCH (UID 102 BODYSTRUCTURE ` + plainStructure + `)`,
		`* 1 FETCH (UID 101 UID 102 BODYSTRUCTURE ` + plainStructure + `)`,
	} {
		w := newWire()
		w.fetchReply = reply
		b := w.start(t)
		items, err := b.attachmentMetadata([]uint32{101, 102})
		if err != nil || len(items) != 0 {
			t.Fatalf("%#v %v", items, err)
		}
	}
}
func TestReviewSeedSelectionNotDuplicated(t *testing.T) {
	w := newWire()
	b := w.start(t)
	_, err := b.listing(&model.Options{Path: "mail.thread", ID: encodeID(testAccount, "INBOX", 777, 101), ScanLimit: 1, Top: 50})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, cmd := range w.commands {
		if strings.HasPrefix(cmd, "EXAMINE ") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d selects: %v", count, w.commands)
	}
}

func TestReviewFetchIgnoresUnsolicitedFlags(t *testing.T) {
	w := newWire()
	w.fetchReply = "* 1 FETCH (FLAGS (\\Seen))\r\n" + `* 101 UIDFETCH (FLAGS () BODY[] "hello")`
	b := w.start(t)
	items, err := b.fetch([]uint32{101}, true)
	if err != nil || string(items[101].raw) != "hello" {
		t.Fatalf("%#v %v", items, err)
	}
}

func TestFetchLiteralAndFlagTypes(t *testing.T) {
	w := newWire()
	w.fetchReply = "* 101 UIDFETCH (FLAGS (NIL UID 102) BODY[] {4}\r\n\x00\xffab)"
	b := w.start(t)
	items, err := b.fetch([]uint32{101, 102}, true)
	if err != nil || len(items) != 1 || !items[101].flags["nil"] || string(items[101].raw) != "\x00\xffab" {
		t.Errorf("literal or flag changed: %#v, %v", items, err)
	}
	w = newWire()
	w.fetchReply = "* 101 UIDFETCH (FLAGS () BODY[] invalid)"
	items, _ = w.start(t).fetch([]uint32{101}, true)
	if len(items) != 0 {
		t.Error("accepted unquoted body atom")
	}
}
