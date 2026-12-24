package apple

import (
	"os/exec"
	"reflect"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func TestBoundedJavaScriptMock(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed for the offline JXA mock")
	}
	out, err := exec.Command(node, "bounded_mock_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("offline JXA mock: %v\n%s", err, out)
	}
	t.Log(string(out))
}
func boundedOptions() *model.Options {
	o := options("mail.search")
	o.Backend = "apple-mail"
	o.NoBody = true
	o.ScanLimit = 2
	return o
}
func boundedFixture(req model.Row, n int) (response, error) {
	d, e := fixture(req, n)
	d.Folder = str(req, "folder")
	d.Scanned = 1
	d.Results[0]["headers"] = "Message-ID: <synthetic>\r\nFrom: sender@example.org\r\nTo: recipient@example.org\r\nCc: cc@example.org\r\nSubject: Hello\r\n\r\n"
	return d, e
}
func TestBoundedRequestAndHeaders(t *testing.T) {
	mock(t)
	invoke = func(req model.Row, n int) (response, error) {
		if req["action"] != "mail.scan" || req["scanLimit"] != 2 || req["noBody"] != true || req["ids"] != nil {
			t.Fatal(req)
		}
		return boundedFixture(req, n)
	}
	r, e := Run(boundedOptions())
	if e != nil {
		t.Fatal(e)
	}
	rows := r["results"].([]model.Row)
	if len(rows) != 1 || rows[0]["parentFolderId"] != "INBOX" || rows[0]["body"] != nil {
		t.Fatal(r)
	}
}
func TestBoundedAccountPinnedAcrossFolders(t *testing.T) {
	mock(t)
	calls := 0
	invoke = func(req model.Row, n int) (response, error) {
		calls++
		d, e := boundedFixture(req, n)
		if calls == 2 {
			if req["accountId"] != "native-account" {
				t.Fatal(req)
			}
			d.AccountID = "replacement"
		}
		return d, e
	}
	o := boundedOptions()
	o.Folders = []string{"INBOX", "Archive"}
	r, e := Run(o)
	// Discovery may retain first-folder rows with a partial-coverage warning.
	if e != nil || r["complete"] != false || r["warning"] == nil || !reflect.DeepEqual(r["failedFolders"], []string{"Archive"}) || len(r["results"].([]model.Row)) != 1 {
		t.Fatal(r, e)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestBoundedSeedIdentityAndScope(t *testing.T) {
	mock(t)
	id := token(t)
	for _, kind := range []string{"valid", "identity", "native", "outside"} {
		calls := 0
		invoke = func(req model.Row, n int) (response, error) {
			calls++
			if req["seedUID"] != int64(12) || req["accountId"] != "native-account" {
				t.Fatal(req)
			}
			d, e := boundedFixture(req, n)
			if kind == "identity" {
				d.Results[0]["internetMessageId"] = "<replacement>"
			}
			if kind == "native" {
				d.AccountID = "replacement"
			}
			return d, e
		}
		o := boundedOptions()
		o.Path = "mail.thread"
		o.ID = id
		if kind == "outside" {
			o.Folders = []string{"Archive"}
		}
		r, e := Run(o)
		if kind == "valid" && e != nil {
			t.Fatal(r, e)
		}
		if kind != "valid" && e == nil {
			t.Fatal(kind, r)
		}
		if kind == "outside" && calls != 0 {
			t.Fatal("seed read outside scope")
		}
	}
}
func TestBoundedMetadataFailures(t *testing.T) {
	mock(t)
	for _, kind := range []string{"folder", "over-cap", "duplicate", "flag", "missing-header", "attachment"} {
		invoke = func(req model.Row, n int) (response, error) {
			d, e := boundedFixture(req, n)
			switch kind {
			case "folder":
				d.Folder = "other"
			case "over-cap":
				d.Scanned = 3
			case "duplicate":
				d.Results = append(d.Results, d.Results[0])
				d.Scanned = 2
			case "flag":
				delete(d.Results[0], "flagged")
			case "missing-header":
				delete(d.Results[0], "headers")
			case "attachment":
				delete(d.Results[0], "hasAttachments")
			}
			return d, e
		}
		o := boundedOptions()
		o.HasAttachment = kind == "attachment"
		r, e := Run(o)
		if kind == "missing-header" || kind == "attachment" {
			if e != nil || r["warning"] == nil || len(r["results"].([]model.Row)) != 0 {
				t.Fatal(kind, r, e)
			}
		} else if e == nil {
			t.Fatal(kind, r)
		}
	}
}
