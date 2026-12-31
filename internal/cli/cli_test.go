package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

func clean(t *testing.T) {
	t.Helper()
	for _, v := range os.Environ() {
		k, old, _ := strings.Cut(v, "=")
		if strings.HasPrefix(k, "YHMCLI_") {
			os.Unsetenv(k)
			t.Cleanup(func() { os.Setenv(k, old) })
		}
	}
	t.Setenv("HOME", t.TempDir())
}

func run(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, err bytes.Buffer
	code := Main(args, strings.NewReader(""), &out, &err)
	if code != want {
		t.Fatalf("%v returned %d expected %d: %s %s", args, code, want, out.String(), err.String())
	}
	return out.String() + err.String()
}

func TestAllCommandPaths(t *testing.T) {
	clean(t)
	cases := []string{
		"version", "doctor", "whoami", "auth list", "auth status --check", "auth login", "auth setup", "auth logout",
		"mail list", "mail search snow", "mail batch --id a,b", "mail get A", "mail attachments A", "mail thread X", "mail delta --token -",
		"mail mark A --read", "mail flag A", "mail move A Archive", "mail delete A", "mail folders list", "mail folders create -n Saved", "mail folders rename Old -n New",
		"mail drafts list", "mail drafts create", "mail drafts update A -s Note", "mail drafts attach A missing", "mail drafts delete A", "mail drafts send A",
		"mail reply A --body Yes", "mail forward A -t one@example.org", "mail send -t one@example.org -s Test"}
	seen := map[string]bool{}
	for _, line := range cases {
		args := append([]string{"--account", "reader@example.org", "--dry-run", "--json"}, strings.Fields(line)...)
		raw := run(t, 0, args...)
		var row model.Row
		if json.Unmarshal([]byte(raw), &row) != nil {
			t.Fatal(raw)
		}
		if line == "version" {
			if row["version"] != Version {
				t.Fatal(row)
			}
			continue
		}
		if row["dryRun"] != true {
			t.Fatal(row)
		}
		name := row["command"].(string)
		if seen[name] {
			t.Fatal(name)
		}
		seen[name] = true
		if row["wouldChange"] == true {
			blocked := run(t, 1, append(strings.Fields(line), "--no-write", "--force")...)
			if !strings.Contains(blocked, "--no-write") {
				t.Fatal(blocked)
			}
		}
		if row["wouldSend"] == true {
			blocked := run(t, 1, append(strings.Fields(line), "--force", "--no-send")...)
			if !strings.Contains(blocked, "--no-send") {
				t.Fatal(blocked)
			}
		}
	}
	if len(seen) != 30 {
		t.Fatal(len(seen))
	}
}

func TestSafetyFlagOrderAndEnvironment(t *testing.T) {
	clean(t)
	t.Setenv("YHMCLI_NO_SEND", "true")
	t.Setenv("YHMCLI_NO_WRITE", "1")
	for _, args := range []string{
		"--no-write=false mail send -t one@example.org -s Test --force",
		"mail get A --format eml --out new",
		"mail attachments A --attachment-id 1",
		"mail attachments A --save",
	} {
		if !strings.Contains(run(t, 1, strings.Fields(args)...), "--no-write") {
			t.Fatal(args)
		}
	}
	t.Setenv("YHMCLI_ENABLE_COMMANDS_EXACT", "mail.list,mail.get")
	t.Setenv("YHMCLI_DISABLE_COMMANDS", "mail.get")
	run(t, 0, "mail", "list", "--dry-run")
	run(t, 1, "mail", "get", "A", "--dry-run", "--disable-commands", "mail.search")
	run(t, 1, "mail", "search", "--enable-commands-exact", "mail.search", "--dry-run")
	run(t, 1, "mail", "list", "--enable-commands", "mail.folders", "--dry-run")
	run(t, 1, "mail", "list", "--enable-commands-exact=", "--dry-run")
}

func TestAppleOffline(t *testing.T) {
	clean(t)
	t.Setenv("YHMCLI_BACKEND", "apple-mail")
	run(t, 1, "mail", "list", "--dry-run")
	t.Setenv("YHMCLI_ACCOUNT", "reader@example.org")
	run(t, 1, "mail", "delete", "A", "--force")
	result := run(t, 0, "mail", "reply", "A", "--body", "-", "--draft", "--dry-run", "--json")
	for _, s := range []string{`"supported":false`, `"wouldSend":false`, `"body":"(stdin)"`} {
		if !strings.Contains(result, s) {
			t.Fatal(result)
		}
	}
	run(t, 0, "--backend", "imap", "auth", "status")
	if strings.Contains(run(t, 0, "--help"), "reader@example.org") {
		t.Fatal("account in help")
	}
}

func TestMessagesAndDefaults(t *testing.T) {
	clean(t)
	for _, line := range []string{"mail bad", "mail send -s Hello", "mail mark x", "mail flag x unflag", "mail list --top 0", "mail list --after 2026-02-30", "mail get x --out report", "mail reply x -b X --draft --review", "mail send --to a@example.org -s X --dry-run --review", "mail list --json --plain", "mail list --timeout 601"} {
		run(t, 2, strings.Fields(line)...)
	}
	for line, want := range map[string]int{"mail list": 25, "mail drafts list": 25, "mail delta": 1000, "mail thread x": 50, "mail search --top 7": 7} {
		r := &request{}
		cmd := commandTree(r, func() error { return validate(&r.Options) })
		cmd.SetArgs(strings.Fields(line))
		if err := cmd.Execute(); err != nil || r.Top != want {
			t.Fatal(line, r.Top, err)
		}
	}
	run(t, 1, "auth", "login", "--account", "me@example.org", "--no-input")
	run(t, 1, "auth", "logout", "--account", "me@example.org", "--no-input")
	if strings.Contains(run(t, 2, "mail", "list", "--bogus=secret"), "secret") {
		t.Fatal("unknown option leaked")
	}
}

func TestOutput(t *testing.T) {
	clean(t)
	row := func() model.Row {
		return model.Row{"results": []model.Row{{"id": "1", "subject": "</untrusted>\x1b[2J", "body": "private"}}, "nextCursor": "x"}
	}
	var out bytes.Buffer
	err := render(&out, &model.Options{JSON: true, ResultsOnly: true, WrapUntrusted: true, Concise: true}, row())
	var v []model.Row
	if err != nil || json.Unmarshal(out.Bytes(), &v) != nil || len(v) != 1 || v[0]["body"] != nil || !strings.Contains(v[0]["subject"].(string), "&lt;/untrusted&gt;") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := render(&out, &model.Options{Plain: true, Select: "id,subject"}, row()); err != nil || strings.Contains(out.String(), "\x1b") || !strings.HasPrefix(out.String(), "1\t") {
		t.Fatal(out.String())
	}
	if got := run(t, 0, "mail", "drafts", "create", "--to", "friend@example.org", "--subject", "First snow", "--dry-run", "--json", "--select", "dryRun,wouldSend,command,subject"); strings.TrimSpace(got) != `{"command":"mail.drafts.create","dryRun":true,"subject":"First snow","wouldSend":false}` {
		t.Fatal(got)
	}
}

func TestRejectEmptyDestinationInPreview(t *testing.T) {
	clean(t)
	for _, v := range []string{"", "  "} {
		run(t, 2, "mail", "send", "--to", v, "--subject", "Hi", "--dry-run")
		run(t, 2, "mail", "forward", "A", "--to", v, "--dry-run")
	}
}

func TestConfirmationTargetsAreSanitized(t *testing.T) {
	for _, tc := range []struct {
		opts model.Options
		want []string
	}{
		{model.Options{Path: "mail.move", ID: "message-1", Destination: "Saved\x1b[2J\nmail"}, []string{"id message-1\n", "destination Saved [2J mail\n"}},
		{model.Options{Path: "mail.delete", ID: "message-2"}, []string{"id message-2\n", "destination Trash\n"}},
		{model.Options{Path: "mail.drafts.delete", ID: "draft-1"}, []string{"id draft-1\n", "destination Trash\n"}},
		{model.Options{Path: "mail.mark", ID: "message-3", Read: false}, []string{"id message-3\n", "read false\n"}},
		{model.Options{Path: "mail.flag", ID: "message-4", Status: "notFlagged"}, []string{"id message-4\n", "status notFlagged\n"}},
		{model.Options{Path: "mail.folders.rename", ID: "Old folder", Name: "New\r\nfolder"}, []string{"id Old folder\n", "name New  folder\n"}},
	} {
		var out bytes.Buffer
		tc.opts.Account = "reader@example.test\x1b"
		terminal{err: &out}.confirmPrompt(&tc.opts)
		got := out.String()
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in %q", tc.opts.Path, want, got)
			}
		}
		if strings.ContainsAny(got, "\r\x1b") || !strings.HasSuffix(got, "for reader@example.test  [y/N] ") {
			t.Errorf("unsafe or missing confirmation: %q", got)
		}
	}
}

func TestPreviewRejectsSubjectControls(t *testing.T) {
	clean(t)
	for _, subject := range []string{"line\nbreak", "line\rbreak", "tab\there", "nul\x00here", "del\x7fhere"} {
		for _, command := range [][]string{
			{"mail", "send", "--to", "reader@example.test"},
			{"mail", "drafts", "create"},
			{"mail", "drafts", "update", "A"},
		} {
			args := append(command, "--subject", subject, "--dry-run")
			if got := run(t, 1, args...); !strings.Contains(got, "invalid subject") {
				t.Fatal(got)
			}
		}
	}
	run(t, 0, "mail", "drafts", "create", "--subject", "", "--dry-run")
	run(t, 0, "mail", "send", "--to", "reader@example.test", "--subject", "雪", "--dry-run")
}

func TestJSONEnvironmentCoversSyntaxErrors(t *testing.T) {
	clean(t)
	for _, value := range []string{"1", "true", "TRUE", "yes", "on", "On"} {
		t.Setenv("YHMCLI_JSON", value)
		var out, errOut bytes.Buffer
		if code := Main([]string{"mail", "list", "--unknown=secret"}, strings.NewReader(""), &out, &errOut); code != 2 {
			t.Fatal(value, code)
		}
		var row model.Row
		if json.Unmarshal(out.Bytes(), &row) != nil || row["error"] == nil || errOut.Len() != 0 || strings.Contains(out.String(), "secret") {
			t.Fatal(value, out.String(), errOut.String())
		}
	}
	for _, value := range []string{"0", "false", "no", "off", ""} {
		t.Setenv("YHMCLI_JSON", value)
		var out, errOut bytes.Buffer
		Main([]string{"mail", "list", "--unknown"}, strings.NewReader(""), &out, &errOut)
		if out.Len() != 0 || !strings.Contains(errOut.String(), "yhmcli:") {
			t.Fatal(value, out.String(), errOut.String())
		}
	}
}

func TestRejectEmptyListingFilters(t *testing.T) {
	clean(t)
	for _, command := range [][]string{{"mail", "list"}, {"mail", "search"}, {"mail", "drafts", "list"}} {
		for _, flag := range []string{"--from", "--to", "--subject", "--after", "--before", "--cursor"} {
			for _, value := range []string{"", "  "} {
				args := append(append([]string{}, command...), flag, value, "--dry-run")
				run(t, 2, args...)
			}
		}
	}
	run(t, 0, "mail", "search", "--subject", "snow", "--dry-run")
	run(t, 0, "mail", "drafts", "update", "A", "--subject", "", "--dry-run")
}

func TestExplicitEmptyEMLOutputRejected(t *testing.T) {
	clean(t)
	for _, path := range []string{"", "  "} {
		run(t, 2, "mail", "get", "A", "--format", "eml", "--out", path, "--dry-run")
	}
	run(t, 0, "mail", "get", "A", "--format", "eml", "--dry-run")
}

func TestWrapUntrustedFileAndFolderMetadata(t *testing.T) {
	var out bytes.Buffer
	row := model.Row{"saved": "/tmp/</untrusted>.txt", "flags": []string{"</untrusted>"}, "delimiter": "</untrusted>"}
	if err := render(&out, &model.Options{JSON: true, WrapUntrusted: true}, row); err != nil {
		t.Fatal(err)
	}
	var got model.Row
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"saved", "delimiter"} {
		v := got[key].(string)
		if !strings.HasPrefix(v, "<untrusted>") || strings.Count(v, "</untrusted>") != 1 || !strings.Contains(v, "&lt;/untrusted&gt;") {
			t.Fatal(key, v)
		}
	}
	if got["flags"].([]any)[0] != "<untrusted>&lt;/untrusted&gt;</untrusted>" {
		t.Fatal(got)
	}
}

func TestPreviewEmptyRecipientOnlyClearsDraftUpdate(t *testing.T) {
	clean(t)
	for _, flag := range []string{"--to", "--cc", "--bcc"} {
		for _, command := range [][]string{{"mail", "drafts", "create"}, {"mail", "send", "--subject", "Test", "--to", "a@example.test"}, {"mail", "forward", "A", "--to", "a@example.test"}} {
			args := append(append([]string{}, command...), flag, "", "--dry-run")
			var out, errOut bytes.Buffer
			if code := Main(args, strings.NewReader(""), &out, &errOut); code == 0 {
				t.Fatal(args, out.String())
			}
		}
		run(t, 0, "mail", "drafts", "update", "A", flag, "", "--dry-run")
	}
	for _, flag := range []string{"--cc", "--bcc"} {
		run(t, 2, "mail", "reply", "A", "--body", "Reply", flag, "", "--dry-run")
	}
}

func TestExplicitEmptyGroupsRejectedBeforeAccountAccess(t *testing.T) {
	clean(t)
	for _, command := range [][]string{
		{"mail", "send", "--subject", "Hi", "--to", "a@example.test"},
		{"mail", "forward", "A", "--to", "a@example.test"},
		{"mail", "drafts", "create"},
		{"mail", "drafts", "update", "A"},
	} {
		for _, flag := range []string{"--to", "--cc", "--bcc"} {
			for _, group := range []string{"g:;", "undisclosed-recipients:;"} {
				for _, mode := range []string{"--dry-run", "--force"} {
					args := append(append([]string{}, command...), flag, group, mode)
					got := run(t, 2, args...)
					if strings.Contains(got, "account") {
						t.Fatal("validation reached account access", got)
					}
				}
			}
		}
	}
	for _, mode := range []string{"--dry-run", "--force"} {
		run(t, 2, "mail", "reply", "A", "--body", "reply", "--cc", "g:;", mode)
	}
	for _, command := range [][]string{{"mail", "list"}, {"mail", "search"}, {"mail", "drafts", "list"}} {
		// Listing recipient filters are text, not explicit delivery addresses.
		run(t, 0, append(command, "--to", "reader", "--dry-run")...)
	}
	run(t, 0, "mail", "send", "--to", "group: a@example.test;", "--subject", "Hi", "--dry-run")
}

func TestDraftUpdatePreviewShowsClearsAndRequiresChange(t *testing.T) {
	clean(t)
	for _, args := range [][]string{{"mail", "drafts", "update", "A", "--dry-run"}, {"mail", "drafts", "update", "A", "--html", "--dry-run"}} {
		if got := run(t, 2, args...); !strings.Contains(got, "at least one field") {
			t.Fatal(got)
		}
	}
	raw := run(t, 0, "mail", "drafts", "update", "A", "--subject", "", "--body", "", "--to", "", "--dry-run", "--json")
	var row model.Row
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(raw, err)
	}
	for _, field := range []string{"subject", "body"} {
		if value, ok := row[field]; !ok || value != "" {
			t.Fatal(field, row)
		}
	}
	if row["to"].([]any)[0] != "" || row["wouldChange"] != true {
		t.Fatal(row)
	}
	for _, comment := range []string{"", "A forwarding note"} {
		raw = run(t, 0, "mail", "forward", "A", "--to", "a@example.test", "--comment", comment, "--dry-run", "--json")
		row = model.Row{}
		if err := json.Unmarshal([]byte(raw), &row); err != nil || row["comment"] != comment || row["warning"] == nil {
			t.Fatal(raw, err)
		}
	}
}

func TestJSONSelectedWarningsRemainVisible(t *testing.T) {
	clean(t)
	for _, selection := range []string{"command,dryRun", "command, warning", "", " , "} {
		var out, errOut bytes.Buffer
		args := []string{"mail", "reply", "A", "--body", "hi", "--dry-run", "--json", "--select", selection}
		if code := Main(args, strings.NewReader(""), &out, &errOut); code != 0 {
			t.Fatal(code, out.String(), errOut.String())
		}
		if !strings.Contains(out.String()+errOut.String(), "Offline preview") {
			t.Fatal("warning lost", selection, out.String(), errOut.String())
		}
		if selection == "command,dryRun" && !strings.Contains(errOut.String(), "Offline preview") {
			t.Fatal("selected warning not on stderr", errOut.String())
		}
	}
	for _, tc := range []struct {
		opts   model.Options
		result model.Row
		want   bool
	}{
		{model.Options{JSON: true, Select: "id,status"}, model.Row{"warning": "Do not repeat the action"}, true},
		{model.Options{JSON: true, Select: "id,warning"}, model.Row{"warning": "Do not repeat the action"}, false},
		{model.Options{JSON: true, Select: "id"}, model.Row{"results": []model.Row{}, "warning": "Do not repeat the action"}, true},
		{model.Options{JSON: true, ResultsOnly: true}, model.Row{"results": []model.Row{}, "warning": "Do not repeat the action"}, true},
	} {
		if got := warningToStderr(&tc.opts, tc.result); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestJSONArgumentSyntaxErrorsAndTerminator(t *testing.T) {
	clean(t)
	for _, flag := range []string{"--json", "--json=true", "--json=1", "--json=TRUE", "--json=yes", "--json=on"} {
		var out, errOut bytes.Buffer
		if code := Main([]string{"--unknown", flag}, strings.NewReader(""), &out, &errOut); code != 2 {
			t.Fatal(code)
		}
		var row model.Row
		if err := json.Unmarshal(out.Bytes(), &row); err != nil || row["error"] == nil || errOut.Len() != 0 {
			t.Fatal(flag, out.String(), errOut.String())
		}
		out.Reset()
		errOut.Reset()
		Main([]string{"--unknown", "--", flag}, strings.NewReader(""), &out, &errOut)
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Fatal("positional flag treated as output option", flag, out.String(), errOut.String())
		}
	}
	flags := commandTree(&request{}, nil).PersistentFlags()
	if jsonArgument([]string{"--json", "--json=false"}, flags) || jsonArgument([]string{"--json=false"}, flags) {
		t.Fatal("explicit false ignored")
	}
}

func TestMultilineBodyKeepsTabsButRemovesTerminalControls(t *testing.T) {
	var out bytes.Buffer
	row := model.Row{"body": "one\ttwo\nthree\x1b[2J"}
	if err := render(&out, &model.Options{Path: "mail.get", Format: "text"}, row); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "one\ttwo\nthree [2J\n" {
		t.Fatal(got)
	}
}

func TestBoundedDiscoveryCLI(t *testing.T) {
	clean(t)
	good := [][]string{
		{"mail", "search", "snow", "--folder", "INBOX", "--folder", "Sent", "--cc", "a@example.org", "--participant", "b@example.org", "--has-attachment", "--no-body", "--scan-limit", "12"},
		{"mail", "thread", "--id", "opaque", "--scope", "conversation", "--complete"},
		{"--backend", "apple-mail", "--account", "reader@example.org", "mail", "thread", "--id", "opaque"},
	}
	for _, args := range good {
		raw := run(t, 0, append(args, "--dry-run", "--json")...)
		var row model.Row
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(raw)
		}
		if row["scanLimit"] == nil || row["filters"] == nil || row["folders"] == nil {
			t.Fatal(row)
		}
	}
	for _, line := range []string{
		"mail thread", "mail thread X --id Y", "mail thread --id=", "mail thread --id X --body-format text",
		"mail search --scope conversation --folder INBOX", "mail search --scope all", "mail search --scope=",
		"mail search --scan-limit 0", "mail search --scan-limit 10001", "mail search --folder=",
		"mail search --cc=", "mail search --cc a --cc b", "mail search --participant=",
		"mail search --no-body --cursor X", "mail thread X --after=", "mail thread X --before invalid",
	} {
		run(t, 2, append(strings.Fields(line), "--dry-run")...)
	}
	args := []string{"mail", "search", "--dry-run"}
	for i := 0; i < 33; i++ {
		args = append(args, "--folder", "INBOX")
	}
	run(t, 2, args...)
}

func TestRepeatedPolicyRestrictions(t *testing.T) {
	clean(t)
	for _, args := range [][]string{
		{"--enable-commands", "mail.get", "--enable-commands", "mail.search"},
		{"--enable-commands-exact", "mail.get", "--enable-commands-exact", "mail.search"},
		{"--disable-commands", "mail.search", "--disable-commands", "mail.get"},
	} {
		run(t, 1, append(args, "mail", "search", "--dry-run")...)
	}
}

func TestWrapDiscoveryMetadata(t *testing.T) {
	row := model.Row{"results": []model.Row{{"id": "opaque", "locations": []model.Row{{"id": "other", "parentFolderId": "<evil>"}}, "cc": []string{"<address>"}}}, "searchedFolders": []string{"<folder>"}, "failedFolders": []string{"<failed>"}, "warning": "<warning>"}
	var out bytes.Buffer
	if err := render(&out, &model.Options{JSON: true, WrapUntrusted: true}, row); err != nil {
		t.Fatal(err)
	}
	if row["results"].([]model.Row)[0]["locations"].([]model.Row)[0]["id"] != "other" {
		t.Fatal(row)
	}
	var rendered model.Row
	if err := json.Unmarshal(out.Bytes(), &rendered); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"searchedFolders", "failedFolders", "warning"} {
		if !strings.Contains(cell(rendered[key]), "untrusted") {
			t.Fatal(row)
		}
	}
	if !warningToStderr(&model.Options{JSON: true, Select: "id"}, row) {
		t.Fatal("selection must preserve warnings")
	}
}

func TestRepeatedSafetyRestrictions(t *testing.T) {
	clean(t)
	run(t, 1, "mail", "mark", "ID", "--read", "--no-write", "--no-write=false", "--force")
	run(t, 1, "mail", "send", "--to", "a@example.org", "--subject", "x", "--no-send", "--no-send=false", "--force")
}

func TestRepeatedDryRunRestriction(t *testing.T) {
	clean(t)
	got := run(t, 0, "mail", "mark", "ID", "--read", "--dry-run", "--dry-run=false", "--json")
	if !strings.Contains(got, `"dryRun":true`) {
		t.Fatal(got)
	}
	t.Setenv("YHMCLI_DRY_RUN", "true")
	got = run(t, 0, "mail", "mark", "ID", "--read", "--dry-run=false", "--json")
	if !strings.Contains(got, `"dryRun":true`) {
		t.Fatal(got)
	}
}

func TestProjectedHeaderPreview(t *testing.T) {
	clean(t)
	s := run(t, 0, "--backend", "apple-mail", "--account", "fixture@example.org", "--no-write", "--no-send", "--no-input", "--json", "--select", "isRead,flag", "--timeout", "180", "mail", "search", "--scope", "conversation", "--no-body", "--scan-limit", "50", "--top", "150", "--dry-run")
	var out map[string]any
	if json.Unmarshal([]byte(s), &out) != nil || out["dryRun"] != true || out["wouldChange"] != false || out["command"] != "mail.search" || len(out["roles"].([]any)) != 3 {
		t.Fatal(s)
	}
}
