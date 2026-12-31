package mailbox

import "testing"

func TestConflictingFetchRows(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		full        bool
	}{
		{"body", "BODY[]", true}, {"header", "BODY[HEADER]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWire()
			w.fetchReply = `* 101 UIDFETCH (FLAGS () ` + tc.field + ` "first")` + "\r\n" + `* 101 UIDFETCH (FLAGS () ` + tc.field + ` "second")`
			if _, err := w.start(t).fetch([]uint32{101}, tc.full); err == nil {
				t.Fatal("two payloads accepted for one UID")
			}
		})
	}
	t.Run("structure", func(t *testing.T) {
		w := newWire()
		row := "* 101 UIDFETCH (BODYSTRUCTURE " + plainStructure + ")"
		w.fetchReply = row + "\r\n* 101 UIDFETCH (BODYSTRUCTURE " + attachedStructure + ")"
		if _, err := w.start(t).attachmentMetadata([]uint32{101}); err == nil {
			t.Fatal("duplicate structures accepted")
		}
	})
	t.Run("unsolicited flags", func(t *testing.T) {
		w := newWire()
		w.fetchReply = "* 101 UIDFETCH (FLAGS ())\r\n" + `* 101 UIDFETCH (FLAGS () BODY[] "body")`
		items, err := w.start(t).fetch([]uint32{101}, true)
		if err != nil || string(items[101].raw) != "body" {
			t.Fatal("lost solicited body", err)
		}
	})
}

func TestRepeatedRequestAcrossFetchGroups(t *testing.T) {
	w := newWire()
	b := w.start(t)
	b.limit = 2
	items, err := b.fetch([]uint32{101, 101, 102, 101, 102}, true)
	if err != nil || len(items) != 2 {
		t.Fatalf("repeated requests failed: %v", err)
	}
	if !containsCommand(w, "UID FETCH 101 (") || containsCommand(w, "UID FETCH 101,101") || containsCommand(w, "UID FETCH  (") {
		t.Fatal("duplicate UID or empty group requested")
	}
}
