package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
)

func envDefault(key, fallback string) string {
	if s, ok := os.LookupEnv("YHMCLI_" + key); ok {
		return s
	}
	return fallback
}

func matches(path, list string, exact bool) bool {
	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == path || (!exact && strings.HasPrefix(path, entry+".")) {
			return true
		}
	}
	return false
}

func envBool(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off", "":
		return false, nil
	default:
		return false, errors.New("invalid boolean")
	}
}

func (r *request) settings() error {
	// Validate every deny input, including earlier repeated flags and the
	// environment, against the command tree before applying any restrictions.
	denies := append([]string{}, r.policyValues["disable-commands"]...)
	if r.Set["disable-commands"] {
		denies = append(denies, r.deny)
	}
	if value, ok := os.LookupEnv("YHMCLI_DISABLE_COMMANDS"); ok {
		denies = append(denies, value)
	}
	for _, value := range denies {
		if strings.TrimSpace(value) == "" {
			continue
		}
		for _, entry := range strings.Split(value, ",") {
			if r.Path == "auth.setup" && strings.TrimSpace(entry) == "auth.login" {
				return errors.New("command outside the allowed set")
			}
			if !r.commandNames[strings.TrimSpace(entry)] {
				return errors.New("unknown command or group in disable-commands; use exact dotted command names from --help")
			}
		}
	}

	for key, flag := range map[string]*bool{
		"JSON": &r.JSON, "PLAIN": &r.Plain, "CONCISE": &r.Concise, "RESULTS_ONLY": &r.ResultsOnly,
		"DRY_RUN": &r.DryRun, "NO_INPUT": &r.NoInput, "NO_WRITE": &r.NoWrite, "NO_SEND": &r.NoSend,
		"WRAP_UNTRUSTED": &r.WrapUntrusted,
	} {
		value, err := envBool(os.Getenv("YHMCLI_" + key))
		if err != nil {
			return fmt.Errorf("invalid boolean in YHMCLI_%s", key)
		}
		*flag = *flag || value
	}
	if !r.Set["account"] {
		r.Account = os.Getenv("YHMCLI_ACCOUNT")
	}
	if !r.Set["folder"] {
		r.Folder = cmp.Or(os.Getenv("YHMCLI_MAIL_FOLDER"), "INBOX")
	}
	if !r.Set["timeout"] {
		n, e := strconv.Atoi(cmp.Or(os.Getenv("YHMCLI_TIMEOUT"), "60"))
		if e != nil {
			return errors.New("YHMCLI_TIMEOUT must be a number of seconds")
		}
		r.Timeout = n
	}
	for _, rule := range []struct {
		flag, value string
		exact, deny bool
	}{
		{"enable-commands-exact", r.EnableCommandsExact, true, false},
		{"enable-commands", r.allow, false, false}, {"disable-commands", r.deny, false, true},
	} {

		for _, value := range r.policyValues[rule.flag] {
			if matches(r.Path, value, rule.exact) == rule.deny {
				return errors.New("command outside the allowed set")
			}
		}
		key := "YHMCLI_" + strings.ToUpper(strings.ReplaceAll(rule.flag, "-", "_"))
		env, ok := os.LookupEnv(key)
		if (ok && matches(r.Path, env, rule.exact) == rule.deny) ||
			(r.Set[rule.flag] && matches(r.Path, rule.value, rule.exact) == rule.deny) {
			return errors.New("command outside the allowed set")
		}
	}
	return nil
}

func validate(o *model.Options) error {
	usesDefaultFolder := (o.Path == "mail.search" || o.Path == "mail.thread" && o.ID == "") && o.Scope == "" && len(o.Folders) == 0
	if (o.Path == "mail.list" || o.Path == "mail.delta" || usesDefaultFolder) && strings.TrimSpace(o.Folder) == "" {
		return errors.New("supply a non-empty --folder")
	}
	if o.Path == "mail.search" || o.Path == "mail.thread" {
		if len(o.Folders) > 32 {
			return errors.New("use at most 32 explicit folders")
		}
		if len(o.Folders) > 0 {
			o.Folder = o.Folders[0]
		}
		if slices.ContainsFunc(o.Folders, func(s string) bool { return strings.TrimSpace(s) == "" }) {
			return errors.New("supply non-empty folders")
		}
		if o.Scope != "" && o.Scope != "conversation" || o.Set["scope"] && o.Scope == "" {
			return errors.New("use --scope conversation")
		}
		if o.Scope != "" && o.Set["folder"] {
			return errors.New("choose --scope or explicit --folder")
		}
		if o.ScanLimit < 1 || o.ScanLimit > 10000 {
			return errors.New("use --scan-limit of 1–10000")
		}
		if o.Set["participant"] && strings.TrimSpace(o.Participant) == "" {
			return errors.New("supply a non-empty --participant filter")
		}
		if len(o.CC) > 1 || o.Set["cc"] && (len(o.CC) == 0 || strings.TrimSpace(o.CC[0]) == "") {
			return errors.New("supply one non-empty --cc filter")
		}
		if o.Path == "mail.thread" {
			if (o.ID == "") == (o.Conversation == "") {
				return errors.New("supply either --id or a conversation ID")
			}
			if o.Set["id"] && o.ID == "" {
				return errors.New("supply a non-empty --id")
			}
			for flag, value := range map[string]string{"after": o.After, "before": o.Before} {
				if o.Set[flag] && value == "" {
					return errors.New("supply non-empty dates")
				}
			}
		}
		if discovery.Enabled(o) {
			if o.Set["cursor"] {
				return errors.New("--cursor is unavailable for bounded discovery")
			}
			if o.Path == "mail.thread" && o.Set["body-format"] {
				return errors.New("bounded threads return metadata; use mail get for bodies")
			}
		}
	}

	if o.Backend != "imap" && o.Backend != "apple-mail" {
		return errors.New("choose imap or apple-mail for --backend")
	}
	if o.JSON && o.Plain {
		return errors.New("choose --plain or --json")
	}
	if o.Timeout < 1 || o.Timeout > 600 || o.Top < 0 || o.Top > 10000 || (o.Set["top"] && o.Top == 0) {
		return errors.New("use a timeout of 1–600 seconds and --top of 1–10000")
	}
	if !slices.Contains([]string{"full", "text", "html", "eml"}, o.Format) || !slices.Contains([]string{"", "text", "html"}, o.BodyFormat) {
		return errors.New("check --format or --body-format in the command help")
	}
	if !slices.Contains([]string{"", "archive", "deleteditems", "inbox", "junkemail", "sent", "drafts"}, o.WellKnown) {
		return errors.New("unknown --well-known folder")
	}
	if o.Order != "newest" && o.Order != "oldest" {
		return errors.New("use --order newest or oldest")
	}
	for _, v := range []string{o.After, o.Before} {
		if v != "" {
			if _, err := time.Parse("2006-01-02", v); err != nil {
				return errors.New("use a real date in YYYY-MM-DD format")
			}
		}
	}
	if o.Draft && o.Review {
		return errors.New("choose either --review or --draft")
	}
	if o.DryRun && o.Review {
		return errors.New("use --dry-run and --review separately")
	}
	switch o.Path {
	case "mail.send", "mail.reply", "mail.forward", "mail.drafts.create", "mail.drafts.update":
		for _, values := range [][]string{o.To, o.CC, o.BCC} {
			if len(values) == 0 || (o.Path == "mail.drafts.update" && len(values) == 1 && values[0] == "") {
				continue
			}
			if _, err := message.ValidateRecipients(values); err != nil {
				return err
			}
		}
	}

	switch o.Path {
	case "mail.batch":
		var ids []string
		for _, v := range o.IDs {
			ids = append(ids, strings.Split(v, ",")...)
		}
		if len(ids) == 0 || len(ids) > 20 || slices.Contains(ids, "") {
			return errors.New("supply 1 to 20 message IDs with --id")
		}
		o.IDs = ids
	case "mail.get":
		if o.Set["out"] && strings.TrimSpace(o.Out) == "" {
			return errors.New("supply a non-empty output path")
		}
		if o.Out != "" && o.Format != "eml" {
			return errors.New("--out requires --format eml")
		}
		if o.Format == "eml" && o.Out == "" && (o.JSON || o.Plain || o.WrapUntrusted || o.Select != "") {
			return errors.New("use --out to keep EML bytes separate from formatted output")
		}
	case "mail.mark":
		if o.Read == o.Unread {
			return errors.New("choose exactly one of --read and --unread")
		}
	case "mail.flag":
		if o.Status == "" {
			o.Status = "flagged"
		}
		if o.Status != "flagged" && o.Status != "notFlagged" {
			return errors.New("use flagged or notFlagged")
		}
	case "mail.send", "mail.forward":
		if len(o.To) == 0 || slices.ContainsFunc(o.To, func(v string) bool { return strings.TrimSpace(v) == "" }) || (o.Path == "mail.send" && !o.Set["subject"]) {
			return errors.New("a recipient is required. Include --subject for a new message")
		}
	case "mail.drafts.update":
		if !o.Set["to"] && !o.Set["cc"] && !o.Set["bcc"] && !o.Set["subject"] && !o.Set["body"] && !o.Set["attach"] {
			return errors.New("specify at least one field to update")
		}
	case "mail.reply":
		if !o.Set["body"] {
			return errors.New("a reply needs --body")
		}
	case "mail.attachments":
		if o.Set["attachment-id"] && o.AttachmentID == "" {
			return errors.New("supply a non-empty attachment ID")
		}
		if o.Out == "" {
			o.Out = "."
		}
	case "mail.folders.create", "mail.folders.rename":
		if strings.TrimSpace(o.Name) == "" {
			return errors.New("provide a folder name with --name")
		}
	case "mail.list", "mail.search", "mail.drafts.list":
		for flag, value := range map[string]string{"from": o.Sender, "subject": o.Subject, "after": o.After, "before": o.Before, "cursor": o.Cursor} {
			if o.Set[flag] && strings.TrimSpace(value) == "" {
				return fmt.Errorf("supply a non-empty --%s filter", flag)
			}
		}
		if o.Set["to"] && (len(o.To) == 0 || slices.ContainsFunc(o.To, func(v string) bool { return strings.TrimSpace(v) == "" })) {
			return errors.New("supply a non-empty --to filter")
		}
		if len(o.To) > 1 {
			return errors.New("use one --to filter per listing")
		}
	}
	return nil
}

type effects struct{ change, send, file bool }

func effectsOf(o *model.Options) effects {
	if o.Review {
		return effects{}
	}
	switch o.Path {
	case "mail.send", "mail.drafts.send":
		return effects{change: true, send: true}
	case "mail.reply", "mail.forward":
		return effects{change: true, send: !o.Draft}
	case "auth.setup", "auth.login", "auth.logout", "mail.mark", "mail.flag", "mail.move", "mail.delete", "mail.folders.create", "mail.folders.rename", "mail.drafts.create", "mail.drafts.update", "mail.drafts.attach", "mail.drafts.delete":
		return effects{change: true}
	case "mail.get":
		return effects{file: o.Out != ""}
	case "mail.attachments":
		return effects{file: o.Save || o.AttachmentID != ""}
	}
	return effects{}
}

func (e effects) check(o *model.Options) error {
	if o.NoWrite && (e.change || e.file) {
		return errors.New("blocked by --no-write")
	}
	if o.NoSend && e.send {
		return errors.New("blocked by --no-send")
	}
	return nil
}
