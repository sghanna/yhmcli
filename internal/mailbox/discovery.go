package mailbox

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/model"
)

func (b *box) discover(o *model.Options) (model.Row, error) {
	var seedFolder string
	var seedValidity, seedUID uint32
	var err error
	if o.NoBody || o.Path == "mail.thread" {
		for _, r := range o.Query {
			if r > 127 {
				return nil, errors.New("Metadata query currently requires ASCII; use sender or subject for Unicode.")
			}
		}
	}
	var seedSelectionError error
	if o.ID != "" {
		seedFolder, seedValidity, seedUID, err = decodeID(b.account, o.ID)
		if err != nil {
			return nil, err
		}
	}
	resolve := func(role string) (string, error) {
		name, err := b.special(role)
		if b.c.broken {
			return "", discovery.Failure("transport")
		}
		if err != nil {
			return "", discovery.Failure("ambiguous-folder")
		}
		return name, nil
	}
	result, runErr := discovery.Run(o, seedFolder, resolve, func(folder string) (out discovery.Batch, scanErr error) {
		defer func() {
			if scanErr != nil && b.c.broken {
				scanErr = discovery.Failure("transport")
			}
		}()
		batch := discovery.Batch{Rows: []model.Row{}}
		same := folder == seedFolder || strings.EqualFold(folder, "INBOX") && strings.EqualFold(seedFolder, "INBOX")
		validity := uint32(0)
		if same {
			validity = seedValidity
		}
		if err := b.selectFolder(folder, validity, false); err != nil {
			if same {
				seedSelectionError = err
			}
			return batch, err
		}
		opts := *o
		// A bounded thread always matches metadata only.
		metadataQuery := o.NoBody || o.Path == "mail.thread"
		if metadataQuery {
			opts.Query = ""
		}
		terms, err := searchTerms(&opts)
		if err != nil {
			return batch, err
		}
		if metadataQuery && o.Query != "" {
			q, e := quote(o.Query)
			if e != nil {
				return batch, e
			}
			terms = append(terms, "OR", "FROM", q, "SUBJECT", q)
		}
		cap := o.ScanLimit
		if cap == 0 {
			cap = 250
		}
		if cap < 1 || cap > 10000 {
			return batch, errors.New("Scan limit must be 1 to 10000.")
		}
		ids, err := b.search(terms, cap+1, false, 0)
		if err != nil {
			return batch, err
		}
		batch.Truncated = len(ids) > cap
		if len(ids) > cap {
			ids = ids[:cap]
		}
		if same && seedUID != 0 {
			found := false
			for _, id := range ids {
				if id == seedUID {
					found = true
				}
			}
			if !found {
				if len(ids) == cap {
					ids = ids[:cap-1]
					batch.Truncated = true
				}
				ids = append(ids, seedUID)
			}
		}
		batch.Scanned = len(ids)
		items, err := b.fetch(ids, false)
		if err != nil {
			return batch, err
		}
		var attachments map[uint32]bool
		if o.HasAttachment {
			attachments, err = b.attachmentMetadata(ids)
			if err != nil {
				return batch, err
			}
		}
		skipped := false
		for _, id := range ids {
			it, ok := items[id]
			if !ok || it.flags[`\deleted`] {
				skipped = true
				continue
			}
			headers := discovery.Headers(it.raw)
			if headers == nil {
				skipped = true
				continue
			}
			row := b.details(it, "headers")
			for k, v := range headers {
				switch k {
				case "id", "receivedDateTime", "from", "subject", "isRead", "flag", "parentFolderId":
				default:
					row[k] = v
				}
			}
			if o.HasAttachment {
				v, ok := attachments[id]
				if !ok {
					skipped = true
					continue
				}
				row["hasAttachments"] = v
			}
			// Preserve the exact opaque seed even when INBOX casing differs.
			if same && id == seedUID {
				row["id"] = o.ID
			}
			batch.Rows = append(batch.Rows, row)
		}
		warnings := []string{}
		if skipped {
			warnings = append(warnings, "Some matching messages or metadata were unavailable or malformed.")
		}
		if !b.uidOnly {
			warnings = append(warnings, "Yahoo UIDONLY unavailable. Older mail may be hidden.")
		}
		batch.Warning = strings.Join(warnings, " ")
		return batch, nil
	})
	if seedSelectionError != nil {
		return nil, seedSelectionError
	}
	return result, runErr
}

// Parse IMAP nested values, including literals, without searching inside strings.
type imapValues struct {
	text         string
	pos, literal int
	literals     [][]byte
}

func (p *imapValues) value(depth int) (any, error) {
	if depth > 100 {
		return nil, errors.New("IMAP structure nesting exceeds limit.")
	}
	for p.pos < len(p.text) && p.text[p.pos] == ' ' {
		p.pos++
	}
	if p.pos >= len(p.text) {
		return nil, errors.New("Missing IMAP value.")
	}
	start := p.pos
	p.pos++
	switch p.text[start] {
	case '(':
		values := []any{}
		for {
			for p.pos < len(p.text) && p.text[p.pos] == ' ' {
				p.pos++
			}
			if p.pos >= len(p.text) {
				return nil, errors.New("Unclosed IMAP list.")
			}
			if p.text[p.pos] == ')' {
				p.pos++
				return values, nil
			}
			v, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			values = append(values, v)
		}
	case '"':
		for p.pos < len(p.text) {
			c := p.text[p.pos]
			p.pos++
			if c == '\\' {
				p.pos++
				continue
			}
			if c == '"' {
				return unquote(p.text[start:p.pos])
			}
		}
		return nil, errors.New("Unclosed IMAP string.")
	case '{':
		for p.pos < len(p.text) && p.text[p.pos] != '}' {
			p.pos++
		}
		if p.pos == len(p.text) || p.literal >= len(p.literals) {
			return nil, errors.New("Invalid IMAP literal.")
		}
		p.pos++
		v := string(p.literals[p.literal])
		p.literal++
		return v, nil
	default:
		for p.pos < len(p.text) && p.text[p.pos] != ' ' && p.text[p.pos] != ')' {
			p.pos++
		}
		v := p.text[start:p.pos]
		if strings.EqualFold(v, "NIL") {
			return nil, nil
		}
		return v, nil
	}
}
func validBodyParams(v any) bool {
	if v == nil {
		return true
	}
	a, ok := v.([]any)
	if !ok || len(a)%2 != 0 {
		return false
	}
	for _, v := range a {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	return true
}
func validDisposition(v any) bool {
	if v == nil {
		return true
	}
	a, ok := v.([]any)
	if !ok || len(a) != 2 {
		return false
	}
	_, ok = a[0].(string)
	return ok && validBodyParams(a[1])
}
func attachmentBody(v any) (bool, error) {
	a, ok := v.([]any)
	if !ok || len(a) == 0 {
		return false, errors.New("Missing BODYSTRUCTURE.")
	}
	name := func(v any) bool {
		p, ok := v.([]any)
		if !ok {
			return false
		}
		for i := 0; i+1 < len(p); i += 2 {
			k, _ := p[i].(string)
			s, _ := p[i+1].(string)
			k = strings.ToUpper(k)
			if (k == "NAME" || k == "FILENAME" || strings.HasPrefix(k, "NAME*") || strings.HasPrefix(k, "FILENAME*")) && s != "" {
				return true
			}
		}
		return false
	}
	disposition := func(v any) bool {
		p, ok := v.([]any)
		if !ok || len(p) == 0 {
			return false
		}
		kind, _ := p[0].(string)
		return strings.EqualFold(kind, "attachment") || len(p) > 1 && name(p[1])
	}
	if _, ok := a[0].([]any); ok {
		i := 0
		found := false
		for i < len(a) {
			if _, ok := a[i].([]any); !ok {
				break
			}
			yes, e := attachmentBody(a[i])
			if e != nil {
				return false, e
			}
			found = found || yes
			i++
		}
		if i >= len(a) {
			return false, errors.New("Invalid multipart structure.")
		}
		if _, ok := a[i].(string); !ok {
			return false, errors.New("Invalid multipart subtype.")
		}
		if i+1 < len(a) {
			if !validBodyParams(a[i+1]) {
				return false, errors.New("Invalid multipart parameters.")
			}
			found = found || name(a[i+1])
		}
		if i+2 < len(a) {
			if !validDisposition(a[i+2]) {
				return false, errors.New("Invalid multipart disposition.")
			}
			found = found || disposition(a[i+2])
		}
		return found, nil
	}
	if len(a) < 7 {
		return false, errors.New("Invalid single-part structure.")
	}
	kind, kok := a[0].(string)
	sub, sok := a[1].(string)
	if !kok || !sok {
		return false, errors.New("Invalid MIME type.")
	}
	if !validBodyParams(a[2]) {
		return false, errors.New("Invalid body parameters.")
	}
	found := name(a[2])
	extension := 7
	if strings.EqualFold(kind, "text") {
		extension = 8
	}
	if strings.EqualFold(kind, "message") && strings.EqualFold(sub, "rfc822") {
		if len(a) < 10 {
			return false, errors.New("Invalid embedded-message structure.")
		}
		yes, e := attachmentBody(a[8])
		if e != nil {
			return false, e
		}
		found = found || yes
		extension = 10
	}
	if len(a) < extension {
		return false, errors.New("Incomplete BODYSTRUCTURE.")
	}
	if extension+1 < len(a) {
		if !validDisposition(a[extension+1]) {
			return false, errors.New("Invalid body disposition.")
		}
		found = found || disposition(a[extension+1])
	}
	return found, nil
}
func (b *box) attachmentMetadata(ids []uint32) (map[uint32]bool, error) {
	out := map[uint32]bool{}
	step := 100
	if b.limit < step {
		step = b.limit
	}
	for start := 0; start < len(ids); start += step {
		end := start + step
		if end > len(ids) {
			end = len(ids)
		}
		wanted := map[uint32]bool{}
		parts := []string{}
		for _, id := range ids[start:end] {
			wanted[id] = true
			parts = append(parts, strconv.FormatUint(uint64(id), 10))
		}
		rows, e := b.c.command("attachment metadata", "UID FETCH "+strings.Join(parts, ",")+" (UID BODYSTRUCTURE)", nil)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			if !fetchRowPattern.MatchString(r.text) {
				continue
			}
			p := imapValues{text: r.text, literals: r.literals}
			_, e := p.value(0)
			if e != nil {
				continue
			}
			seq, e := p.value(0)
			if e != nil {
				continue
			}
			kind, e := p.value(0)
			if e != nil {
				continue
			}
			value, e := p.value(0)
			if e != nil {
				continue
			}
			fields, ok := value.([]any)
			if !ok {
				continue
			}
			uid := uint64(0)
			if b.uidOnly && kind == "UIDFETCH" {
				uid, _ = strconv.ParseUint(fmt.Sprint(seq), 10, 32)
			}
			var structure any
			for i := 0; i+1 < len(fields); i += 2 {
				key, _ := fields[i].(string)
				switch strings.ToUpper(key) {
				case "UID":
					uid, _ = strconv.ParseUint(fmt.Sprint(fields[i+1]), 10, 32)
				case "BODYSTRUCTURE":
					structure = fields[i+1]
				}
			}
			if uid == 0 || !wanted[uint32(uid)] {
				continue
			}
			has, e := attachmentBody(structure)
			if e != nil {
				continue
			}
			out[uint32(uid)] = has
		}
	}
	return out, nil
}
