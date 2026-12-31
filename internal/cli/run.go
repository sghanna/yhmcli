package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/sghanna/yhmcli/internal/account"
	"github.com/sghanna/yhmcli/internal/apple"
	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/mailbox"
	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
	"github.com/sghanna/yhmcli/internal/setup"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

type terminal struct {
	input    *bufio.Reader
	in       io.Reader
	out, err io.Writer
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func (t terminal) confirm(o *model.Options, review model.Row) error {
	if o.Force {
		return nil
	}
	if o.NoInput || !isTTY(t.in) {
		return errors.New("review with --dry-run first. A noninteractive change requires explicit --force")
	}
	if review != nil {
		for _, k := range []string{"recipients", "subject", "attachments"} {
			if v, ok := review[k]; ok {
				fmt.Fprintln(t.err, k, safe(fmt.Sprint(v), false))
			}
		}
	}
	t.confirmPrompt(o)
	line, err := t.input.ReadString('\n')
	if err == nil && slices.Contains([]string{"yes", "y"}, strings.ToLower(strings.TrimSpace(line))) {
		return nil
	}
	return errors.New("canceled")
}

// confirmPrompt includes the requested target without emitting terminal controls.
func (t terminal) confirmPrompt(o *model.Options) {
	for _, field := range []struct{ name, value string }{
		{"id", o.ID}, {"destination", o.Destination}, {"name", o.Name},
	} {
		if field.value != "" {
			fmt.Fprintln(t.err, field.name, safe(field.value, false))
		}
	}
	switch o.Path {
	case "mail.mark":
		fmt.Fprintln(t.err, "read", o.Read)
	case "mail.flag":
		fmt.Fprintln(t.err, "status", safe(o.Status, false))
	case "mail.delete", "mail.drafts.delete":
		fmt.Fprintln(t.err, "destination", "Trash")
	}
	fmt.Fprintf(t.err, "Confirm %s for %s [y/N] ", safe(o.Path, false), safe(o.Account, false))
}

func preview(o *model.Options, e effects) (model.Row, error) {
	if e.change && strings.IndexFunc(o.Subject, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return nil, errors.New("invalid subject")
	}
	row := model.Row{"command": o.Path, "dryRun": true, "wouldSend": e.send, "wouldChange": e.change, "wouldSaveFile": e.file, "account": nil}
	if o.Account != "" {
		row["account"] = o.Account
	}
	if o.Backend == "apple-mail" {
		row["backend"] = o.Backend
		row["supported"] = apple.Supported(o.Path)
	}
	for k, v := range map[string]string{"folder": o.Folder, "name": o.Name, "destination": o.Destination, "file": o.File, "out": o.Out, "attachmentId": o.AttachmentID, "subject": o.Subject, "id": o.ID, "status": o.Status, "body": o.Body, "comment": o.Comment} {
		if k == "folder" && !slices.Contains([]string{"mail.list", "mail.search", "mail.delta", "mail.thread"}, o.Path) {
			continue
		}
		if k == "body" && v == "-" {
			v = "(stdin)"
		}
		if v != "" || ((k == "subject" || k == "body" || k == "comment") && o.Set[k]) {
			row[k] = v
		}
	}
	if discovery.Enabled(o) {
		row["scope"], row["scanLimit"], row["top"] = o.Scope, o.ScanLimit, o.Top
		folders := o.Folders
		if len(folders) == 0 && o.Scope == "" && !(o.Path == "mail.thread" && o.ID != "") {
			folders = []string{o.Folder}
		}
		if folders == nil {
			folders = []string{}
		}
		row["folders"] = folders
		if o.Scope == "conversation" {
			row["roles"] = []string{"inbox", "sent", "archive"}
		}
		if len(folders) > 1 || o.Scope != "" || o.Path == "mail.thread" && o.ID != "" && !o.Set["folder"] {
			delete(row, "folder")
		}
		if o.ID != "" {
			row["seed"] = o.ID
		}
		row["filters"] = model.Row{"query": o.Query, "from": o.Sender, "to": o.To, "cc": o.CC, "participant": o.Participant, "hasAttachment": o.HasAttachment, "noBody": o.NoBody || o.Path == "mail.thread", "after": o.After, "before": o.Before, "unread": o.Unread, "flagged": o.Flagged, "subject": o.Subject}
		if o.Path == "mail.thread" {
			row["conversationId"], row["complete"] = o.Conversation, o.Complete
		}
	}
	if o.Path == "mail.mark" {
		row["read"] = o.Read
	}
	if o.Draft {
		row["draft"] = true
	}
	if o.ReplyAll {
		row["replyAll"] = true
	}
	if o.HTML {
		row["html"] = true
	}
	if len(o.Attach) > 0 {
		row["attach"] = o.Attach
	}
	for k, values := range map[string][]string{"to": o.To, "cc": o.CC, "bcc": o.BCC} {
		if len(values) == 0 {
			continue
		}
		if !e.change || o.Path == "mail.drafts.update" && len(values) == 1 && values[0] == "" {
			row[k] = values
			continue
		}
		valid, err := message.ValidateRecipients(values)
		if err != nil {
			return nil, err
		}
		row[k] = valid
	}
	if o.Path == "mail.reply" || o.Path == "mail.forward" || o.Path == "mail.drafts.send" {
		row["warning"] = "Offline preview. Review the original message and recipients before sending."
	}
	return row, nil
}

func (t terminal) login(o *model.Options) (model.Row, error) {
	if o.Account == "" {
		return nil, errors.New("specify --account with your Yahoo address")
	}
	if o.NoInput || !isTTY(t.in) {
		return nil, errors.New("use an interactive terminal for the hidden Yahoo app password prompt")
	}
	list, err := account.List()
	if err != nil {
		return nil, err
	}
	if slices.Contains(list, o.Account) {
		return nil, errors.New("account already registered. Try auth status --check")
	}
	fmt.Fprint(t.err, "Yahoo app password (hidden): ")
	raw, err := term.ReadPassword(int(t.in.(*os.File).Fd()))
	fmt.Fprintln(t.err)
	defer clear(raw)
	if err != nil {
		return nil, errors.New("hidden password input unavailable")
	}
	secret := strings.ReplaceAll(string(raw), " ", "")
	if secret == "" || strings.IndexFunc(secret, func(c rune) bool { return c < 33 || c > 126 }) >= 0 {
		return nil, errors.New("enter a valid Yahoo app password")
	}
	if _, err = mailbox.Verify(o.Account, secret, o.Timeout); err != nil {
		return nil, err
	}
	if err = account.Save(o.Account, secret); err != nil {
		return nil, err
	}
	return model.Row{"account": o.Account, "registered": true, "imapVerified": true}, nil
}

func readBody(in io.Reader) (string, error) {
	const maxBodyBytes = 25 << 20
	b, err := io.ReadAll(io.LimitReader(in, maxBodyBytes+1))
	if len(b) > maxBodyBytes {
		return "", errors.New("stdin body exceeds the 25 MiB local limit")
	}
	if err != nil {
		return "", errors.New("cannot read the body from stdin")
	}
	return string(b), nil
}

func (t terminal) run(o *model.Options) (model.Row, error) {
	if o.Path == "version" {
		return model.Row{"version": Version}, nil
	}
	if o.Account != "" {
		a, err := account.Normalize(o.Account)
		if err != nil {
			return nil, err
		}
		o.Account = a
	}
	if o.Backend == "apple-mail" && o.Account == "" {
		return nil, errors.New("choose the Apple Mail account with --account or YHMCLI_ACCOUNT")
	}
	e := effectsOf(o)
	if o.DryRun {
		return preview(o, e)
	}
	if err := e.check(o); err != nil {
		return nil, err
	}
	if o.Backend == "apple-mail" {
		if !apple.Supported(o.Path) || e.change {
			return nil, errors.New("Apple Mail mode is read-only. This command is unavailable")
		}
		return apple.Run(o)
	}
	switch o.Path {
	case "doctor":
		return mailbox.Doctor(o.Timeout)
	case "auth.setup":
		if o.NoInput || !isTTY(t.in) {
			return nil, errors.New("start guided setup in an interactive Mac terminal")
		}
		address, err := setup.Run(o.Account, o.Timeout)
		if err != nil {
			return nil, err
		}
		return model.Row{"account": address, "registered": true, "imapVerified": true}, nil
	case "auth.login":
		return t.login(o)
	case "auth.logout":
		if o.Account == "" {
			a, err := account.Resolve("")
			if err != nil {
				return nil, err
			}
			o.Account = a
		}
		if err := t.confirm(o, nil); err != nil {
			return nil, err
		}
		if err := account.Forget(o.Account); err != nil {
			return nil, err
		}
		return model.Row{"account": o.Account, "localCredentialRemoved": true, "revokedAtYahoo": false}, nil
	case "auth.list", "auth.status":
		if !o.Check {
			list, err := account.List()
			if err != nil {
				return nil, err
			}
			if o.Path == "auth.list" {
				rows := []model.Row{}
				for _, a := range list {
					rows = append(rows, model.Row{"account": a})
				}
				return model.Row{"results": rows}, nil
			}
			if o.Account == "" && len(list) == 1 {
				o.Account = list[0]
			}
			var chosen any
			if o.Account != "" {
				chosen = o.Account
			}
			return model.Row{"account": chosen, "registered": slices.Contains(list, o.Account), "accountCount": len(list)}, nil
		}
	}
	a, err := account.Resolve(o.Account)
	if err != nil {
		return nil, err
	}
	o.Account = a
	if o.Path == "whoami" {
		return model.Row{"account": a}, nil
	}
	if e.change && !o.Force && (o.NoInput || !isTTY(t.in)) {
		return nil, errors.New("review with --dry-run first. A noninteractive change requires explicit --force")
	}
	if e.change && !e.send {
		if err = t.confirm(o, nil); err != nil {
			return nil, err
		}
	}
	if o.Body == "-" {
		if isTTY(t.in) && e.send && !o.Force {
			return nil, errors.New("use --review with stdin or supply --body text for interactive sending")
		}
		o.Body, err = readBody(t.input)
		if err != nil {
			return nil, err
		}
	}
	if o.Token == "-" {
		const max = 2 << 20
		b, err := io.ReadAll(io.LimitReader(t.input, max+3))
		if err != nil || len(b) > max+2 {
			return nil, errors.New("cannot read delta token or token too large")
		}
		o.Token = strings.TrimSpace(string(b))
		if o.Token == "" {
			return nil, errors.New("empty token on stdin")
		}
	}
	o.ConfirmSend = func(review model.Row) error { return t.confirm(o, review) }
	var raw []byte
	if o.Path == "mail.send" {
		raw, err = message.Compose(o, nil)
		if err != nil {
			return nil, err
		}
		if o.Review {
			return message.Deliver(o, "", raw)
		}
	}
	password, err := account.Password(a)
	if err != nil {
		return nil, err
	}
	switch o.Path {
	case "mail.send":
		return message.Deliver(o, password, raw)
	case "auth.status":
		uidOnly, err := mailbox.Verify(a, password, o.Timeout)
		if err != nil {
			return nil, err
		}
		return model.Row{"account": a, "imapVerified": true, "uidOnly": uidOnly}, nil
	default:
		return mailbox.Run(o, password)
	}
}

// Main never echoes unknown arguments, which may contain mail or credentials.
func Main(argv []string, in io.Reader, out, errOut io.Writer) int {
	r := &request{}
	t := terminal{bufio.NewReader(in), in, out, errOut}
	code := 2
	root := commandTree(r, func() error {
		if err := r.settings(); err != nil {
			code = 1
			return err
		}
		if err := validate(&r.Options); err != nil {
			return err
		}
		code = 1
		result, err := t.run(&r.Options)
		if err != nil {
			return err
		}
		writeWarning(errOut, &r.Options, result)
		if err := render(out, &r.Options, result); err != nil {
			if r.Accepted {
				return errors.New("message accepted. Do not resend. Check Sent and any draft cleanup")
			}
			return errors.New("output failed. Check the result before repeating a change")
		}
		return nil
	})
	root.SetArgs(argv)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetIn(in)
	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	if code == 2 && r.Path == "" {
		target := "yhmcli"
		if cmd != nil {
			target = cmd.CommandPath()
		}
		err = fmt.Errorf("check the command and its arguments with %s --help", target)
	}
	jsonEnv, _ := envBool(os.Getenv("YHMCLI_JSON"))
	if cmd == nil {
		cmd = root
	}
	if r.JSON || jsonEnv || (r.Path == "" && jsonArgument(argv, cmd.Flags())) {
		_ = json.NewEncoder(out).Encode(model.Row{"error": safe(err.Error(), false)})
	} else {
		fmt.Fprintln(errOut, "yhmcli:", safe(err.Error(), false))
	}
	return code
}

// jsonArgument also handles syntax errors before Cobra reaches the JSON flag.
func jsonArgument(argv []string, flags *pflag.FlagSet) bool {
	selected := false
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			break
		}
		if arg == "--json" {
			selected = true
		} else if value, ok := strings.CutPrefix(arg, "--json="); ok {
			if v, err := envBool(value); err == nil {
				selected = v
			}
		} else if name, ok := strings.CutPrefix(arg, "--"); ok {
			if flag := flags.Lookup(name); flag != nil && flag.NoOptDefVal == "" {
				i++ // A separate value can itself be "--json" or "--".
			}
		} else if group, ok := strings.CutPrefix(arg, "-"); ok {
			for j := 0; j < len(group); j++ {
				flag := flags.ShorthandLookup(group[j : j+1])
				if flag == nil {
					break
				}
				if flag.NoOptDefVal == "" {
					if j == len(group)-1 {
						i++
					}
					break // Any suffix is the value, including "-s=value".
				}
			}
		}
	}
	return selected
}

func writeWarning(out io.Writer, o *model.Options, result model.Row) {
	rows, listing := result["results"].([]model.Row)
	if !listing {
		rows = []model.Row{result}
	}
	if len(rows) > 0 && !o.DryRun {
		for _, field := range strings.Split(o.Select, ",") {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			found := slices.ContainsFunc(rows, func(row model.Row) bool { _, ok := row[field]; return ok })
			if !found {
				label := any(field)
				if o.WrapUntrusted {
					label = wrap(field)
				}
				fmt.Fprintf(out, "warning: --select field %s is absent from every result row\n", safe(cell(label), false))
			}
		}
	}

	if w, ok := result["warning"]; ok && warningToStderr(o, result) {
		if o.WrapUntrusted {
			w = wrap(w)
		}
		fmt.Fprintln(out, safe(cell(w), false))
	}
}

func warningToStderr(o *model.Options, result model.Row) bool {
	if !o.JSON {
		return true
	}
	if _, listing := result["results"].([]model.Row); listing {
		return o.ResultsOnly || strings.TrimSpace(o.Select) != ""
	}
	selected := false
	for _, field := range strings.Split(o.Select, ",") {
		field = strings.TrimSpace(field)
		if field == "warning" {
			return false
		}
		selected = selected || field != ""
	}
	return selected
}
