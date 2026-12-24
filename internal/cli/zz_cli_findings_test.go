package cli

// Copy to internal/cli/zz_findings_test.go, then:
//   go test -count=1 -run 'TestFinding' ./internal/cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sghanna/yhmcli/internal/model"
)

// A: a block that names no real command is accepted and blocks nothing.
func TestFindingA(t *testing.T) {
	clean(t)
	send := []string{"mail", "send", "--account", "reader@example.org", "-t", "one@example.org", "-s", "Test", "--dry-run"}
	run(t, 1, append(send, "--disable-commands", "mail.send")...) // correct spelling blocks
	for _, deny := range []string{"mail send", "mail.sned", "mail.*", "Mail.Send", "mail."} {
		for _, env := range []bool{false, true} {
			var out, err bytes.Buffer
			args := append([]string{}, send...)
			if env {
				t.Setenv("YHMCLI_DISABLE_COMMANDS", deny)
			} else {
				args = append(args, "--disable-commands", deny)
			}
			if Main(args, strings.NewReader(""), &out, &err) == 0 && err.Len() == 0 {
				t.Errorf("block %q (environment %v) allows mail.send and says nothing", deny, env)
			}
			t.Setenv("YHMCLI_DISABLE_COMMANDS", "")
		}
	}
}

// M: a misspelled field gives empty rows and a success exit.
func TestFindingM(t *testing.T) {
	var out bytes.Buffer
	rows := model.Row{"results": []model.Row{{"id": "1", "from": "a@example.org"}}}
	o := &model.Options{Path: "mail.list", JSON: true, Select: "sender"}
	var warn bytes.Buffer
	writeWarning(&warn, o, rows)
	if e := render(&out, o, rows); e == nil && warn.Len() == 0 {
		t.Errorf("--select sender gives %s with no warning", strings.TrimSpace(out.String()))
	}
}

// U: asking for the same message twice wraps its text twice.
func TestFindingU(t *testing.T) {
	same := model.Row{"id": "1", "subject": "Hi"}
	var out bytes.Buffer
	if e := render(&out, &model.Options{Path: "mail.batch", JSON: true, WrapUntrusted: true}, model.Row{"results": []model.Row{same, same}}); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), "&lt;untrusted") || strings.Contains(out.String(), `\u0026lt;untrusted`) {
		t.Errorf("double wrapped: %s", strings.TrimSpace(out.String()))
	}
}

func TestDenyNamesValidateEveryInput(t *testing.T) {
	clean(t)
	base := []string{"version"}
	for _, flags := range [][]string{
		{"--disable-commands", "mail.typo", "--disable-commands", "mail.send"},
		{"--disable-commands", "mail.send,mail.typo"},
		{"--disable-commands", "mail.send,"},
	} {
		run(t, 1, append(append([]string{}, base...), flags...)...)
	}
	t.Setenv("YHMCLI_DISABLE_COMMANDS", "mail.typo")
	run(t, 1, "version", "--disable-commands", "mail.send")
	t.Setenv("YHMCLI_DISABLE_COMMANDS", "")
	r := &request{}
	commandTree(r, func() error { return nil })
	for name := range r.commandNames {
		if name != "version" {
			run(t, 0, "version", "--disable-commands", name)
		}
	}
}

func TestSelectionWarningsAreNonfatalAndRespectEmptyResults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options model.Options
		row     model.Row
		warn    bool
	}{
		{"partial selection", model.Options{JSON: true, Select: "id,typo"}, model.Row{"results": []model.Row{{"id": "1"}}}, true},
		{"successful change", model.Options{Path: "mail.mark", JSON: true, Select: "typo"}, model.Row{"changed": true}, true},
		{"empty", model.Options{JSON: true, Select: "typo"}, model.Row{"results": []model.Row{}}, false},
		{"sparse", model.Options{JSON: true, Select: "id,optional"}, model.Row{"results": []model.Row{{"id": "1"}, {"optional": true}}}, false},
		{"dry run", model.Options{DryRun: true, JSON: true, Select: "id"}, model.Row{"dryRun": true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, warn bytes.Buffer
			writeWarning(&warn, &tc.options, tc.row)
			if (warn.Len() > 0) != tc.warn {
				t.Fatalf("warning %q", warn.String())
			}
			if err := render(&out, &tc.options, tc.row); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRenderDoesNotMutateRepeatedRows(t *testing.T) {
	same := model.Row{"id": "1", "subject": "Hi", "body": "Body"}
	result := model.Row{"results": []model.Row{same, same}, "warning": "Notice"}
	var first, second bytes.Buffer
	o := &model.Options{JSON: true, WrapUntrusted: true, Concise: true, Select: "id,subject"}
	if err := render(&first, o, result); err != nil {
		t.Fatal(err)
	}
	if err := render(&second, o, result); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() || same["body"] != "Body" || same["subject"] != "Hi" || result["warning"] != "Notice" {
		t.Fatalf("mutated result: %#v", result)
	}
}
