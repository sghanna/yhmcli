package apple

// Copy to internal/apple/zz_findings_test.go, then:
//   go test -count=1 -run 'TestFinding' ./internal/apple

import (
	"fmt"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

// R: one changed message fails a whole batch; direct mode marks it unavailable.
func TestFindingR(t *testing.T) {
	mock(t)
	item := func(uid float64, subject string) model.Row {
		return model.Row{"uid": uid, "subject": subject, "from": "sender@example.org", "receivedDateTime": "2026-12-23T12:00:00Z", "isRead": false, "flagged": false, "internetMessageId": "<synthetic>", "source": "Subject: x\r\n\r\nbody"}
	}
	good := identifier(testAccount, "native-account", "INBOX", 12, fingerprint(item(12, "Hello")))
	stale := identifier(testAccount, "native-account", "INBOX", 13, fingerprint(item(13, "Before")))
	invoke = func(req model.Row, _ int) (response, error) {
		return response{OK: true, Account: str(req, "account"), AccountID: "native-account", Results: []model.Row{item(12, "Hello"), item(13, "After")}}, nil
	}
	o := options("mail.batch")
	o.IDs = []string{good, stale}
	result, e := Run(o)
	if e != nil {
		t.Fatalf("the unchanged message is lost too: %v", e)
	}
	rows := result["results"].([]model.Row)
	if len(rows) != 2 || rows[0]["id"] != good || rows[0]["unavailable"] != nil || rows[1]["id"] != stale || rows[1]["unavailable"] != true {
		t.Fatal(result)
	}
}

func TestChangedBatchPreservesBoundaries(t *testing.T) {
	for _, mode := range []string{"batch", "get", "wrong-account", "unexpected-id", "wrong-folder", "bridge-error"} {
		t.Run(mode, func(t *testing.T) {
			mock(t)
			id := token(t)
			invoke = func(req model.Row, n int) (response, error) {
				d, e := fixture(req, n)
				d.Results[0]["subject"] = "Changed"
				switch mode {
				case "wrong-account":
					d.AccountID = "other-account"
				case "unexpected-id":
					d.Results[0]["uid"] = float64(999)
				case "wrong-folder":
					d.Folder = "Other"
				case "bridge-error":
					return response{}, fmt.Errorf("fixture bridge failure")
				}
				return d, e
			}
			o := options("mail.batch")
			o.IDs = []string{id, id}
			if mode == "get" {
				o.Path = "mail.get"
				o.ID = id
			}
			got, err := Run(o)
			if mode != "batch" {
				if err == nil {
					t.Fatalf("expected error: %#v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rows := got["results"].([]model.Row)
			if len(rows) != 2 || rows[0]["id"] != id || rows[1]["id"] != id || rows[0]["unavailable"] != true || rows[1]["unavailable"] != true {
				t.Fatal(got)
			}
		})
	}
}
