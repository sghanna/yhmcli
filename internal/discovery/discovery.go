// Package discovery coordinates bounded, read-only mail searches and conversation history.
package discovery

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sghanna/yhmcli/internal/model"
)

// Batch contains the results of scanning one folder in the chosen account.
type Batch struct {
	Rows      []model.Row
	Scanned   int
	Truncated bool
	Warning   string
}

// Enabled keeps the existing one-folder search and direct thread paths unchanged.
func Enabled(o *model.Options) bool {
	if o.Path != "mail.thread" && o.Path != "mail.search" {
		return false
	}
	if o.Scope != "" || len(o.Folders) > 1 || o.NoBody || o.Set["scan-limit"] {
		return true
	}
	if o.Path == "mail.thread" {
		return o.Backend == "apple-mail" || o.ID != "" || o.After != "" || o.Before != ""
	}
	return o.Participant != "" || len(o.CC) > 0 || o.HasAttachment
}

// Run resolves all folders against one account, without a fallback to another
// account or backend. A partial response always includes a visible warning.
func Run(o *model.Options, seedFolder string, resolve func(role string) (string, error), scan func(folder string) (Batch, error)) (model.Row, error) {
	if o.ScanLimit == 0 && !o.Set["scan-limit"] {
		o.ScanLimit = 250
	}
	if o.ScanLimit < 1 || o.ScanLimit > 10000 || o.Cursor != "" {
		return nil, errors.New("Choose --scan-limit 1–10000 without a cursor for a bounded scan.")
	}
	if o.Scope != "" && (o.Scope != "conversation" || len(o.Folders) > 0 || o.Set["folder"]) {
		return nil, errors.New("Choose explicit folders or --scope conversation.")
	}
	if o.Path == "mail.thread" && o.ID == "" && exactID(o.Conversation) == "" {
		return nil, errors.New("Use a valid conversation ID or --id with a message ID.")
	}
	folders := o.Folders
	failed := []string{}
	failures := []model.Row{}
	var reasons []string
	fail := func(folder string, err error) {
		reason := failureCode(err)
		failed = append(failed, folder)
		failures = append(failures, model.Row{"folder": folder, "reason": string(reason)})
		reasons = append(reasons, folder+" ("+string(reason)+")")
	}
	if o.Scope == "conversation" {
		folders = []string{"INBOX"}
		for _, role := range []string{"sent", "archive"} {
			name, err := resolve(role)
			if err != nil || name == "" {
				fail(role, err)
				continue
			}
			folders = append(folders, name)
		}
	} else if len(folders) == 0 {
		name := o.Folder
		if seedFolder != "" && !o.Set["folder"] {
			name = seedFolder
		}
		if name == "" {
			name = "INBOX"
		}
		folders = []string{name}
	}
	var targets []string
	for _, f := range folders {
		if strings.EqualFold(f, "INBOX") {
			f = "INBOX"
		}
		if !slices.Contains(targets, f) {
			targets = append(targets, f)
		}
	}
	if strings.EqualFold(seedFolder, "INBOX") {
		seedFolder = "INBOX"
	}
	if seedFolder != "" && !slices.Contains(targets, seedFolder) {
		return nil, errors.New("Seed message is outside the selected folders. Include its folder explicitly.")
	}
	searched := []string{}
	coverage := []model.Row{}
	var warnings []string
	warn := func(s string) {
		if s != "" && !slices.Contains(warnings, s) {
			warnings = append(warnings, s)
		}
	}
	var candidates []model.Row
	n := 0
	truncated := false
	for _, folder := range targets {
		b, err := scan(folder)
		if err != nil {
			fail(folder, err)
			continue
		}
		searched = append(searched, folder)
		inspected := max(b.Scanned, len(b.Rows))
		if inspected > o.ScanLimit || b.Scanned < 0 {
			return nil, errors.New("Backend exceeded the folder scan limit.")
		}
		n += inspected
		coverage = append(coverage, model.Row{"folder": folder, "scanned": inspected, "truncated": b.Truncated})
		truncated = truncated || b.Truncated
		warn(b.Warning)
		for _, row := range b.Rows {
			if text(row, "id") == "" || text(row, "parentFolderId") != folder {
				warn("An invalid message location was skipped.")
				continue
			}
			if !matches(o, row, warn) {
				continue
			}
			candidates = append(candidates, row)
		}
	}
	if len(searched) == 0 {
		first := failures[0]["reason"]
		if !slices.ContainsFunc(failures, func(f model.Row) bool { return f["reason"] != first }) {
			return nil, Failure(first.(string))
		}
		if o.WrapUntrusted {
			// Error output has no structured folder fields to label. Retain
			// the local reason codes without reflecting external names.
			for i, failure := range failures {
				reasons[i] = failure["reason"].(string)
			}
		}
		return nil, errors.New("No selected folder could be searched. " + strings.Join(reasons, ", "))
	}
	if len(failed) > 0 {
		warn("Incomplete search. Failed folders: " + strings.Join(reasons, ", ") + ".")
	}
	thread := o.Path == "mail.thread"
	if thread {
		var err error
		candidates, err = related(candidates, o, warn)
		if err != nil {
			return nil, err
		}
	}
	if slices.ContainsFunc(candidates, func(row model.Row) bool { return date(row).IsZero() }) {
		warn("A received date was missing. Undated results appear last.")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := date(candidates[i]), date(candidates[j])
		if a.Equal(b) {
			return text(candidates[i], "id") < text(candidates[j], "id")
		}
		if a.IsZero() || b.IsZero() {
			return b.IsZero()
		}
		if thread || o.Order == "oldest" {
			return a.Before(b)
		}
		return a.After(b)
	})
	rows := consolidate(candidates)
	if !o.Complete && o.Top > 0 && len(rows) > o.Top {
		rows = rows[:o.Top]
		truncated = true
	}
	if truncated {
		warn("Results limited by --scan-limit or --top. Some matches may be missing.")
	}
	out := model.Row{"results": rows, "searchedFolders": searched, "failedFolders": failed, "complete": len(warnings) == 0,
		"failures": failures, "coverage": coverage, "truncated": truncated, "scanned": n, "scanLimit": o.ScanLimit}
	if len(warnings) > 0 {
		out["warning"] = strings.Join(warnings, " ")
	}
	return out, nil
}

func text(r model.Row, key string) string { s, _ := r[key].(string); return s }
func date(r model.Row) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, text(r, "receivedDateTime"))
	return t
}

func matches(o *model.Options, row model.Row, warn func(string)) bool {
	if o.HasAttachment {
		has, ok := row["hasAttachments"].(bool)
		if !ok {
			warn("Some attachment metadata was unavailable.")
		}
		if !has {
			return false
		}
	}
	contains := func(key, term string) bool {
		if row["_bad"+key] == true {
			warn("Some address headers could not be parsed.")
		}
		value := row[strings.ToLower(key)]
		addrs, ok := value.([]string)
		if !ok {
			addrs = []string{text(row, strings.ToLower(key))}
		}
		for _, a := range addrs {
			if strings.Contains(strings.ToLower(a), strings.ToLower(term)) {
				return true
			}
		}
		return false
	}
	// IMAP already applies TO on the server. Mail supplies the header block,
	// including display names, for each candidate in the bounded scan.
	if o.Backend == "apple-mail" && len(o.To) > 0 && !contains("To", o.To[0]) {
		return false
	}
	if len(o.CC) > 0 && !contains("Cc", o.CC[0]) {
		return false
	}
	return o.Participant == "" || contains("From", o.Participant) || contains("To", o.Participant) || contains("Cc", o.Participant)
}

func consolidate(rows []model.Row) []model.Row {
	result := make([]model.Row, 0, len(rows))
	seen := map[[2]string]model.Row{}
	location := func(row model.Row) model.Row {
		return model.Row{"id": row["id"], "parentFolderId": row["parentFolderId"], "isRead": row["isRead"], "flag": row["flag"]}
	}
	for _, row := range rows {
		key := [2]string{text(row, "_mid"), text(row, "_fingerprint")}
		for k := range row {
			if strings.HasPrefix(k, "_") {
				delete(row, k)
			}
		}
		if key[0] != "" && key[1] != "" {
			if first, ok := seen[key]; ok {
				locations, ok := first["locations"].([]model.Row)
				if !ok {
					locations = []model.Row{location(first)}
				}
				first["locations"] = append(locations, location(row))
				continue
			}
			seen[key] = row
		}
		result = append(result, row)
	}
	return result
}
