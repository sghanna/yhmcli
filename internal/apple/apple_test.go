package apple

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

const testAccount = "synthetic@yahoo.com"

func fixture(req model.Row, _ int) (response, error) {
	return response{OK: true, Account: str(req, "account"), AccountID: "native-account", Results: []model.Row{{"uid": float64(12), "subject": "Hello", "from": "sender@example.org", "receivedDateTime": "2026-12-23T12:00:00Z", "isRead": false, "flagged": false, "internetMessageId": "<synthetic>", "source": "From: sender@example.org\r\nSubject: Hello\r\nContent-Type: text/plain\r\n\r\nSynthetic body."}}}, nil
}
func mock(t *testing.T) { old := invoke; invoke = fixture; t.Cleanup(func() { invoke = old }) }
func options(path string) *model.Options {
	return &model.Options{Path: path, Account: testAccount, Folder: "INBOX", Top: 1, Timeout: 4}
}
func token(t *testing.T) string {
	t.Helper()
	r, e := Run(options("mail.list"))
	if e != nil {
		t.Fatal(e)
	}
	return r["results"].([]model.Row)[0]["id"].(string)
}
func TestSupportedAndReadOnly(t *testing.T) {
	mock(t)
	for _, p := range []string{"auth.list", "auth.status", "whoami", "mail.folders.list", "mail.list", "mail.search", "mail.drafts.list", "mail.get", "mail.batch", "mail.attachments"} {
		if !Supported(p) {
			t.Fatal(p)
		}
	}
	invoke = func(model.Row, int) (response, error) { t.Fatal("bridge called"); return response{}, nil }
	for _, p := range []string{"auth.login", "auth.logout", "mail.send", "mail.mark", "mail.delete", "mail.drafts.create"} {
		o := options(p)
		o.Force = true
		if _, e := Run(o); e == nil {
			t.Fatal(p)
		}
	}
	o := options("mail.list")
	o.Account = ""
	if _, e := Run(o); e == nil {
		t.Fatal("missing account accepted")
	}
}
func TestIdentifierAndGet(t *testing.T) {
	mock(t)
	id := token(t)
	decoded, e := decode(testAccount, id)
	if e != nil || decoded.uid != 12 {
		t.Fatal(decoded, e)
	}
	if _, e := decode("other@yahoo.com", id); e == nil {
		t.Fatal("cross account accepted")
	}
	for _, bad := range []string{"12", "am1.e30", id + "="} {
		if _, e := decode(testAccount, bad); e == nil {
			t.Fatal("malformed accepted")
		}
	}
	o := options("mail.get")
	o.ID = id
	o.Format = "text"
	r, e := Run(o)
	if e != nil || r["id"] != id {
		t.Fatal(r, e)
	}
	invoke = func(req model.Row, n int) (response, error) {
		r, e := fixture(req, n)
		r.Results[0]["internetMessageId"] = "<replacement>"
		return r, e
	}
	if _, e := Run(o); e == nil || !strings.Contains(e.Error(), "identity changed") {
		t.Fatal(e)
	}
}
func TestBatchMissingAndCursor(t *testing.T) {
	mock(t)
	id := token(t)
	o := options("mail.list")
	o.Cursor = id
	o.Folder = "Archive"
	if _, e := Run(o); e == nil {
		t.Fatal("wrong folder cursor accepted")
	}
	o = options("mail.batch")
	o.IDs = []string{id}
	invoke = func(req model.Row, n int) (response, error) { r, e := fixture(req, n); r.Results = nil; return r, e }
	r, e := Run(o)
	if e != nil || r["results"].([]model.Row)[0]["unavailable"] != true {
		t.Fatal(r, e)
	}
}
func TestAccountMismatch(t *testing.T) {
	mock(t)
	invoke = func(req model.Row, n int) (response, error) {
		r, e := fixture(req, n)
		r.Account = "other@yahoo.com"
		return r, e
	}
	if _, e := Run(options("mail.list")); e == nil {
		t.Fatal("account mismatch accepted")
	}
}
func TestBridgeBoundary(t *testing.T) {
	old := commandOutput
	t.Cleanup(func() { commandOutput = old })
	req := model.Row{"account": testAccount, "folder": "private folder", "query": "日本語\n'\""}
	commandOutput = func(ctx context.Context, name string, args []string, input []byte) ([]byte, error) {
		if name != "/usr/bin/osascript" || !reflect.DeepEqual(args, []string{"-l", "JavaScript", "-e", script}) {
			t.Fatal(name, args)
		}
		for _, k := range []string{"account", "folder", "query"} {
			if strings.Contains(strings.Join(args, " "), req[k].(string)) {
				t.Fatal("variable input on argv")
			}
		}
		var got model.Row
		if json.Unmarshal(input, &got) != nil || !reflect.DeepEqual(got, req) {
			t.Fatal(string(input))
		}
		return []byte(`{"ok":true,"account":"synthetic@yahoo.com","accountId":"native"}`), nil
	}
	if _, e := invokeBridge(req, 3); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"PRIVATE", `null`, `[]`, `{"ok":1}`, `{"ok":false,"error":"PRIVATE"}`} {
		commandOutput = func(context.Context, string, []string, []byte) ([]byte, error) { return []byte(raw), nil }
		if _, e := invokeBridge(req, 3); e == nil || strings.Contains(e.Error(), "PRIVATE") {
			t.Fatal(raw, e)
		}
	}
	commandOutput = func(context.Context, string, []string, []byte) ([]byte, error) { return nil, errors.New("PRIVATE") }
	if _, e := invokeBridge(req, 3); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal(e)
	}
}

func TestStatusFiltersAndExports(t *testing.T) {
	mock(t)
	for _, path := range []string{"auth.status", "auth.list", "whoami", "mail.folders.list"} {
		if _, e := Run(options(path)); e != nil {
			t.Fatal(path, e)
		}
	}
	original := invoke
	invoke = func(req model.Row, n int) (response, error) {
		if req["role"] != "drafts" || req["to"] != "recipient@example.org" || req["sender"] != "sender@example.org" || req["oldest"] != true {
			t.Fatal(req)
		}
		d, e := fixture(req, n)
		d.Folder = "Drafts"
		d.MissingDates = true
		return d, e
	}
	o := options("mail.drafts.list")
	o.To = []string{"recipient@example.org"}
	o.Sender = "sender@example.org"
	o.Order = "oldest"
	r, e := Run(o)
	if e != nil || r["warning"] == nil || r["nextCursor"] == nil {
		t.Fatal(r, e)
	}
	invoke = original
	id := token(t)
	o = options("mail.get")
	o.ID = id
	o.Format = "eml"
	r, e = Run(o)
	if e != nil || !strings.Contains(string(r["_raw"].([]byte)), "Synthetic body.") {
		t.Fatal(r, e)
	}
	o.Path = "mail.attachments"
	o.Format = ""
	r, e = Run(o)
	if e != nil {
		t.Fatal(r, e)
	}
}
func TestBridgeErrorsAndMessageMismatch(t *testing.T) {
	mock(t)
	id := token(t)
	o := options("mail.get")
	o.ID = id
	for _, kind := range []string{"uid", "folder", "source"} {
		invoke = func(req model.Row, n int) (response, error) {
			d, e := fixture(req, n)
			switch kind {
			case "uid":
				d.Results[0]["uid"] = float64(13)
			case "folder":
				d.Folder = "other"
			case "source":
				d.Results[0]["source"] = ""
			}
			return d, e
		}
		if _, e := Run(o); e == nil {
			t.Fatal(kind)
		}
	}
	old := commandOutput
	t.Cleanup(func() { commandOutput = old })
	commandOutput = func(context.Context, string, []string, []byte) ([]byte, error) {
		return []byte(`{"ok":false,"code":"denied","error":"PRIVATE"}`), nil
	}
	if _, e := invokeBridge(model.Row{}, 1); e == nil || !strings.Contains(e.Error(), "Automation") || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal(e)
	}
	commandOutput = func(ctx context.Context, _ string, _ []string, _ []byte) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if _, e := invokeBridge(model.Row{}, 1); e == nil || !strings.Contains(e.Error(), "timed out") {
		t.Fatal(e)
	}
}

func TestBatchUnavailableSource(t *testing.T) {
	mock(t)
	id := token(t)
	invoke = func(req model.Row, n int) (response, error) {
		d, e := fixture(req, n)
		d.Results[0]["source"] = ""
		return d, e
	}
	o := options("mail.batch")
	o.IDs = []string{id}
	out, e := Run(o)
	if e != nil || out["results"].([]model.Row)[0]["unavailable"] != true {
		t.Fatal(out, e)
	}
}

func TestInboxCursorCase(t *testing.T) {
	mock(t)
	o := options("mail.list")
	o.Cursor = token(t)
	o.Folder = "inbox"
	if _, err := Run(o); err != nil {
		t.Fatal(err)
	}
}

func TestMalformedMIMEGetAndBatch(t *testing.T) {
	mock(t)
	invoke = func(req model.Row, n int) (response, error) {
		d, e := fixture(req, n)
		second := model.Row{}
		for k, v := range d.Results[0] {
			second[k] = v
		}
		second["uid"] = float64(13)
		d.Results[0]["source"] = "malformed header without colon\r\n\r\nbody"
		d.Results = append(d.Results, second)
		if ids, ok := req["ids"].([]int64); ok && len(ids) == 1 {
			d.Results = d.Results[:1]
		}
		return d, e
	}
	o := options("mail.list")
	o.Top = 2
	listing, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	rows := listing["results"].([]model.Row)
	first, second := rows[0]["id"].(string), rows[1]["id"].(string)
	o = options("mail.get")
	o.ID = first
	r, err := Run(o)
	if err != nil || r["id"] != first || r["warning"] != "Malformed MIME. Use --format eml." || r["subject"] != "(unreadable message)" || r["from"] != "sender@example.org" {
		t.Fatal(r, err)
	}
	o = options("mail.batch")
	o.IDs = []string{first, second}
	r, err = Run(o)
	if err != nil {
		t.Fatal(err)
	}
	rows = r["results"].([]model.Row)
	if len(rows) != 2 || rows[0]["warning"] == nil || rows[1]["subject"] != "Hello" || rows[1]["warning"] != nil {
		t.Fatal(r)
	}
}
