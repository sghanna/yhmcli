package apple

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

// These cases test the command evidence an assistant would use, including a
// negative answer that must stay inconclusive. No model or Mail app is needed.
func TestFictionalQuestions(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("requires Node for offline Apple Mail fixture")
	}
	mock(t)
	missingArchive := false
	invoke = func(req model.Row, _ int) (response, error) {
		if req["action"] == "mail.folders.list" {
			role := req["role"].(string)
			if role == "archive" && missingArchive {
				return response{}, errors.New("missing role")
			}
			name := map[string]string{"sent": "Sent", "archive": "Archive"}[role]
			if name == "" {
				t.Fatal(role)
			}
			return response{OK: true, Account: testAccount, AccountID: "fixture", Results: []model.Row{{"id": name}}}, nil
		}
		if req["action"] != "mail.scan" || req["noBody"] != true {
			t.Fatal(req)
		}
		b, _ := json.Marshal(req)
		cmd := exec.Command(node, "workflows_test.js")
		cmd.Stdin = bytes.NewReader(b)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, data)
		}
		var r response
		if e := json.Unmarshal(data, &r); e != nil {
			t.Fatal(e)
		}
		return r, nil
	}
	base := func() *model.Options {
		return &model.Options{Path: "mail.search", Account: testAccount, Backend: "apple-mail", NoBody: true, Scope: "conversation", ScanLimit: 50, Top: 25}
	}
	thread := func(o *model.Options) { o.Path = "mail.thread"; o.Conversation = "<m2@example.org>" }
	seed := identifier(testAccount, "fixture", "INBOX", 2, fingerprint(model.Row{
		"internetMessageId": "<m2@example.org>", "receivedDateTime": "2026-12-21T02:00:00.000Z",
		"from": "lee@example.org", "subject": "Lunch",
	}))
	for _, tc := range []struct {
		name     string
		setup    func(*model.Options)
		want     string
		complete bool
	}{
		{"Where is the receipt?", func(o *model.Options) { o.Query = "receipt"; o.Sender = "shop@" }, "7", true},
		{"Which emails have files?", func(o *model.Options) { o.HasAttachment = true }, "71", true},
		{"Which mail copied Jo?", func(o *model.Options) { o.CC = []string{"jo@"} }, "2", true},
		{"Which messages involve Lee?", func(o *model.Options) { o.Participant = "lee@example.org" }, "4652", true},
		{"What is unread in Inbox?", func(o *model.Options) { o.Scope = ""; o.Unread = true }, "21", true},
		{"How did the lunch discussion unfold?", thread, "264", true},
		{"Did I answer the lunch invitation?", func(o *model.Options) { thread(o); o.Conversation = ""; o.ID = seed }, "264", true},
		{"What was my last sent note to Lee?", func(o *model.Options) { o.Scope = ""; o.Folders = []string{"Sent"}; o.To = []string{"lee@"} }, "6", true},
		{"Did Lee reply after my note?", func(o *model.Options) { thread(o); o.Conversation = "<m6@example.org>" }, "264", true},
		{"Is a reply to the question visible?", func(o *model.Options) { thread(o); o.Conversation = "<m5@example.org>" }, "5", true},
		{"Can I rule out a receipt if Archive failed?", func(o *model.Options) { missingArchive = true; o.Query = "receipt" }, "", false},
		{"Can one header per folder settle the lunch question?", func(o *model.Options) { thread(o); o.ScanLimit = 1 }, "6", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			missingArchive = false
			o := base()
			tc.setup(o)
			result, err := Run(o)
			if err != nil {
				t.Fatal(err)
			}
			var found string
			for _, row := range result["results"].([]model.Row) {
				mid := textID(row)
				found += mid
				if row["body"] != nil || row["source"] != nil {
					t.Fatal("body disclosed")
				}
				if mid == "6" || mid == "4" {
					expected := map[string]string{"6": "<m2@example.org>", "4": "<m6@example.org>"}[mid]
					if row["inReplyTo"].([]string)[0] != expected {
						t.Fatal("wrong reply evidence")
					}
				}
				if mid == "6" && row["parentFolderId"] != "Sent" {
					t.Fatal("wrong folder")
				}
			}
			if found != tc.want || result["complete"] != tc.complete || (result["warning"] == nil) != tc.complete {
				t.Fatal(found, result)
			}
			if missingArchive && len(result["failedFolders"].([]string)) != 1 {
				t.Fatal(result)
			}
		})
	}
}
func textID(r model.Row) string {
	return strings.TrimSuffix(strings.TrimPrefix(str(r, "internetMessageId"), "<m"), "@example.org>")
}
