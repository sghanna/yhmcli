// Package apple reads an explicitly selected account through Apple Mail.
package apple

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/sghanna/yhmcli/internal/account"
	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
)

//go:embed apple_mail.js
var script string
var supported = map[string]bool{"auth.status": true, "auth.list": true, "whoami": true, "mail.folders.list": true, "mail.list": true, "mail.search": true, "mail.drafts.list": true, "mail.get": true, "mail.batch": true, "mail.attachments": true, "mail.thread": true}

func Supported(path string) bool { return supported[path] }

var bridgeErrors = map[string]string{"closed": "Open Apple Mail first and let it sync.", "ambiguous": "Apple Mail needs exactly one account matching --account.", "settings": "Check the account is enabled with TLS on imap.mail.yahoo.com port 993.", "denied": "Allow this terminal to control Mail in macOS Privacy & Security > Automation.", "stale": "This account or cursor changed. Refresh mail list.", "changed": "Mail synced during the listing. Run it again.", "account": "Cannot verify the Apple Mail account. Check Automation permission and account settings.", "folder": "Cannot identify a unique folder. Check mail folders list.", "metadata": "Cannot read message metadata from Apple Mail. Check sync status.", "search": "Apple Mail could not search the message text.", "source": "Message source unavailable. Let Apple Mail finish downloading the message."}

type response struct {
	OK           bool        `json:"ok"`
	Code         string      `json:"code"`
	Account      string      `json:"account"`
	AccountID    string      `json:"accountId"`
	Folder       string      `json:"folder"`
	Results      []model.Row `json:"results"`
	MissingDates bool        `json:"missingDates"`
	Truncated    bool        `json:"truncated"`
	Warning      string      `json:"warning"`
	Scanned      int         `json:"scanned"`
}

const maxBridgeBytes = 256 << 20

type bridgeBuffer struct{ buf bytes.Buffer }

func (b *bridgeBuffer) Write(p []byte) (int, error) {
	if len(p) > maxBridgeBytes-b.buf.Len() {
		return 0, errors.New("Apple Mail response exceeds the safety limit")
	}
	return b.buf.Write(p)
}

var commandOutput = func(ctx context.Context, name string, args []string, input []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(input)
	var out bridgeBuffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buf.Bytes(), err
}
var invoke = invokeBridge

func invokeBridge(req model.Row, timeout int) (response, error) {
	var data response
	input, e := json.Marshal(req)
	if e != nil {
		return data, errors.New("Invalid Apple Mail request.")
	}
	if timeout < 1 {
		timeout = 30
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	out, e := commandOutput(ctx, "/usr/bin/osascript", []string{"-l", "JavaScript", "-e", script}, input)
	if ctx.Err() != nil {
		return data, errors.New("Apple Mail timed out. Narrow the search or increase --timeout.")
	}
	if e != nil || json.Unmarshal(out, &data) != nil {
		return response{}, errors.New("Cannot run the macOS Mail bridge. Check Automation permission.")
	}
	if !data.OK {
		msg := bridgeErrors[data.Code]
		if msg == "" {
			msg = "Apple Mail could not complete this read."
		}
		return response{}, errors.New(msg)
	}
	return data, nil
}
func fetch(req model.Row, timeout int) (response, error) {
	d, e := invoke(req, timeout)
	if e != nil {
		return d, e
	}
	if d.Account != req["account"] || d.AccountID == "" || (req["accountId"] != nil && req["accountId"] != d.AccountID) {
		return response{}, errors.New("Apple Mail account mismatch. Refresh mail list.")
	}
	return d, nil
}
func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:])[:24] }
func fingerprint(item model.Row) string {
	b, _ := json.Marshal([]any{item["internetMessageId"], item["receivedDateTime"], item["from"], item["subject"]})
	return hash(string(b))
}
func identifier(account, native, folder string, uid int64, stamp string) string {
	b, _ := json.Marshal([]any{hash(account), native, folder, uid, stamp})
	return "am1." + base64.RawURLEncoding.EncodeToString(b)
}

type identity struct {
	native, folder, stamp string
	uid                   int64
}

func decode(account, token string) (identity, error) {
	bad := errors.New("Invalid Apple Mail ID for this account. Use a fresh listing.")
	var result identity
	if !strings.HasPrefix(token, "am1.") || len(token) > 8192 {
		return result, bad
	}
	b, e := base64.RawURLEncoding.DecodeString(token[4:])
	if e != nil {
		return result, bad
	}
	var parts []json.RawMessage
	if json.Unmarshal(b, &parts) != nil || len(parts) != 5 {
		return result, bad
	}
	var owner string
	if json.Unmarshal(parts[0], &owner) != nil || json.Unmarshal(parts[1], &result.native) != nil || json.Unmarshal(parts[2], &result.folder) != nil || json.Unmarshal(parts[3], &result.uid) != nil || json.Unmarshal(parts[4], &result.stamp) != nil {
		return identity{}, bad
	}
	if result.native == "" || result.folder == "" || result.uid < 1 || len(result.stamp) != 24 || identifier(account, result.native, result.folder, result.uid, result.stamp) != token {
		return identity{}, bad
	}
	return result, nil
}
func str(row model.Row, key string) string { s, _ := row[key].(string); return s }
func uid(row model.Row) (int64, error) {
	v, ok := row["uid"].(float64)
	if !ok || v < 1 || v > 9007199254740991 || v != float64(int64(v)) {
		return 0, errors.New("Invalid Apple Mail message metadata.")
	}
	return int64(v), nil
}
func convert(req model.Row, data response, item model.Row, format string) (model.Row, error) {
	id, e := uid(item)
	if e != nil {
		return nil, e
	}
	folder := data.Folder
	if folder == "" {
		folder = str(req, "folder")
	}
	read, ok := item["isRead"].(bool)
	if !ok {
		return nil, errors.New("Invalid Apple Mail message metadata.")
	}
	flag := "notFlagged"
	if item["flagged"] == true {
		flag = "flagged"
	}
	row := model.Row{"id": identifier(str(req, "account"), data.AccountID, folder, id, fingerprint(item)), "parentFolderId": folder, "subject": str(item, "subject"), "from": str(item, "from"), "isRead": read, "receivedDateTime": item["receivedDateTime"], "internetMessageId": str(item, "internetMessageId"), "isDraft": strings.EqualFold(folder, "draft") || strings.EqualFold(folder, "drafts"), "flag": model.Row{"flagStatus": flag}}
	if req["ids"] != nil {
		if format == "" {
			format = "full"
		}
		details, e := message.Details([]byte(str(item, "source")), format)
		if e != nil {
			details = model.Row{"subject": "(unreadable message)", "warning": "Malformed MIME. Use --format eml."}
		}
		for k, v := range details {
			row[k] = v
		}
	}
	return row, nil
}
func Run(o *model.Options) (model.Row, error) {
	if !Supported(o.Path) {
		return nil, errors.New("Apple Mail mode is read-only. This command is unsupported.")
	}
	if o.Account == "" {
		return nil, errors.New("Specify --account or YHMCLI_ACCOUNT for Apple Mail.")
	}
	email, e := account.Normalize(o.Account)
	if e != nil {
		return nil, e
	}
	req := model.Row{"action": o.Path, "account": email}
	if discovery.Enabled(o) || o.Path == "mail.thread" {
		return bounded(o, email)
	}
	if o.Path == "mail.get" || o.Path == "mail.batch" || o.Path == "mail.attachments" {
		return get(o, req)
	}
	if o.Path == "mail.folders.list" {
		req["role"] = o.WellKnown
		d, e := fetch(req, o.Timeout)
		return model.Row{"results": d.Results}, e
	}
	if o.Path == "auth.list" || o.Path == "auth.status" || o.Path == "whoami" {
		if _, e := fetch(req, o.Timeout); e != nil {
			return nil, e
		}
		r := model.Row{"account": email, "backend": "apple-mail", "configured": true, "readOnly": true, "directLogin": false}
		if o.Path == "auth.list" {
			return model.Row{"results": []model.Row{r}}, nil
		}
		return r, nil
	}
	req["query"], req["sender"], req["subject"], req["after"], req["before"] = o.Query, o.Sender, o.Subject, o.After, o.Before
	if len(o.To) > 0 {
		req["to"] = o.To[0]
	}
	req["unread"], req["flagged"], req["top"], req["oldest"] = o.Unread, o.Flagged, o.Top, o.Order == "oldest"
	req["folder"] = o.Folder
	if o.Folder == "" || strings.EqualFold(o.Folder, "INBOX") {
		req["folder"] = "INBOX"
	}
	drafts := o.Path == "mail.drafts.list"
	if drafts {
		req["role"] = "drafts"
	}
	if o.Cursor != "" {
		id, e := decode(email, o.Cursor)
		if e != nil {
			return nil, e
		}
		if !drafts && id.folder != req["folder"] {
			return nil, errors.New("Cursor belongs to another folder.")
		}
		req["accountId"], req["cursor"], req["cursorFolder"] = id.native, id.uid, id.folder
	}
	d, e := fetch(req, o.Timeout)
	if e != nil {
		return nil, e
	}
	rows := []model.Row{}
	for _, item := range d.Results {
		row, e := convert(req, d, item, "")
		if e != nil {
			return nil, e
		}
		rows = append(rows, row)
	}
	result := model.Row{"results": rows}
	if d.Warning != "" {
		result["warning"] = d.Warning
	}
	if d.MissingDates {
		result["warning"] = strings.TrimSpace(d.Warning + " Some messages were skipped because no received date was available.")
	}
	if len(rows) > 0 && len(rows) == o.Top {
		result["nextCursor"] = rows[len(rows)-1]["id"]
	}
	return result, nil
}
func get(o *model.Options, req model.Row) (model.Row, error) {
	tokens := []string{o.ID}
	if o.Path == "mail.batch" {
		tokens = o.IDs
	}
	if len(tokens) < 1 || len(tokens) > 20 {
		return nil, errors.New("Supply 1 to 20 Apple Mail IDs.")
	}
	type group struct{ native, folder string }
	groups := map[group][]int64{}
	order := []group{}
	wanted := map[string]bool{}
	for _, token := range tokens {
		id, e := decode(str(req, "account"), token)
		if e != nil {
			return nil, e
		}
		g := group{id.native, id.folder}
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], id.uid)
		wanted[token] = true
	}
	found := map[string]model.Row{}
	for _, g := range order {
		ids := groups[g]
		req["accountId"], req["folder"], req["ids"], req["top"] = g.native, g.folder, ids, len(ids)
		d, e := fetch(req, o.Timeout)
		if e != nil {
			return nil, e
		}
		for _, item := range d.Results {
			id, e := uid(item)
			if e != nil {
				return nil, e
			}
			has := false
			for _, v := range ids {
				if v == id {
					has = true
				}
			}
			if !has || (d.Folder != "" && d.Folder != g.folder) {
				return nil, errors.New("Unexpected Apple Mail message. Refresh mail list.")
			}
			token := identifier(str(req, "account"), g.native, g.folder, id, fingerprint(item))
			if !wanted[token] {
				if o.Path == "mail.batch" {
					continue
				}
				return nil, errors.New("Message identity changed. Refresh mail list.")
			}
			source := str(item, "source")
			if source == "" && o.Path == "mail.batch" {
				continue
			}
			if source == "" {
				return nil, errors.New(bridgeErrors["source"])
			}
			if o.Path == "mail.attachments" {
				return message.Downloads(o, []byte(source))
			}
			if o.Format == "eml" {
				return message.Export(o, []byte(source))
			}
			format := o.Format
			if o.Path == "mail.batch" {
				format = o.BodyFormat
			}
			row, e := convert(req, d, item, format)
			if e != nil {
				return nil, e
			}
			found[token] = row
		}
	}
	if o.Path == "mail.batch" {
		rows := []model.Row{}
		for _, token := range tokens {
			r, ok := found[token]
			if !ok {
				r = model.Row{"id": token, "unavailable": true}
			}
			rows = append(rows, r)
		}
		return model.Row{"results": rows}, nil
	}
	if r, ok := found[o.ID]; ok {
		return r, nil
	}
	return nil, errors.New("Apple Mail message unavailable. Refresh mail list.")
}
