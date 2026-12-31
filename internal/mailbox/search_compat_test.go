package mailbox

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPartialOrdinarySearchFallback(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		top         int
		oldest      bool
		cursor      uint32
		want        []uint32
	}{
		{"newest excess", "* SEARCH 101 103 102", 1, false, 0, []uint32{103}},
		{"oldest excess", "* SEARCH 103 101 102", 1, true, 0, []uint32{101}},
		{"all split", "* SEARCH 101 103\r\n* SEARCH 102", 0, false, 0, []uint32{103, 102, 101}},
		{"empty", "* SEARCH", 1, false, 0, []uint32{}},
		{"cursor", "* SEARCH 101 102", 1, false, 103, []uint32{102}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWire()
			w.searchReply = tc.reply
			b := w.start(t)
			got, err := b.search([]string{"UNDELETED"}, tc.top, tc.oldest, tc.cursor)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
			var searches []string
			for _, cmd := range w.commands {
				if strings.HasPrefix(cmd, "UID SEARCH ") {
					searches = append(searches, cmd)
				}
			}
			if len(searches) != 2 || !strings.Contains(searches[0], "RETURN (PARTIAL ") || strings.Contains(searches[1], "RETURN ") {
				t.Fatalf("searches: %v", searches)
			}
			if !b.caps["PARTIAL"] || !b.uidOnly {
				t.Fatal("negotiated capabilities changed")
			}
			if tc.cursor != 0 && !strings.Contains(searches[1], "UID 1:102") {
				t.Fatal(searches)
			}
		})
	}
}

func TestPartialOrdinarySearchRejectsUnsafeResponses(t *testing.T) {
	for _, reply := range []string{
		"* SEARCH 0", "* SEARCH +1", "* SEARCH 01", "* SEARCH 4294967296", "* SEARCH 1:2", "* SEARCH 1,2", "* SEARCH NIL",
		"* SEARCH 101\r\n* ESEARCH",
		"* SEARCH 101 101", "* SEARCH 101\r\n* SEARCH 101",
		"* SEARCH 101\r\n* ESEARCH (TAG \"{tag}\") UID PARTIAL (-1:-1 101)",
		"* ESEARCH (TAG \"{tag}\") UID PARTIAL (-1:-1 101)\r\n* SEARCH 101",
		"* SEARCH 101\r\n* OK [MESSAGELIMIT 1] truncated",
	} {
		t.Run(reply, func(t *testing.T) {
			w := newWire()
			w.searchReply = reply
			b := w.start(t)
			if got, err := b.search([]string{"UNDELETED"}, 1, false, 0); err == nil {
				t.Fatalf("accepted %v", got)
			}
			n := 0
			for _, cmd := range w.commands {
				if strings.HasPrefix(cmd, "UID SEARCH ") {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("unsafe response retried %d times", n)
			}
		})
	}
}

func TestPartialOrdinarySearchRejectsOverlap(t *testing.T) {
	w := newWire()
	w.searchReply = "* SEARCH 101 103"
	b := w.start(t)
	if _, err := b.search([]string{"UNDELETED"}, 1, false, 103); err == nil || !strings.Contains(err.Error(), "overlapping") {
		t.Fatal(err)
	}
}

func TestPartialOrdinarySearchSafetyLimit(t *testing.T) {
	w := newWire()
	w.searchReply = "* SEARCH " + strings.Repeat("1 ", maxUIDs+1)
	b := w.start(t)
	if _, err := b.search([]string{"UNDELETED"}, 1, false, 0); err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatal(err)
	}
}

// A server may stop returning ESEARCH after the first page. Only the
// unambiguous first page may advance the cursor for the ordinary retry.
func TestOrdinaryRetryAfterPartialPage(t *testing.T) {
	b := oneReply(t, 2, func(cmd string) (string, time.Duration) {
		var row string
		switch cmd {
		case "UID SEARCH RETURN (PARTIAL -1:-2) UNDELETED":
			row = `* ESEARCH (TAG "{tag}") UID PARTIAL (-1:-2 104:105)`
		case "UID SEARCH RETURN (PARTIAL -1:-2) UNDELETED UID 1:103":
			row = "* SEARCH 101"
		case "UID SEARCH UNDELETED UID 1:103":
			row = "* SEARCH 101 102 103"
		default:
			return "{tag} BAD unexpected cursor or query\r\n", 0
		}
		return row + "\r\n{tag} OK done\r\n", 0
	})
	b.limit = 2
	b.caps["PARTIAL"] = true
	got, err := b.search([]string{"UNDELETED"}, 4, false, 0)
	if err != nil || !reflect.DeepEqual(got, []uint32{105, 104, 103, 102}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
