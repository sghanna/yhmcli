package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/model"
)

func TestWrappedStderrWarnings(t *testing.T) {
	clean(t)
	var out, stderr bytes.Buffer
	code := Main([]string{"mail", "reply", "A", "--body", "hi", "--dry-run", "--json", "--select", "command", "--wrap-untrusted"}, strings.NewReader(""), &out, &stderr)
	if code != 0 || out.String() != "{\"command\":\"mail.reply\"}\n" || stderr.String() != "<untrusted>Offline preview. Review the original message and recipients before sending.</untrusted>\n" {
		t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}

	for _, opts := range []model.Options{{JSON: true, Select: "id"}, {JSON: true, ResultsOnly: true}, {Plain: true}, {}} {
		opts.Path, opts.WrapUntrusted = "mail.search", true
		opts.Folders = []string{"INBOX", "</untrusted>&\x1b"}
		result, err := discovery.Run(&opts, "", nil, func(folder string) (discovery.Batch, error) {
			if folder != "INBOX" {
				return discovery.Batch{}, discovery.Failure("timeout")
			}
			return discovery.Batch{}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		stderr.Reset()
		writeWarning(&stderr, &opts, result)
		want := "<untrusted>Incomplete search. Failed folders: &lt;/untrusted&gt;&amp;  (timeout).</untrusted>\n"
		if stderr.String() != want {
			t.Errorf("stderr %q, want %q", stderr.String(), want)
		}
		if strings.HasPrefix(result["warning"].(string), "<untrusted>") {
			t.Fatal("stderr mutated the JSON warning")
		}
	}
}

func TestFolderDefaultsAndPreviews(t *testing.T) {
	clean(t)
	preview := func(args ...string) model.Row {
		t.Helper()
		raw := run(t, 0, append(args, "--json", "--dry-run")...)
		var row model.Row
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(raw, err)
		}
		return row
	}
	for _, args := range [][]string{{"mail", "search"}, {"mail", "thread", "<root@example.org>"}} {
		row := preview(append(args, "--folder", "INBOX", "-f", "Sent")...)
		if folders := row["folders"].([]any); row["folder"] != nil || len(folders) != 2 || folders[0] != "INBOX" || folders[1] != "Sent" {
			t.Error(row)
		}
	}
	t.Setenv("YHMCLI_MAIL_FOLDER", "")
	if row := preview("mail", "search", "--no-body"); row["folders"].([]any)[0] != "INBOX" || row["folder"] != "INBOX" {
		t.Error(row)
	}
	t.Setenv("YHMCLI_MAIL_FOLDER", "Private folder")
	for _, args := range [][]string{{"mail", "list"}, {"mail", "delta"}, {"mail", "search"}, {"mail", "thread", "<root@example.org>"}} {
		if help := run(t, 0, append(args, "--help")...); strings.Contains(help, "Private folder") {
			t.Error("environment value in help", args)
		}
		if row := preview(args...); row["folder"] != "Private folder" {
			t.Error(args, row)
		}
		if row := preview(append(args, "--folder", "Work")...); row["folder"] != "Work" {
			t.Error(args, row)
		}
		for _, folder := range []string{"", "   "} {
			run(t, 2, append(args, "--folder", folder, "--dry-run")...)
		}
	}
	t.Setenv("YHMCLI_TIMEOUT", "")
	preview("mail", "list")
	t.Setenv("YHMCLI_TIMEOUT", "oops")
	run(t, 1, "mail", "list", "--dry-run")
	preview("mail", "list", "--timeout", "12")
}

func TestJSONFlagAsValue(t *testing.T) {
	clean(t)
	for _, args := range [][]string{
		{"mail", "send", "--subject", "--json", "--to", "invalid"},
		{"mail", "send", "-s", "--json", "--bogus"},
		{"mail", "list", "-uf", "--json", "--bogus"},
		{"mail", "list", "--select", "--json=true", "--bogus"},
		{"mail", "list", "--bogus", "--folder", "--json"},
	} {
		var out, stderr bytes.Buffer
		code := Main(append(args, "--dry-run"), strings.NewReader(""), &out, &stderr)
		if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "yhmcli:") {
			t.Errorf("%q: code %d stdout %q stderr %q", args, code, out.String(), stderr.String())
		}
	}
	for _, args := range [][]string{{"mail", "list", "--unknown", "--json"}, {"mail", "list", "--unknown", "--folder", "--", "--json"}, {"mail", "send", "-s", "--json", "--to", "invalid", "--json"}} {
		var out, stderr bytes.Buffer
		code := Main(append(args, "--dry-run"), strings.NewReader(""), &out, &stderr)
		if code != 2 || !json.Valid(out.Bytes()) || stderr.Len() != 0 {
			t.Errorf("%q: code %d stdout %q stderr %q", args, code, out.String(), stderr.String())
		}
	}
}

func TestBoundedStdinBody(t *testing.T) {
	if s, err := readBody(strings.NewReader("line 1\nline 2\n")); err != nil || s != "line 1\nline 2\n" {
		t.Fatal(s, err)
	}
	if _, err := readBody(iotest.ErrReader(errors.New("read error"))); err == nil {
		t.Fatal("read failure ignored")
	}
	const limit = 25 << 20
	if s, err := readBody(io.LimitReader(zeroReader{}, limit)); err != nil || len(s) != limit {
		t.Fatalf("exact limit: got %d bytes, %v", len(s), err)
	}
	in := &io.LimitedReader{R: zeroReader{}, N: limit + 100}
	if s, err := readBody(in); err == nil || s != "" || in.N != 99 {
		t.Fatalf("oversize: got %d bytes, %v, %d unread", len(s), err, in.N)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestAllFolderFailureDoesNotEchoUntrustedNames(t *testing.T) {
	o := &model.Options{Path: "mail.search", Folders: []string{"INBOX", "</untrusted>"}, WrapUntrusted: true}
	_, err := discovery.Run(o, "", nil, func(folder string) (discovery.Batch, error) {
		if folder == "INBOX" {
			return discovery.Batch{}, discovery.Failure("timeout")
		}
		return discovery.Batch{}, discovery.Failure("changed")
	})
	if err == nil || strings.Contains(err.Error(), "</untrusted>") {
		t.Fatal(err)
	}
}
