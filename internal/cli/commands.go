// Package cli owns command parsing, policy checks, confirmation and output.
package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sghanna/yhmcli/internal/model"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const Version = "1.0.0-beta.3+mac-setup"

type request struct {
	model.Options
	allow, deny  string
	policyValues map[string][]string
	commandNames map[string]bool
}

func commandTree(r *request, invoke func() error) *cobra.Command {
	root := &cobra.Command{
		Use: "yhmcli", Short: "Yahoo Mail in your Mac terminal",
		Long: "Yahoo Mail in your Mac terminal  ·  ❄️  Beta under active testing\n\n" +
			"Welcome! Try a draft preview before you connect an account.\n" +
			"Already use Yahoo in Apple Mail? Choose --backend apple-mail for read-only access.\n" +
			"Direct Yahoo access uses an app password. See https://github.com/sghanna/yhmcli",
		Example: "  yhmcli mail drafts create --to friend@example.org --subject 'First snow' --dry-run\n" +
			"  yhmcli --backend apple-mail --account you@yahoo.com mail list --unread --top 5\n" +
			"  yhmcli mail search --help",
		Version: Version, SilenceUsage: true, SilenceErrors: true, DisableSuggestions: true,
	}
	showGroup := func(c *cobra.Command, _ []string) error { return c.Help() }
	root.Args, root.RunE = cobra.NoArgs, showGroup
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetVersionTemplate("yhmcli {{.Version}}\n")
	g := root.PersistentFlags()
	g.StringVar(&r.Backend, "backend", envDefault("BACKEND", "imap"), "Use imap or apple-mail (read-only)")
	g.StringVar(&r.Account, "account", "", "Yahoo email address")
	g.BoolVar(&r.JSON, "json", false, "Output JSON")
	g.BoolVar(&r.Plain, "plain", false, "Output plain tab-separated rows")
	g.BoolVar(&r.Concise, "concise", false, "Omit bodies and previews")
	g.BoolVar(&r.ResultsOnly, "results-only", false, "Return JSON rows without paging metadata")
	g.StringVar(&r.Select, "select", os.Getenv("YHMCLI_SELECT"), "Return fields by name, separated with commas")
	g.IntVar(&r.Timeout, "timeout", 60, "IMAP/SMTP inactivity or total Apple Mail call in seconds (1–600)")
	g.Var(&stickyBool{target: &r.DryRun}, "dry-run", "Preview options offline with no changes or sends")
	g.Lookup("dry-run").NoOptDefVal = "true"
	g.BoolVar(&r.Force, "force", false, "Confirm without a prompt. Review the operation first")
	g.Var(&stickyBool{target: &r.NoWrite}, "no-write", "Prevent changes, sending and file downloads")
	g.Lookup("no-write").NoOptDefVal = "true"
	g.Var(&stickyBool{target: &r.NoSend}, "no-send", "Block sending while allowing drafts")
	g.Lookup("no-send").NoOptDefVal = "true"
	g.BoolVar(&r.NoInput, "no-input", false, "Never prompt in the terminal")
	g.BoolVar(&r.WrapUntrusted, "wrap-untrusted", false, "Mark external text and stderr warnings as untrusted")
	g.Var(&policyValue{target: &r.EnableCommandsExact, request: r, name: "enable-commands-exact"}, "enable-commands-exact", "Allow only specific commands, e.g. mail.list,mail.get")
	g.Var(&policyValue{target: &r.allow, request: r, name: "enable-commands"}, "enable-commands", "Allow command groups or commands, separated with commas")
	g.Var(&policyValue{target: &r.deny, request: r, name: "disable-commands"}, "disable-commands", "Block command groups or commands, separated with commas")

	group := func(parent *cobra.Command, name, desc string) *cobra.Command {
		c := &cobra.Command{Use: name, Short: desc}
		c.Args, c.RunE = cobra.NoArgs, showGroup
		parent.AddCommand(c)
		return c
	}
	leaf := func(parent *cobra.Command, use, desc string) *cobra.Command {
		c := group(parent, use, desc)
		args := strings.Fields(use)[1:]
		c.Args = func(cmd *cobra.Command, values []string) error {
			optional := len(args) > 0 && strings.HasPrefix(args[len(args)-1], "[")
			min := len(args)
			if optional {
				min--
			}
			if len(values) < min || len(values) > len(args) {
				return fmt.Errorf("check the arguments for %s", cmd.UseLine())
			}
			for i, v := range values {
				if v == "" {
					return errors.New("empty argument")
				}
				switch strings.Trim(args[i], "[]") {
				case "ID":
					r.ID = v
				case "QUERY":
					r.Query = v
				case "CONVERSATION":
					r.Conversation = v
				case "STATUS":
					r.Status = v
				case "FILE":
					r.File = v
				case "DESTINATION":
					r.Destination = v
				}
			}
			return nil
		}
		c.RunE = func(cmd *cobra.Command, _ []string) error {
			r.Path = strings.ReplaceAll(strings.TrimPrefix(cmd.CommandPath(), "yhmcli "), " ", ".")
			r.Set = map[string]bool{}
			cmd.Flags().Visit(func(f *pflag.Flag) { r.Set[f.Name] = true })
			return invoke()
		}
		return c
	}
	leaf(root, "version", "Show the installed version")
	leaf(root, "doctor", "Check Yahoo's TLS and mail capabilities without signing in")
	leaf(root, "whoami", "Show the selected account")
	auth := group(root, "auth", "Connect, check or disconnect accounts")
	leaf(auth, "setup", "Connect Yahoo in a guided Mac window and save the app password in Keychain")
	leaf(auth, "login", "Verify a Yahoo app password and save it in macOS Keychain")
	leaf(auth, "list", "List locally registered accounts or check the selected Mail account")
	leaf(auth, "status", "Check account configuration").Flags().BoolVar(&r.Check, "check", false, "Also verify direct sign-in or the selected Mail configuration")
	leaf(auth, "logout", "Remove a local credential. Revoke the password separately at Yahoo")
	mail := group(root, "mail", "Read, search, organize, draft and send messages")
	folders := group(mail, "folders", "List, create or rename folders")
	drafts := group(mail, "drafts", "Work with messages in Drafts")

	folder := func(c *cobra.Command) {
		c.Flags().StringVarP(&r.Folder, "folder", "f", "INBOX", "Folder name or path")
	}
	top := func(c *cobra.Command, n int) {
		// Each command owns a distinct default.
		c.Flags().IntP("top", "n", n, "Maximum messages per page")
		c.PreRun = func(cmd *cobra.Command, _ []string) { r.Top, _ = cmd.Flags().GetInt("top") }
	}
	listing := func(c *cobra.Command) {
		top(c, 25)
		f := c.Flags()
		f.BoolVarP(&r.Unread, "unread", "u", false, "Only unread messages")
		f.BoolVar(&r.Flagged, "flagged", false, "Only starred messages")
		f.StringVar(&r.Sender, "from", "", "Filter by sender")
		f.StringArrayVar(&r.To, "to", nil, "Filter by recipient")
		f.StringVar(&r.Subject, "subject", "", "Filter by subject")
		f.StringVar(&r.After, "after", "", "Received on or after YYYY-MM-DD")
		f.StringVar(&r.Before, "before", "", "Received before YYYY-MM-DD")
		f.StringVar(&r.Order, "order", "newest", "Sort newest or oldest first")
		f.StringVar(&r.Cursor, "cursor", "", "Continue after the last ID from the preceding page")
	}
	list := leaf(mail, "list", "List inbox messages, newest first")
	search := leaf(mail, "search [QUERY]", "Find text in messages. Narrow slow searches with --from or --after")
	folder(list)
	listing(list)
	discoveryFlags(search, r)
	listing(search)
	search.Flags().StringArrayVar(&r.CC, "cc", nil, "Filter by one copy recipient")
	search.Flags().StringVar(&r.Participant, "participant", "", "Filter sender, to or cc")
	search.Flags().BoolVar(&r.HasAttachment, "has-attachment", false, "Only messages with attachments")
	listing(leaf(drafts, "list", "List saved drafts"))
	get := leaf(mail, "get ID", "Read a message without marking it read")
	get.Flags().StringVar(&r.Format, "format", "full", "full, text, html or eml")
	get.Flags().StringVar(&r.Out, "out", "", "New file for --format eml")
	batch := leaf(mail, "batch", "Read up to 20 messages in the same account")
	batch.Flags().StringArrayVar(&r.IDs, "id", nil, "Message ID. Repeat or separate with commas")
	thread := leaf(mail, "thread [CONVERSATION]", "Find related messages by conversation ID or --id across selected folders")
	discoveryFlags(thread, r)
	thread.Flags().StringVar(&r.ID, "id", "", "Seed message ID")
	thread.Flags().StringVar(&r.After, "after", "", "Received on or after YYYY-MM-DD")
	thread.Flags().StringVar(&r.Before, "before", "", "Received before YYYY-MM-DD")
	top(thread, 50)
	thread.Flags().BoolVar(&r.Complete, "complete", false, "Remove the thread result cap, keeping any scan limit")
	for _, c := range []*cobra.Command{thread, batch} {
		c.Flags().StringVar(&r.BodyFormat, "body-format", "", "Include a text or html body")
	}
	delta := leaf(mail, "delta", "Report new, changed and removed message IDs")
	folder(delta)
	top(delta, 1000)
	delta.Flags().StringVar(&r.Token, "token", "", "Previous delta token or - for stdin")
	att := leaf(mail, "attachments ID", "List attachments or save selected files without overwriting")
	att.Flags().BoolVar(&r.Save, "save", false, "Save all attachments")
	att.Flags().StringVar(&r.Out, "out", "", "Download directory (default current directory)")
	att.Flags().StringVar(&r.AttachmentID, "attachment-id", "", "Save one attachment by ID")
	mark := leaf(mail, "mark ID", "Change read status")
	mark.Flags().BoolVar(&r.Read, "read", false, "Mark read")
	mark.Flags().BoolVar(&r.Unread, "unread", false, "Mark unread")
	leaf(mail, "flag ID [STATUS]", "Star a message (flagged) or remove its star (notFlagged)")
	leaf(mail, "move ID DESTINATION", "Move a message to another folder")
	leaf(mail, "delete ID", "Move a message to Trash")
	leaf(folders, "list", "List folder names and special-use roles").Flags().StringVar(&r.WellKnown, "well-known", "", "inbox, archive, drafts, sent, junkemail or deleteditems")
	for _, c := range []*cobra.Command{leaf(folders, "create", "Create a folder"), leaf(folders, "rename ID", "Rename a user folder")} {
		c.Flags().StringVarP(&r.Name, "name", "n", "", "New folder name")
	}
	review := func(c *cobra.Command) {
		c.Flags().BoolVar(&r.Review, "review", false, "Resolve recipients and inspect the message without submitting it")
	}
	review(leaf(drafts, "send ID", "Review or send a saved draft"))
	leaf(drafts, "delete ID", "Move a draft to Trash")
	leaf(drafts, "attach ID FILE", "Attach a file to a draft")
	for _, c := range []*cobra.Command{
		leaf(mail, "send", "Compose and send a new message"),
		leaf(mail, "reply ID", "Reply to a message or save a reply draft"),
		leaf(mail, "forward ID", "Forward a message as an EML attachment"),
		leaf(drafts, "create", "Save a new draft"),
		leaf(drafts, "update ID", "Replace draft fields and move the previous version to Trash"),
	} {
		f := c.Flags()
		switch c.Name() {
		case "reply", "forward":
			f.BoolVar(&r.Draft, "draft", false, "Save a draft instead of sending")
			review(c)
		case "send":
			review(c)
			fallthrough
		default:
			f.StringVarP(&r.Subject, "subject", "s", "", "Message subject")
		}
		if c.Name() == "reply" {
			f.BoolVarP(&r.ReplyAll, "reply-all", "a", false, "Include other recipients")
		} else {
			f.StringArrayVarP(&r.To, "to", "t", nil, "Recipient address (repeatable)")
		}
		f.StringArrayVar(&r.CC, "cc", nil, "Copy recipient (repeatable)")
		f.StringArrayVar(&r.BCC, "bcc", nil, "Blind-copy recipient (repeatable)")
		f.BoolVar(&r.HTML, "html", false, "Use HTML for the message body")
		f.StringArrayVar(&r.Attach, "attach", nil, "Attachment path (repeatable)")
		if c.Name() == "forward" {
			f.StringVarP(&r.Comment, "comment", "c", "", "Note above the forwarded message")
		} else {
			f.StringVarP(&r.Body, "body", "b", "", "Message text or - for stdin (up to 25 MiB)")
		}
	}
	r.commandNames = map[string]bool{}
	var collect func(*cobra.Command)
	collect = func(parent *cobra.Command) {
		for _, child := range parent.Commands() {
			path := strings.ReplaceAll(strings.TrimPrefix(child.CommandPath(), "yhmcli "), " ", ".")
			r.commandNames[path] = true
			collect(child)
		}
	}
	collect(root)
	return root
}

// Each supplied policy restriction remains binding, regardless of flag order.
type policyValue struct {
	target  *string
	request *request
	name    string
}

func (v *policyValue) String() string { return *v.target }
func (v *policyValue) Type() string   { return "string" }
func (v *policyValue) Set(s string) error {
	*v.target = s
	if v.request.policyValues == nil {
		v.request.policyValues = map[string][]string{}
	}
	v.request.policyValues[v.name] = append(v.request.policyValues[v.name], s)
	return nil
}
func discoveryFlags(c *cobra.Command, r *request) {
	c.Flags().StringArrayVarP(&r.Folders, "folder", "f", nil, "Folder name or path (repeatable)")
	c.Flags().StringVar(&r.Scope, "scope", "", "conversation: Inbox, Sent and Archive in this account")
	c.Flags().IntVar(&r.ScanLimit, "scan-limit", 250, "Maximum candidates per folder (1–10000)")
	c.Flags().Var(&stickyBool{target: &r.NoBody}, "no-body", "Use metadata only. Match query against sender or subject.")
	c.Flags().Lookup("no-body").NoOptDefVal = "true"
}

// A restriction cannot be undone by a later duplicate flag.
type stickyBool struct{ target *bool }

func (v *stickyBool) String() string { return strconv.FormatBool(*v.target) }
func (v *stickyBool) Type() string   { return "bool" }
func (v *stickyBool) Set(s string) error {
	b, err := strconv.ParseBool(s)
	if err == nil {
		*v.target = *v.target || b
	}
	return err
}
