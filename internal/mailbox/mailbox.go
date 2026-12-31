package mailbox

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
)

type box struct {
	c               *client
	account, folder string
	validity        uint32
	caps            map[string]bool
	uidOnly         bool
	limit           int
}
type item struct {
	uid   uint32
	flags map[string]bool
	raw   []byte
	date  time.Time
	size  *uint64
}

func capabilities(rows []response) map[string]bool {
	caps := map[string]bool{}
	for _, r := range rows {
		if strings.HasPrefix(strings.ToUpper(r.text), "* CAPABILITY ") {
			for _, v := range strings.Fields(r.text)[2:] {
				caps[strings.ToUpper(v)] = true
			}
		}
	}
	return caps
}
func connect(account, secret string, timeout int) (*box, error) {
	conn, e := tlsDial(imapHost, 993, timeout)
	if e != nil {
		return nil, e
	}
	c, e := newClient(conn, timeout)
	if e != nil {
		return nil, e
	}
	b, e := login(c, account, secret)
	if e != nil {
		c.conn.Close()
	}
	return b, e
}
func login(c *client, account, secret string) (*box, error) {
	a, e := quote(account)
	if e != nil {
		return nil, e
	}
	s, e := quote(secret)
	if e != nil {
		return nil, errors.New("Invalid Yahoo app password.")
	}
	if _, e = c.command("login", "LOGIN "+a+" "+s, nil); e != nil {
		return nil, errors.New("Yahoo IMAP login failed. Check the address and Yahoo app password.")
	}
	rows, e := c.command("capabilities", "CAPABILITY", nil)
	if e != nil {
		return nil, e
	}
	b := &box{c: c, account: account, caps: capabilities(rows), limit: 500}
	if b.caps["ENABLE"] && b.caps["UIDONLY"] && b.caps["PARTIAL"] {
		rows, e = c.command("UID-only mode", "ENABLE UIDONLY", nil)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			if strings.HasPrefix(strings.ToUpper(r.text), "* ENABLED ") {
				for _, v := range strings.Fields(r.text)[2:] {
					if strings.EqualFold(v, "UIDONLY") {
						b.uidOnly = true
					}
				}
			}
		}
		rows, e = c.command("capabilities", "CAPABILITY", nil)
		if e != nil {
			return nil, e
		}
		b.caps = capabilities(rows)
	}
	for cap := range b.caps {
		if strings.HasPrefix(cap, "MESSAGELIMIT=") {
			n, e := strconv.Atoi(strings.TrimPrefix(cap, "MESSAGELIMIT="))
			if e != nil || n < 1 {
				return nil, errors.New("Invalid server page limit.")
			}
			if n < b.limit {
				b.limit = n
			}
		}
	}
	return b, nil
}
func Verify(account, secret string, timeout int) (bool, error) {
	b, e := connect(account, secret, timeout)
	if e != nil {
		return false, e
	}
	defer b.c.close()
	return b.uidOnly, nil
}

var uidValidity = regexp.MustCompile(`(?i)\[UIDVALIDITY ([0-9]+)\]`)

func (b *box) selectFolder(folder string, validity uint32, write bool) error {
	arg, e := mailboxArg(folder)
	if e != nil {
		return e
	}
	cmd := "EXAMINE "
	if write {
		cmd = "SELECT "
	}
	rows, e := b.c.command("folder selection", cmd+arg, nil)
	if e != nil {
		return e
	}
	var got uint64
	for _, r := range rows {
		m := uidValidity.FindStringSubmatch(r.text)
		if m != nil {
			got, e = strconv.ParseUint(m[1], 10, 32)
			if e != nil {
				return errors.New("Yahoo did not supply a valid UIDVALIDITY.")
			}
		}
	}
	if got == 0 {
		return errors.New("Yahoo did not supply a valid UIDVALIDITY.")
	}
	if validity != 0 && uint32(got) != validity {
		return errors.New("Folder changed. Get a fresh message ID or restart the sync.")
	}
	b.folder = folder
	b.validity = uint32(got)
	return nil
}
func (b *box) identifier(uid uint32) string { return encodeID(b.account, b.folder, b.validity, uid) }
func (b *box) selectID(token string, write bool) (uint32, error) {
	folder, v, uid, e := decodeID(b.account, token)
	if e != nil {
		return 0, e
	}
	return uid, b.selectFolder(folder, v, write)
}

var listPattern = regexp.MustCompile(`(?i)^\* LIST \(([^)]*)\) (NIL|"(?:\\.|[^"\\])*") (.+)$`)

func unquote(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", errors.New("Unexpected IMAP quoted string.")
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		if s[i] == '\\' {
			i++
			if i >= len(s)-1 {
				return "", errors.New("Unexpected IMAP quoted string.")
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}
func (b *box) folders() ([]model.Row, error) {
	rows, _, err := b.listFolders()
	return rows, err
}

func (b *box) listFolders() ([]model.Row, int, error) {
	skipped := 0
	rows, e := b.c.command("folder listing", `LIST "" "*"`, nil)
	if e != nil {
		return nil, 0, e
	}
	out := []model.Row{}
	for _, r := range rows {
		if !strings.HasPrefix(strings.ToUpper(r.text), "* LIST ") {
			continue
		}
		m := listPattern.FindStringSubmatch(r.text)
		if m == nil {
			return nil, 0, errors.New("Unexpected IMAP folder list.")
		}
		name := strings.TrimSpace(m[3])
		if len(r.literals) > 0 {
			name = string(r.literals[0])
		} else if strings.HasPrefix(name, `"`) {
			name, e = unquote(name)
			if e != nil {
				return nil, 0, e
			}
		}
		name, e = mailboxName(name)
		if e != nil {
			// Do not guess a server folder name or expose an unusable action target.
			skipped++
			continue
		}
		var delimiter any
		if !strings.EqualFold(m[2], "NIL") {
			delimiter, e = unquote(m[2])
			if e != nil {
				return nil, 0, e
			}
		}
		flags := strings.Fields(m[1])
		if flags == nil {
			flags = []string{}
		}
		out = append(out, model.Row{"id": name, "displayName": name, "flags": flags, "delimiter": delimiter})
	}
	return out, skipped, nil
}
func (b *box) special(role string) (string, error) {
	rows, e := b.folders()
	if e != nil {
		return "", e
	}
	if role == "inbox" {
		return "INBOX", nil
	}
	matches := []string{}
	for _, r := range rows {
		for _, f := range r["flags"].([]string) {
			if strings.EqualFold(f, `\`+role) {
				matches = append(matches, r["id"].(string))
				break
			}
		}
	}
	if len(matches) == 0 {
		aliases := map[string][]string{"drafts": {"draft", "drafts"}, "trash": {"trash"}, "sent": {"sent"}, "junk": {"bulk mail", "spam"}, "archive": {"archive"}}
		for _, r := range rows {
			for _, a := range aliases[role] {
				if strings.EqualFold(r["id"].(string), a) {
					matches = append(matches, r["id"].(string))
				}
			}
		}
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("Could not identify one %s folder. Check mail folders list.", role)
	}
	return matches[0], nil
}
func searchTerms(o *model.Options) ([]string, error) {
	terms := []string{"UNDELETED"}
	if o.Unread {
		terms = append(terms, "UNSEEN")
	}
	if o.Flagged {
		terms = append(terms, "FLAGGED")
	}
	to := ""
	if len(o.To) > 0 {
		to = strings.Join(o.To, ",")
	}
	for _, pair := range [][2]string{{"FROM", o.Sender}, {"TO", to}, {"SUBJECT", o.Subject}, {"TEXT", o.Query}} {
		if pair[1] != "" {
			q, e := quote(pair[1])
			if e != nil {
				return nil, e
			}
			terms = append(terms, pair[0], q)
		}
	}
	for _, pair := range [][2]string{{"SINCE", o.After}, {"BEFORE", o.Before}} {
		if pair[1] != "" {
			d, e := time.Parse("2006-01-02", pair[1])
			if e != nil {
				return nil, errors.New("Use YYYY-MM-DD for --after and --before.")
			}
			terms = append(terms, pair[0], d.Format("02-Jan-2006"))
		}
	}
	return terms, nil
}

var partialPattern = regexp.MustCompile(`(?i)^\* ESEARCH \(TAG "([^"]+)"\) UID(?: PARTIAL \((-?[0-9]+:-?[0-9]+) ([0-9,:]+|NIL)\))?$`)

func expandSet(spec string, limit int) ([]uint32, error) {
	out := []uint32{}
	if strings.EqualFold(spec, "NIL") {
		return out, nil
	}
	seen := map[uint32]bool{}
	for _, p := range strings.Split(spec, ",") {
		bounds := strings.Split(p, ":")
		if len(bounds) > 2 {
			return nil, errors.New("Invalid UID in search response.")
		}
		lo, e := strconv.ParseUint(bounds[0], 10, 32)
		if e != nil || lo == 0 {
			return nil, errors.New("Invalid UID in search response.")
		}
		hi := lo
		if len(bounds) == 2 {
			hi, e = strconv.ParseUint(bounds[1], 10, 32)
			if e != nil || hi == 0 {
				return nil, errors.New("Invalid UID in search response.")
			}
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		if hi-lo+1 > uint64(limit-len(out)) {
			return nil, errors.New("Invalid search page size.")
		}
		for u := lo; u <= hi; u++ {
			if seen[uint32(u)] {
				return nil, errors.New("Duplicate UID in search response.")
			}
			seen[uint32(u)] = true
			out = append(out, uint32(u))
		}
	}
	return out, nil
}
func (b *box) search(terms []string, top int, oldest bool, cursor uint32) ([]uint32, error) {
	out := []uint32{}
	usePartial := b.caps["PARTIAL"]
	for top == 0 || len(out) < top {
		count := b.limit
		if top > 0 && top-len(out) < count {
			count = top - len(out)
		}
		criteria := append([]string{}, terms...)
		if cursor != 0 {
			if oldest && cursor == ^uint32(0) || !oldest && cursor <= 1 {
				break
			}
			bounds := fmt.Sprintf("1:%d", cursor-1)
			if oldest {
				bounds = fmt.Sprintf("%d:4294967295", cursor+1)
			}
			criteria = append(criteria, "UID", bounds)
		}
		cmd := "UID SEARCH "
		page := ""
		if usePartial {
			direction := "-"
			if oldest {
				direction = ""
			}
			page = fmt.Sprintf("%s1:%s%d", direction, direction, count)
			cmd += "RETURN (PARTIAL " + page + ") "
		}
		var literal []byte
		unicodePos := -1
		for i, c := range criteria {
			for _, r := range c {
				if r > 127 {
					if unicodePos >= 0 {
						return nil, errors.New("Use one non-ASCII search filter per command.")
					}
					unicodePos = i
					break
				}
			}
		}
		if unicodePos >= 0 {
			if unicodePos < 1 {
				return nil, errors.New("Invalid search filter.")
			}
			value, e := unquote(criteria[unicodePos])
			if e != nil {
				return nil, e
			}
			literal = []byte(value)
			field := criteria[unicodePos-1]
			criteria = append(criteria[:unicodePos-1], criteria[unicodePos+1:]...)
			criteria = append(criteria, field)
			cmd += "CHARSET UTF-8 "
		}
		rows, e := b.c.command("search", cmd+strings.Join(criteria, " "), literal)
		if e != nil {
			return nil, e
		}
		ids := []uint32{}
		found := false
		ordinary := false
		for _, r := range rows {
			if strings.Contains(strings.ToUpper(r.text), "[MESSAGELIMIT") {
				return nil, errors.New("Yahoo truncated this search. Narrow the date range.")
			}
			if strings.EqualFold(r.text, "* ESEARCH") || strings.HasPrefix(strings.ToUpper(r.text), "* ESEARCH ") {
				if !usePartial || found {
					return nil, errors.New("Unexpected Yahoo search page. Results may be incomplete.")
				}
				m := partialPattern.FindStringSubmatch(r.text)
				if m == nil || m[1] != b.c.tagName() || (m[2] != "" && !samePartialRange(m[2], page)) {
					return nil, errors.New("Unexpected Yahoo search page. Results may be incomplete.")
				}
				if m[2] != "" {
					ids, e = expandSet(m[3], count)
					if e != nil {
						return nil, e
					}
				}
				found = true
			} else if strings.EqualFold(r.text, "* SEARCH") || strings.HasPrefix(strings.ToUpper(r.text), "* SEARCH ") {
				if found && !ordinary {
					return nil, errors.New("Unexpected Yahoo search page. Results may be incomplete.")
				}
				v := strings.Fields(r.text)[2:]
				if len(r.literals) != 0 || len(v) > maxUIDs-len(ids) {
					return nil, errors.New("Invalid or oversized search response.")
				}
				for _, token := range v {
					// SEARCH uses individual nz-number UIDs, never sequence sets.
					if token == "" || token[0] < '1' || token[0] > '9' || strings.Trim(token, "0123456789") != "" {
						return nil, errors.New("Invalid UID in search response.")
					}
					u, err := strconv.ParseUint(token, 10, 32)
					if err != nil {
						return nil, errors.New("Invalid UID in search response.")
					}
					ids = append(ids, uint32(u))
				}
				ordinary = true
				found = true
			}
		}
		if !found {
			return nil, errors.New("Missing Yahoo search page. Results may be incomplete.")
		}
		for _, u := range ids {
			if cursor != 0 && (oldest && u <= cursor || !oldest && u >= cursor) {
				return nil, errors.New("Yahoo returned an overlapping search page.")
			}
		}
		sort.Slice(ids, func(i, j int) bool {
			if oldest {
				return ids[i] < ids[j]
			}
			return ids[i] > ids[j]
		})
		for i := 1; i < len(ids); i++ {
			if ids[i] == ids[i-1] {
				return nil, errors.New("Duplicate UID in search response.")
			}
		}
		if usePartial && ordinary {
			// Yahoo can answer RETURN PARTIAL with ordinary SEARCH. Its
			// completeness and requested ordering are then ambiguous. Retry
			// the same criteria once using conventional UID SEARCH; never use
			// the ambiguous page as a cursor or as an empty successful result.
			usePartial = false
			continue
		}
		out = append(out, ids...)
		if len(out) > maxUIDs {
			return nil, errors.New("Search exceeds the 250,000-message snapshot limit.")
		}
		if !usePartial || len(ids) < count {
			break
		}
		cursor = out[len(out)-1]
	}
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	return out, nil
}

var fetchRowPattern = regexp.MustCompile(`(?i)^\* ([0-9]+) ((?:UID)?FETCH) \(`)

func samePartialRange(got, want string) bool {
	if got == want {
		return true
	}
	bounds := strings.Split(want, ":")
	return len(bounds) == 2 && got == bounds[1]+":"+bounds[0]
}

// Only top-level FETCH attributes can supply identity or metadata. In
// particular, flag keywords, nested structures and body strings are data.
func parseFetch(r response, uidOnly bool) (uint32, map[string]any, error) {
	match := fetchRowPattern.FindStringSubmatch(r.text)
	if match == nil {
		return 0, nil, nil // unrelated response
	}
	bad := errors.New("Invalid FETCH response.")
	var uid uint64
	if strings.EqualFold(match[2], "UIDFETCH") {
		var err error
		uid, err = strconv.ParseUint(match[1], 10, 32)
		if !uidOnly || err != nil || uid == 0 {
			return 0, nil, bad
		}
	}
	p := imapValues{text: r.text, pos: len(match[0]), literals: r.literals}
	fields := map[string]any{}
	for {
		p.skipSpaces()
		if p.pos >= len(p.text) {
			return 0, nil, bad
		}
		if p.text[p.pos] == ')' {
			p.pos++
			break
		}
		key, _, ok := strings.Cut(p.text[p.pos:], " ")
		if !ok || key == "" || strings.ContainsAny(key, "(){}\"") {
			return 0, nil, bad
		}
		p.pos += len(key) + 1
		key = strings.ToUpper(key)
		if _, duplicate := fields[key]; duplicate {
			return 0, nil, bad
		}
		p.skipSpaces()
		if p.pos >= len(p.text) || p.text[p.pos] == ')' {
			return 0, nil, bad
		}
		var value any
		var err error
		switch key {
		case "BODY[]", "BODY[HEADER]":
			// Avoid copying a potentially large literal through a Go string.
			if p.text[p.pos] == '{' {
				p.pos++
				value, err = p.literalBytes()
			} else {
				quoted := p.text[p.pos] == '"'
				value, err = p.value(0)
				if value != nil {
					s, ok := value.(string)
					if !quoted || !ok {
						return 0, nil, bad
					}
					value = []byte(s)
				}
			}
		default:
			value, err = p.value(0)
		}
		if err != nil {
			return 0, nil, bad
		}
		fields[key] = value
	}
	if strings.TrimSpace(p.text[p.pos:]) != "" || p.literal != len(p.literals) {
		return 0, nil, bad
	}
	if v, present := fields["UID"]; present {
		s, _ := v.(string)
		u, err := strconv.ParseUint(s, 10, 32)
		if err != nil || u == 0 || uid != 0 && uid != u {
			return 0, nil, bad
		}
		uid = u
	}
	// Unsolicited FLAGS updates can lack a UID. Only accept message data
	// when its identity is known.
	if uid == 0 && (fields["BODY[]"] != nil || fields["BODY[HEADER]"] != nil || fields["BODYSTRUCTURE"] != nil) {
		return 0, nil, bad
	}
	return uint32(uid), fields, nil
}

func (b *box) fetch(uids []uint32, full bool) (map[uint32]item, error) {
	items := map[uint32]item{}
	step := 100
	if full {
		step = 20
	}
	if b.limit < step {
		step = b.limit
	}
	for start := 0; start < len(uids); start += step {
		end := start + step
		if end > len(uids) {
			end = len(uids)
		}
		wanted := map[uint32]bool{}
		group := []string{}
		for _, u := range uids[start:end] {
			// A batch can request the same message more than once.
			if _, fetched := items[u]; fetched || wanted[u] {
				continue
			}
			wanted[u] = true
			group = append(group, strconv.FormatUint(uint64(u), 10))
		}
		if len(group) == 0 {
			continue
		}
		body := "BODY.PEEK[HEADER]"
		if full {
			body = "BODY.PEEK[]"
		}
		rows, e := b.c.command("message fetch", "UID FETCH "+strings.Join(group, ",")+" (UID FLAGS INTERNALDATE RFC822.SIZE "+body+")", nil)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			u, fields, err := parseFetch(r, b.uidOnly)
			if err != nil {
				return nil, err
			}
			if !wanted[u] {
				continue
			}
			raw, ok := fields["BODY[]"].([]byte)
			if !ok && !full {
				raw, ok = fields["BODY[HEADER]"].([]byte)
			}
			if !ok {
				continue
			}
			if _, duplicate := items[u]; duplicate {
				return nil, errors.New("Yahoo returned multiple message payloads for one UID.")
			}
			flagValues, ok := fields["FLAGS"].([]any)
			if !ok {
				return nil, errors.New("Yahoo returned a message without flags.")
			}
			flags := map[string]bool{}
			for _, v := range flagValues {
				if v == nil {
					// NIL is a keyword inside FLAGS, not an absent value.
					v = "nil"
				}
				flag, ok := v.(string)
				if !ok {
					return nil, errors.New("Invalid message flags.")
				}
				flags[strings.ToLower(flag)] = true
			}
			it := item{uid: u, flags: flags, raw: raw}
			if date, ok := fields["INTERNALDATE"].(string); ok {
				if d, e := time.Parse("_2-Jan-2006 15:04:05 -0700", date); e == nil {
					it.date = d
				}
			}
			if size, ok := fields["RFC822.SIZE"].(string); ok {
				if n, e := strconv.ParseUint(size, 10, 64); e == nil {
					it.size = &n
				}
			}
			items[u] = it
		}
	}
	return items, nil
}
func (b *box) one(uid uint32, full bool) (item, error) {
	items, e := b.fetch([]uint32{uid}, full)
	if e != nil {
		return item{}, e
	}
	it, ok := items[uid]
	if !ok || it.flags[`\deleted`] {
		return item{}, errors.New("Message missing or deleted. Refresh mail list.")
	}
	return it, nil
}
func (b *box) details(it item, format string) model.Row {
	row, e := message.Details(it.raw, format)
	if e != nil {
		row = model.Row{"subject": "(unreadable message)", "warning": "Malformed MIME. Use --format eml."}
	}
	if !it.date.IsZero() {
		row["receivedDateTime"] = it.date.Format("2006-01-02T15:04:05-07:00")
	}
	row["id"] = b.identifier(it.uid)
	row["parentFolderId"] = b.folder
	row["isRead"] = it.flags[`\seen`]
	row["isDraft"] = it.flags[`\draft`]
	flag := "notFlagged"
	if it.flags[`\flagged`] {
		flag = "flagged"
	}
	row["flag"] = model.Row{"flagStatus": flag}
	if it.size != nil {
		row["size"] = *it.size
	}
	return row
}
func (b *box) store(uid uint32, flag string, enable bool) (model.Row, error) {
	op := "-FLAGS"
	if enable {
		op = "+FLAGS"
	}
	if _, e := b.c.command("flag change", fmt.Sprintf("UID STORE %d %s (%s)", uid, op, flag), nil); e != nil {
		return nil, e
	}
	it, e := b.one(uid, false)
	if e != nil {
		return nil, e
	}
	if it.flags[strings.ToLower(flag)] != enable {
		return nil, errors.New("Flag change was not confirmed. Refresh mail list.")
	}
	return b.details(it, "headers"), nil
}

var copyUID = regexp.MustCompile(`(?i)\[COPYUID ([0-9]+) ([0-9]+) ([0-9]+)\]`)

func (b *box) move(uid uint32, target string) (model.Row, error) {
	if b.folder == target || strings.EqualFold(b.folder, "INBOX") && strings.EqualFold(target, "INBOX") {
		return nil, errors.New("Message is already in this folder.")
	}
	if !b.caps["MOVE"] {
		return nil, errors.New("Yahoo did not advertise MOVE. No copy or expunge attempted.")
	}
	arg, e := mailboxArg(target)
	if e != nil {
		return nil, e
	}
	rows, e := b.c.command("move", fmt.Sprintf("UID MOVE %d %s", uid, arg), nil)
	if e != nil {
		var refusal *refusalError
		if errors.As(e, &refusal) {
			return nil, e
		}
		return nil, errors.New("Move outcome uncertain. Check both folders before retrying.")
	}
	for _, r := range rows {
		m := copyUID.FindStringSubmatch(r.text)
		if m == nil {
			continue
		}
		v, e1 := strconv.ParseUint(m[1], 10, 32)
		source, e2 := strconv.ParseUint(m[2], 10, 32)
		dest, e3 := strconv.ParseUint(m[3], 10, 32)
		if e1 == nil && e2 == nil && e3 == nil && v > 0 && dest > 0 && uint32(source) == uid {
			return model.Row{"status": "moved", "previousId": b.identifier(uid), "parentFolderId": target, "id": encodeID(b.account, target, uint32(v), uint32(dest))}, nil
		}
	}
	return nil, errors.New("Move outcome uncertain. Check both folders before retrying.")
}

var appendUID = regexp.MustCompile(`(?i)\[APPENDUID ([0-9]+) ([0-9]+)\]`)

func (b *box) appendDraft(target string, raw []byte) (model.Row, error) {
	arg, e := mailboxArg(target)
	if e != nil {
		return nil, e
	}
	rows, e := b.c.command("draft creation", "APPEND "+arg+` (\Draft \Seen)`, raw)
	if e != nil {
		var refusal *refusalError
		if errors.As(e, &refusal) {
			return nil, e
		}
		return nil, errors.New("Draft creation outcome uncertain. Check Drafts before retrying.")
	}
	for _, r := range rows {
		m := appendUID.FindStringSubmatch(r.text)
		if m != nil {
			v, e1 := strconv.ParseUint(m[1], 10, 32)
			u, e2 := strconv.ParseUint(m[2], 10, 32)
			if e1 == nil && e2 == nil && v > 0 && u > 0 {
				return model.Row{"status": "saved", "id": encodeID(b.account, target, uint32(v), uint32(u)), "parentFolderId": target}, nil
			}
		}
	}
	return nil, errors.New("Draft accepted without an ID. Check Drafts before retrying.")
}
