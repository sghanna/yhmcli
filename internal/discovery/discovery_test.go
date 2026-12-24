package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func letter(folder, id, mid, extra string, hour int) model.Row {
	h := "From: Rivera <alex@example.org>\r\nTo: Lee <lee@example.org>\r\nCc: Jo <jo@example.org>\r\nSubject: Invoice\r\n"
	if mid != "" {
		h += "Message-ID: <" + mid + ">\r\n"
	}
	r := Headers([]byte(h + extra + "\r\n"))
	r["id"] = id
	r["parentFolderId"] = folder
	r["subject"] = "Invoice"
	r["from"] = "Rivera <alex@example.org>"
	r["receivedDateTime"] = fmt.Sprintf("2026-12-23T%02d:00:00Z", hour)
	return r
}
func resolve(role string) (string, error) {
	switch role {
	case "sent":
		return "Sent Mail", nil
	case "archive":
		return "Archive", nil
	}
	return "", errors.New("unknown role")
}
func fixture(folder string) (Batch, error) {
	switch folder {
	case "INBOX":
		return Batch{Rows: []model.Row{letter(folder, "a", "root@a", "", 8), letter(folder, "x", "root@aa", "", 9)}}, nil
	case "Sent Mail":
		return Batch{Rows: []model.Row{letter(folder, "b", "answer@b", "In-Reply-To: <root@a>\r\n", 10)}}, nil
	case "Archive":
		return Batch{Rows: []model.Row{letter(folder, "c", "third@c", "References:\r\n <answer@b>\r\n", 11), letter(folder, "d", "root@a", "", 8)}}, nil
	default:
		return Batch{}, errors.New("private details must not leak")
	}
}
func ids(r model.Row) string {
	var s string
	for _, v := range r["results"].([]model.Row) {
		s += text(v, "id")
	}
	return s
}

func TestThreadWalksBothDirectionsWithExactIDs(t *testing.T) {
	for _, seed := range []string{"a", "b", "c", "d", ""} {
		o := &model.Options{Path: "mail.thread", ID: seed, Scope: "conversation", Top: 50}
		if seed == "" {
			o.Conversation = "<answer@b>"
		}
		r, err := Run(o, "", resolve, fixture)
		if err != nil || ids(r) != "abc" || r["complete"] != true || r["scanned"] != 5 {
			t.Fatal(r, err)
		}
		rows := r["results"].([]model.Row)
		if len(rows[0]["locations"].([]model.Row)) != 2 || rows[1]["inReplyTo"].([]string)[0] != "<root@a>" {
			t.Fatal(rows)
		}
		b, _ := json.Marshal(r)
		for _, k := range []string{"_links", "_mid", "_fingerprint", "_bad", "root@aa", "body"} {
			if strings.Contains(string(b), k) {
				t.Fatal(k, string(b))
			}
		}
	}
}
func TestSearchPartialScopeLimitAndEmpty(t *testing.T) {
	o := &model.Options{Path: "mail.search", Folders: []string{"inbox", "INBOX", "Sent Mail", "no such folder"}, Top: 2}
	r, e := Run(o, "", resolve, fixture)
	if e != nil || ids(r) != "bx" || r["truncated"] != true || r["complete"] != false || r["warning"] == nil || !reflect.DeepEqual(r["searchedFolders"], []string{"INBOX", "Sent Mail"}) {
		t.Fatal(r, e)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "private details") {
		t.Fatal(string(b))
	}
	o.Folders = []string{"missing"}
	if _, e = Run(o, "", resolve, fixture); e == nil {
		t.Fatal("failure masqueraded as no matches")
	}
	o.Folders = nil
	o.Scope = "conversation"
	o.Participant = "nobody"
	missingRole := func(role string) (string, error) { return "", errors.New("ambiguous") }
	r, e = Run(o, "", missingRole, fixture)
	if e != nil || ids(r) != "" || r["complete"] != false || len(r["failedFolders"].([]string)) != 2 {
		t.Fatal(r, e)
	}
	r, e = Run(o, "", resolve, fixture)
	if e != nil || ids(r) != "" || r["complete"] != true || r["warning"] != nil {
		t.Fatal(r, e)
	}
}
func TestFilterRecipientsAndAttachments(t *testing.T) {
	for _, term := range []string{"RIVERA", "lee@", "Jo@example.org"} {
		o := &model.Options{Path: "mail.search", Participant: term, CC: []string{"JO@"}, HasAttachment: true}
		r, e := Run(o, "", resolve, func(folder string) (Batch, error) {
			b, _ := fixture(folder)
			b.Rows[0]["hasAttachments"] = true
			return b, nil
		})
		if e != nil || ids(r) != "a" || r["complete"] != false || !strings.Contains(text(r, "warning"), "attachment") {
			t.Fatal(term, r, e)
		}
	}
}
func TestStaleSeedNoSubjectGuessAndBounds(t *testing.T) {
	o := &model.Options{Path: "mail.thread", ID: "missing", Complete: true, Top: 1}
	if _, e := Run(o, "INBOX", resolve, fixture); e == nil {
		t.Fatal("stale seed accepted")
	}
	o.ID = "a"
	r, e := Run(o, "INBOX", resolve, func(f string) (Batch, error) {
		b, _ := fixture(f)
		b.Truncated = true
		b.Rows[0]["_links"] = []string{"<missing>"}
		return b, nil
	})
	if e != nil || ids(r) != "a" || r["complete"] != false || r["truncated"] != true || !strings.Contains(text(r, "warning"), "missing") {
		t.Fatal(r, e)
	}
	o.Scope = "conversation"
	if _, e := Run(o, "Trash", resolve, func(f string) (Batch, error) { t.Fatal("read outside scope"); return Batch{}, nil }); e == nil {
		t.Fatal("seed out of scope")
	}
	o.Scope = ""
	o.ScanLimit = 1
	if _, e := Run(o, "INBOX", resolve, fixture); e == nil {
		t.Fatal("over-cap batch accepted")
	}
}
func TestCollidingIDsAndMissingHeaders(t *testing.T) {
	scan := func(f string) (Batch, error) {
		return Batch{Rows: []model.Row{letter(f, "m", "same", "", 7), letter(f, "n", "same", "Date: Wed, 23 Dec 2026 10:30:00 -0800\r\n", 8), letter(f, "o", "re", "In-Reply-To: <same>\r\n", 9), letter(f, "p", "", "", 10)}}, nil
	}
	for _, id := range []string{"m", "o", "p"} {
		r, e := Run(&model.Options{Path: "mail.thread", ID: id}, "INBOX", resolve, scan)
		if e != nil || ids(r) != id || r["complete"] != false {
			t.Fatal(r, e)
		}
	}
	r, e := Run(&model.Options{Path: "mail.search"}, "", resolve, scan)
	if e != nil || ids(r) != "ponm" {
		t.Fatal(r, e)
	}
	for _, s := range []string{"", "\n", "bad line", "Subject: ok\nnot a header\n"} {
		if Headers([]byte(s)) != nil {
			t.Fatal("invalid header accepted")
		}
	}
	if exactID("abc> <def") != "" {
		t.Fatal("two ids")
	}
}
func TestSearchKeepsSingleFolderDefaults(t *testing.T) {
	for _, o := range []*model.Options{{Path: "mail.search", ScanLimit: 250, Folder: "INBOX"}, {Path: "mail.thread", Backend: "imap", Conversation: "<x>"}, {Path: "mail.list", NoBody: true}} {
		if Enabled(o) {
			t.Fatalf("legacy request rerouted: %#v", o)
		}
	}
	for _, o := range []*model.Options{{Path: "mail.search", Set: map[string]bool{"scan-limit": true}}, {Path: "mail.thread", Backend: "apple-mail"}, {Path: "mail.thread", ID: "abc"}, {Path: "mail.search", Folder: "Sent", Folders: []string{"Sent", "Archive"}}} {
		if !Enabled(o) {
			t.Fatalf("not enabled: %#v", o)
		}
	}
}

func TestDeliveredCopyStaysLinkedButHasSeparateLocation(t *testing.T) {
	scan := func(folder string) (Batch, error) {
		if folder == "Sent" {
			return Batch{Rows: []model.Row{letter(folder, "a", "original@example.org", "", 7)}}, nil
		}
		return Batch{Rows: []model.Row{letter(folder, "b", "original@example.org", "Received: from delivery.example.org\r\n", 8),
			letter(folder, "c", "reply@example.org", "In-Reply-To: <original@example.org>\r\n", 9)}}, nil
	}
	for _, seed := range []string{"", "c"} {
		o := &model.Options{Path: "mail.thread", Folders: []string{"INBOX", "Sent"}, ID: seed}
		if seed == "" {
			o.Conversation = "<original@example.org>"
		}
		r, err := Run(o, "", resolve, scan)
		if err != nil || ids(r) != "abc" || r["complete"] != true {
			t.Fatal(r, err)
		}
	}
}
func TestCopiesKeepFlagsAndPartialReasons(t *testing.T) {
	r, e := Run(&model.Options{Path: "mail.search", Folders: []string{"INBOX", "Sent", "Archive"}}, "", resolve, func(folder string) (Batch, error) {
		if folder == "Archive" {
			return Batch{}, Failure("changed")
		}
		x := letter(folder, folder, "same@example.org", "", 8)
		x["isRead"] = folder == "Sent"
		x["flag"] = model.Row{"flagStatus": folder}
		return Batch{Rows: []model.Row{x}}, nil
	})
	if e != nil || r["complete"] != false || !strings.Contains(text(r, "warning"), "Archive (changed)") {
		t.Fatal(r, e)
	}
	loc := r["results"].([]model.Row)[0]["locations"].([]model.Row)
	if len(loc) != 2 || loc[0]["isRead"] == loc[1]["isRead"] || loc[0]["flag"] == nil {
		t.Fatal(loc)
	}
	_, e = Run(&model.Options{Path: "mail.search"}, "", resolve, func(string) (Batch, error) { return Batch{}, Failure("closed") })
	if e == nil || !strings.Contains(e.Error(), "Open Apple Mail") {
		t.Fatal(e)
	}
}

func TestAddressValidityUsesEveryFieldValue(t *testing.T) {
	for _, field := range []string{"From", "To", "Cc"} {
		for _, tc := range []struct {
			value string
			bad   bool
		}{
			{"undisclosed-recipients:;", false},
			{"Alex <alex@example.org>", false},
			{"\r\n" + field + ": malformed", true},
			{"lee@example.org\r\n" + field + ": malformed", true},
		} {
			row := Headers([]byte(field + ": " + tc.value + "\r\n\r\n"))
			if row == nil || (row["_bad"+field] == true) != tc.bad {
				t.Errorf("field %s %q: %v", field, tc.value, row)
			}
		}
	}
	for _, tc := range []struct {
		cc       string
		complete bool
	}{
		{"nobody:;", true}, {"\r\nCc: malformed", false},
	} {
		o := &model.Options{Path: "mail.search", CC: []string{"lee"}}
		r, err := Run(o, "", resolve, func(f string) (Batch, error) {
			row := Headers([]byte("Cc: " + tc.cc + "\r\n\r\n"))
			row["id"], row["parentFolderId"], row["receivedDateTime"] = "one", f, "2026-12-23T12:00:00Z"
			return Batch{Rows: []model.Row{row}}, nil
		})
		if err != nil || r["complete"] != tc.complete || ids(r) != "" {
			t.Errorf("%q: %v %v", tc.cc, r, err)
		}
	}
}

func TestUndatedWarningOnlyForResultCandidates(t *testing.T) {
	scan := func(f string) (Batch, error) {
		a, b := letter(f, "a", "root@a", "", 8), letter(f, "b", "unrelated@b", "", 9)
		delete(b, "receivedDateTime")
		b["cc"] = []string{"other@example.org"}
		return Batch{Rows: []model.Row{b, a}}, nil
	}
	for _, o := range []*model.Options{
		{Path: "mail.search", CC: []string{"jo@"}},
		{Path: "mail.thread", Conversation: "<root@a>"},
	} {
		r, err := Run(o, "", resolve, scan)
		if err != nil || ids(r) != "a" || r["complete"] != true || r["warning"] != nil {
			t.Errorf("%v: %v %v", o.Path, r, err)
		}
	}
	for _, order := range []string{"oldest", "newest"} {
		r, err := Run(&model.Options{Path: "mail.search", Order: order}, "", resolve, scan)
		if err != nil || ids(r) != "ab" || r["complete"] != false || !strings.Contains(text(r, "warning"), "Undated") {
			t.Error(r, err)
		}
	}
}

func TestAppleBoundedToFilter(t *testing.T) {
	for _, tc := range []struct {
		value, term, want string
		complete          bool
	}{
		{"=?UTF-8?Q?Zo=C3=AB?= <recipient@example.org>", "ZOË", "a", true},
		{"Alex <recipient@example.org>", "recipient@", "a", true},
		{"Alex <recipient@example.org>", "other", "", true},
		{"undisclosed-recipients:;", "other", "", true},
		{"malformed", "other", "", false},
	} {
		o := &model.Options{Path: "mail.search", Backend: "apple-mail", To: []string{tc.term}}
		r, err := Run(o, "", resolve, func(f string) (Batch, error) {
			row := Headers([]byte("To: " + tc.value + "\r\n\r\n"))
			row["id"], row["parentFolderId"], row["receivedDateTime"] = "a", f, "2026-12-23T12:00:00Z"
			return Batch{Rows: []model.Row{row}}, nil
		})
		if err != nil || ids(r) != tc.want || r["complete"] != tc.complete {
			t.Error(tc, r, err)
		}
	}
}
