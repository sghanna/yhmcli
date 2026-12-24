package mailbox

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
)

func Run(o *model.Options, secret string) (model.Row, error) {
	b, e := connect(o.Account, secret, o.Timeout)
	if e != nil {
		return nil, e
	}
	defer b.c.close()
	return b.run(o, secret)
}
func (b *box) run(o *model.Options, secret string) (model.Row, error) {
	switch o.Path {
	case "mail.list", "mail.search", "mail.thread", "mail.drafts.list", "mail.delta":
		return b.listing(o)
	case "mail.batch":
		return b.batch(o)
	case "mail.folders.list", "mail.folders.create", "mail.folders.rename":
		return b.folderCommand(o)
	case "mail.drafts.create":
		raw, e := message.Compose(o, nil)
		if e != nil {
			return nil, e
		}
		target, e := b.special("drafts")
		if e != nil {
			return nil, e
		}
		return b.appendDraft(target, raw)
	}
	draft := strings.HasPrefix(o.Path, "mail.drafts.")
	write := draft || o.Path == "mail.mark" || o.Path == "mail.flag" || o.Path == "mail.delete" || o.Path == "mail.move"
	uid, e := b.selectID(o.ID, write && !o.Review)
	if e != nil {
		return nil, e
	}
	it, e := b.one(uid, !write || (draft && o.Path != "mail.drafts.delete"))
	if e != nil {
		return nil, e
	}
	switch o.Path {
	case "mail.get":
		if o.Format == "eml" {
			if o.Out == "" {
				return model.Row{"_raw": it.raw}, nil
			}
			return message.Export(o, it.raw)
		}
		format := o.Format
		if format == "" {
			format = "full"
		}
		return b.details(it, format), nil
	case "mail.attachments":
		return message.Downloads(o, it.raw)
	case "mail.drafts.update", "mail.drafts.attach", "mail.drafts.send", "mail.drafts.delete":
		return b.draftCommand(o, secret, uid, it)
	case "mail.reply", "mail.forward":
		raw, e := message.Compose(o, it.raw)
		if e != nil {
			return nil, e
		}
		if o.Draft {
			target, e := b.special("drafts")
			if e != nil {
				return nil, e
			}
			return b.appendDraft(target, raw)
		}
		return message.Deliver(o, secret, raw)
	case "mail.mark":
		return b.store(uid, `\Seen`, o.Read)
	case "mail.flag":
		return b.store(uid, `\Flagged`, o.Status == "flagged")
	case "mail.move":
		return b.move(uid, o.Destination)
	case "mail.delete":
		target, e := b.special("trash")
		if e != nil {
			return nil, e
		}
		return b.move(uid, target)
	}
	return nil, errors.New("Unknown operation.")
}
func (b *box) listing(o *model.Options) (model.Row, error) {
	if discovery.Enabled(o) {
		return b.discover(o)
	}
	folder := o.Folder
	if folder == "" || strings.EqualFold(folder, "INBOX") {
		folder = "INBOX"
	}
	drafts := o.Path == "mail.drafts.list"
	var e error
	if drafts {
		folder, e = b.special("drafts")
		if e != nil {
			return nil, e
		}
	}
	var validity, cursor uint32
	if o.Cursor != "" {
		var previous string
		previous, validity, cursor, e = decodeID(b.account, o.Cursor)
		if e != nil {
			return nil, e
		}
		if previous != folder && !(folder == "INBOX" && strings.EqualFold(previous, "INBOX")) {
			return nil, errors.New("Cursor belongs to a different folder.")
		}
	}
	if e = b.selectFolder(folder, validity, false); e != nil {
		return nil, e
	}
	if o.Path == "mail.delta" {
		return b.delta(o.Token, o.Top)
	}
	thread := o.Path == "mail.thread"
	var terms []string
	top := o.Top
	oldest := o.Order == "oldest"
	if thread {
		for _, r := range o.Conversation {
			if r > 127 {
				return nil, errors.New("Thread search requires an ASCII conversation ID.")
			}
		}
		q, e := quote(o.Conversation)
		if e != nil {
			return nil, e
		}
		terms = []string{"UNDELETED", "OR", "HEADER", "Message-ID", q, "OR", "HEADER", "References", q, "HEADER", "In-Reply-To", q}
		oldest = true
		if o.Complete {
			top = 0
		}
	} else {
		terms, e = searchTerms(o)
		if e != nil {
			return nil, e
		}
		if drafts {
			terms = append(terms, "DRAFT")
		}
	}
	uids, e := b.search(terms, top, oldest, cursor)
	if e != nil {
		return nil, e
	}
	items, e := b.fetch(uids, thread)
	if e != nil {
		return nil, e
	}
	rows := []model.Row{}
	for _, u := range uids {
		if it, ok := items[u]; ok && !it.flags[`\deleted`] {
			format := "headers"
			if thread {
				format = o.BodyFormat
				if format == "" {
					format = "full"
				}
			}
			rows = append(rows, b.details(it, format))
		}
	}
	result := model.Row{"results": rows}
	warnings := []string{}
	if len(rows) != len(uids) {
		warnings = append(warnings, "Some matching messages were unavailable during retrieval.")
	}
	if !b.uidOnly {
		warnings = append(warnings, "Yahoo UIDONLY unavailable. Older mail may be hidden.")
	}
	if thread && !o.Complete && len(uids) == o.Top {
		warnings = append(warnings, "Thread may be incomplete. Increase --top or use --complete.")
	}
	if len(warnings) > 0 {
		result["warning"] = strings.Join(warnings, " ")
	}
	if !thread && len(uids) > 0 && len(uids) == o.Top {
		result["nextCursor"] = b.identifier(uids[len(uids)-1])
	}
	return result, nil
}
func (b *box) batch(o *model.Options) (model.Row, error) {
	ids := []string{}
	for _, token := range o.IDs {
		ids = append(ids, strings.Split(token, ",")...)
	}
	if len(ids) < 1 || len(ids) > 20 {
		return nil, errors.New("Supply 1 to 20 message IDs.")
	}
	type group struct {
		folder   string
		validity uint32
		uids     []uint32
	}
	groups := []group{}
	for _, token := range ids {
		folder, v, u, e := decodeID(b.account, token)
		if e != nil {
			return nil, e
		}
		found := -1
		for i, g := range groups {
			if g.folder == folder && g.validity == v {
				found = i
				break
			}
		}
		if found < 0 {
			groups = append(groups, group{folder, v, []uint32{u}})
		} else {
			groups[found].uids = append(groups[found].uids, u)
		}
	}
	found := map[string]model.Row{}
	for _, g := range groups {
		if e := b.selectFolder(g.folder, g.validity, false); e != nil {
			return nil, e
		}
		items, e := b.fetch(g.uids, true)
		if e != nil {
			return nil, e
		}
		for uid, it := range items {
			if !it.flags[`\deleted`] {
				format := o.BodyFormat
				if format == "" {
					format = "full"
				}
				found[b.identifier(uid)] = b.details(it, format)
			}
		}
	}
	rows := []model.Row{}
	for _, id := range ids {
		row, ok := found[id]
		if !ok {
			row = model.Row{"id": id, "unavailable": true}
		}
		rows = append(rows, row)
	}
	return model.Row{"results": rows}, nil
}
func (b *box) folderCommand(o *model.Options) (model.Row, error) {
	if o.Path == "mail.folders.list" {
		if o.WellKnown != "" {
			role := o.WellKnown
			if role == "deleteditems" {
				role = "trash"
			}
			if role == "junkemail" {
				role = "junk"
			}
			name, e := b.special(role)
			if e != nil {
				return nil, e
			}
			return model.Row{"results": []model.Row{{"id": name, "displayName": name}}}, nil
		}
		rows, skipped, e := b.listFolders()
		if e != nil {
			return nil, e
		}
		result := model.Row{"results": rows}
		if skipped == 1 {
			result["warning"] = "Skipped one folder because its name could not be decoded."
		} else if skipped > 1 {
			result["warning"] = fmt.Sprintf("Skipped %d folders because their names could not be decoded.", skipped)
		}
		return result, nil
	}
	target, e := mailboxArg(o.Name)
	if e != nil {
		return nil, e
	}
	if o.Path == "mail.folders.create" {
		_, e = b.c.command("folder creation", "CREATE "+target, nil)
	} else {
		rows, e := b.folders()
		if e != nil {
			return nil, e
		}
		protected := map[string]bool{"inbox": true, "archive": true, "trash": true, "draft": true, "drafts": true, "sent": true, "spam": true, "bulk mail": true}
		system := map[string]bool{`\inbox`: true, `\sent`: true, `\trash`: true, `\drafts`: true, `\archive`: true, `\junk`: true, `\all`: true}
		allowed := false
		for _, row := range rows {
			if row["id"] == o.ID {
				allowed = !protected[strings.ToLower(o.ID)]
				for _, flag := range row["flags"].([]string) {
					if system[strings.ToLower(flag)] {
						allowed = false
					}
				}
			}
		}
		if !allowed {
			return nil, errors.New("Choose an existing user folder.")
		}
		source, e := mailboxArg(o.ID)
		if e != nil {
			return nil, e
		}
		if _, e = b.c.command("folder rename", "RENAME "+source+" "+target, nil); e != nil {
			return nil, e
		}
	}
	if e != nil {
		return nil, e
	}
	return model.Row{"id": o.Name, "displayName": o.Name}, nil
}
func (b *box) draftCommand(o *model.Options, secret string, uid uint32, it item) (model.Row, error) {
	folder, e := b.special("drafts")
	if e != nil {
		return nil, e
	}
	if folder != b.folder || !it.flags[`\draft`] {
		return nil, errors.New("Choose a message flagged as a draft in Yahoo Drafts.")
	}
	// Review validates the draft but does not need any cleanup destination or capability.
	if o.Path == "mail.drafts.send" && o.Review {
		raw, err := message.Compose(o, it.raw)
		if err != nil {
			return nil, err
		}
		return message.Deliver(o, secret, raw)
	}
	trash, e := b.special("trash")
	if e != nil {
		return nil, e
	}
	if o.Path == "mail.drafts.delete" {
		return b.move(uid, trash)
	}
	if !b.caps["MOVE"] || trash == b.folder {
		return nil, errors.New("Cannot safely retire the old draft.")
	}
	raw, e := message.Compose(o, it.raw)
	if e != nil {
		return nil, e
	}
	var result model.Row
	if o.Path == "mail.drafts.send" {
		result, e = message.Deliver(o, secret, raw)
		if e != nil {
			return nil, e
		}
	} else {
		result, e = b.appendDraft(b.folder, raw)
		if e != nil {
			return nil, e
		}
	}
	if _, e = b.move(uid, trash); e != nil {
		result["warning"] = "Action succeeded. Old draft cleanup uncertain. Do not repeat the action."
	}
	return result, nil
}
