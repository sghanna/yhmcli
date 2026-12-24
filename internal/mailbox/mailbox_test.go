package mailbox

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sghanna/yhmcli/internal/model"
)

const testAccount = "wire@example.org"

type fakeWire struct {
	structures   map[uint32]string
	fetchReply   string
	searchReply  string
	enabledCaps  string
	quotedBody   *string
	missingBody  bool
	commands     []string
	literals     [][]byte
	uids         []uint32
	flags        map[uint32]string
	caps         string
	validity     uint32
	applyStore   bool
	afterLiteral bool
	noAppendID   bool
	badMove      bool
	overlap      bool
	truncated    bool
	folder       string
	searchPages  [][]uint32
}

func newWire() *fakeWire {
	return &fakeWire{uids: []uint32{101, 102}, flags: map[uint32]string{101: `\Seen`, 102: ""}, caps: "IMAP4rev1 ENABLE UIDONLY PARTIAL MOVE UIDPLUS SPECIAL-USE MESSAGELIMIT=2", validity: 777, applyStore: true}
}
func (w *fakeWire) start(t *testing.T) *box {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	done := make(chan error, 1)
	go func() {
		defer serverConn.Close()
		_ = serverConn.SetDeadline(time.Now().Add(5 * time.Second))
		done <- w.serve(serverConn)
	}()
	c, e := newClient(clientConn, 2)
	if e != nil {
		t.Fatal(e)
	}
	b, e := login(c, testAccount, "synthetic-password")
	if e != nil {
		clientConn.Close()
		t.Fatal(e)
	}
	t.Cleanup(func() {
		b.c.close()
		if e := <-done; e != nil {
			t.Error(e)
		}
	})
	return b
}
func testRaw(uid uint32) []byte {
	return []byte(fmt.Sprintf("From: Sender <sender@example.org>\r\nTo: %s\r\nSubject: message %d\r\nMessage-ID: <%d@example.org>\r\nDate: Wed, 23 Dec 2026 10:00:00 +0000\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nBody for %d.\r\n", testAccount, uid, uid, uid))
}
func (w *fakeWire) serve(conn net.Conn) error {
	reader := bufio.NewReader(conn)
	if _, e := io.WriteString(conn, "* OK synthetic ready\r\n"); e != nil {
		return e
	}
	enabled := false
	for {
		line, e := reader.ReadString('\n')
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			return fmt.Errorf("invalid command")
		}
		tag, cmd := parts[0], parts[1]
		w.commands = append(w.commands, cmd)
		upper := strings.ToUpper(cmd)
		response := ""
		completion := "OK completed"
		if m := literalEnd.FindStringSubmatch(cmd); m != nil {
			n, _ := strconv.Atoi(m[1])
			if _, e := io.WriteString(conn, "+ ready\r\n"); e != nil {
				return e
			}
			raw := make([]byte, n)
			if _, e := io.ReadFull(reader, raw); e != nil {
				return e
			}
			ending := make([]byte, 2)
			if _, e := io.ReadFull(reader, ending); e != nil || string(ending) != "\r\n" {
				return fmt.Errorf("bad literal framing")
			}
			w.literals = append(w.literals, raw)
		}
		switch {
		case upper == "CAPABILITY":
			caps := w.caps
			if enabled && w.enabledCaps != "" {
				caps = w.enabledCaps
			}
			response = "* CAPABILITY " + caps + "\r\n"
		case strings.HasPrefix(upper, "LOGIN "):
		case upper == "ENABLE UIDONLY":
			enabled = true
			response = "* ENABLED UIDONLY\r\n"
		case strings.HasPrefix(upper, "EXAMINE ") || strings.HasPrefix(upper, "SELECT "):
			w.folder = cmd[strings.IndexByte(cmd, ' ')+1:]
			response = fmt.Sprintf("* %d EXISTS\r\n* OK [UIDVALIDITY %d] valid\r\n", len(w.uids), w.validity)
		case strings.HasPrefix(upper, "UID SEARCH "):
			p := regexp.MustCompile(`PARTIAL (-?[0-9]+):(-?[0-9]+)`).FindStringSubmatch(cmd)
			oldest := true
			count := len(w.uids)
			if p != nil {
				count, _ = strconv.Atoi(strings.TrimPrefix(p[2], "-"))
				oldest = !strings.HasPrefix(p[1], "-")
			}
			bounds := regexp.MustCompile(` UID ([0-9]+):([0-9]+)`).FindStringSubmatch(cmd)
			var lo, hi uint64 = 1, 4294967295
			if bounds != nil && !w.overlap {
				lo, _ = strconv.ParseUint(bounds[1], 10, 32)
				hi, _ = strconv.ParseUint(bounds[2], 10, 32)
			}
			ids := []uint32{}
			for _, u := range w.uids {
				if uint64(u) < lo || uint64(u) > hi {
					continue
				}
				if strings.Contains(upper, " UNSEEN") && strings.Contains(strings.ToLower(w.flags[u]), `\seen`) {
					continue
				}
				if strings.Contains(upper, " SEEN") && !strings.Contains(strings.ToLower(w.flags[u]), `\seen`) {
					continue
				}
				if strings.Contains(upper, " FLAGGED") && !strings.Contains(strings.ToLower(w.flags[u]), `\flagged`) {
					continue
				}
				ids = append(ids, u)
			}
			sort.Slice(ids, func(i, j int) bool {
				if oldest {
					return ids[i] < ids[j]
				}
				return ids[i] > ids[j]
			})
			if p != nil && len(ids) > count {
				ids = ids[:count]
			}
			w.searchPages = append(w.searchPages, append([]uint32{}, ids...))
			values := []string{}
			for _, u := range ids {
				values = append(values, strconv.Itoa(int(u)))
			}
			if p != nil {
				spec := strings.Join(values, ",")
				if spec == "" {
					spec = "NIL"
				}
				response = fmt.Sprintf("* ESEARCH (TAG %q) UID PARTIAL (%s:%s %s)\r\n", tag, p[1], p[2], spec)
			} else {
				response = "* SEARCH " + strings.Join(values, " ") + "\r\n"
			}
			if w.searchReply != "" {
				response = strings.ReplaceAll(w.searchReply, "{tag}", tag) + "\r\n"
			}
			if w.truncated {
				response += "* OK [MESSAGELIMIT 2] limited\r\n"
			}
		case strings.HasPrefix(upper, "UID FETCH "):
			if w.fetchReply != "" {
				response = w.fetchReply + "\r\n"
				break
			}
			requested := strings.Split(strings.Fields(cmd)[2], ",")
			for _, u := range w.uids {
				match := false
				for _, v := range requested {
					if v == strconv.Itoa(int(u)) {
						match = true
					}
				}
				if !match {
					continue
				}
				if strings.Contains(upper, "BODYSTRUCTURE") {
					structure := w.structures[u]
					if structure != "" {
						response += fmt.Sprintf("* 1 FETCH (UID %d BODYSTRUCTURE %s)\r\n", u, structure)
					}
					continue
				}
				if w.missingBody {
					continue
				}
				if w.quotedBody != nil {
					q := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(*w.quotedBody) + `"`
					section := ""
					if strings.Contains(upper, "HEADER") {
						section = "HEADER"
					}
					response += fmt.Sprintf("* 1 FETCH (BODY[%s] %s UID %d FLAGS (%s))\r\n", section, q, u, w.flags[u])
					continue
				}
				raw := testRaw(u)
				if strings.Contains(upper, "HEADER") {
					raw = []byte(strings.SplitN(string(raw), "\r\n\r\n", 2)[0] + "\r\n\r\n")
				}
				prefix := fmt.Sprintf("* 1 FETCH (UID %d ", u)
				if enabled {
					prefix = fmt.Sprintf("* %d UIDFETCH (", u)
				}
				meta := fmt.Sprintf("FLAGS (%s) INTERNALDATE \"23-Dec-2026 10:00:00 +0000\" RFC822.SIZE %d ", w.flags[u], len(testRaw(u)))
				if w.afterLiteral {
					response += fmt.Sprintf("* 1 FETCH (BODY[] {%d}\r\n%s UID %d %s)\r\n", len(raw), raw, u, meta)
				} else {
					response += fmt.Sprintf("%s%sBODY[] {%d}\r\n%s)\r\n", prefix, meta, len(raw), raw)
				}
			}
		case strings.HasPrefix(upper, "UID STORE "):
			parts := strings.Fields(cmd)
			u, _ := strconv.ParseUint(parts[2], 10, 32)
			flag := strings.Trim(parts[4], "()")
			if w.applyStore {
				if parts[3] == "+FLAGS" {
					w.flags[uint32(u)] = strings.TrimSpace(w.flags[uint32(u)] + " " + flag)
				} else {
					w.flags[uint32(u)] = strings.ReplaceAll(w.flags[uint32(u)], flag, "")
				}
			}
		case strings.HasPrefix(upper, "UID MOVE "):
			if w.badMove {
				completion = "NO synthetic refusal"
			} else {
				response = fmt.Sprintf("* OK [COPYUID 888 %s 201] moved\r\n", strings.Fields(cmd)[2])
			}
		case strings.HasPrefix(upper, "APPEND "):
			if !w.noAppendID {
				completion = "OK [APPENDUID 999 301] saved"
			}
		case strings.HasPrefix(upper, "LIST "):
			response = "* LIST (\\Archive) \"/\" \"Archive\"\r\n* LIST (\\Drafts) \"/\" \"Saved Compositions\"\r\n* LIST (\\Trash) \"/\" \"Trash\"\r\n* LIST () nil {8}\r\nProjects\r\n"
		case strings.HasPrefix(upper, "CREATE ") || strings.HasPrefix(upper, "RENAME "):
		case upper == "LOGOUT":
			_, e := io.WriteString(conn, "* BYE bye\r\n"+tag+" OK logout\r\n")
			return e
		default:
			return fmt.Errorf("unexpected synthetic command %s", cmd)
		}
		if _, e := io.WriteString(conn, response+tag+" "+completion+"\r\n"); e != nil {
			return e
		}
	}
}
func containsCommand(w *fakeWire, part string) bool {
	for _, c := range w.commands {
		if strings.Contains(c, part) {
			return true
		}
	}
	return false
}
func options(path string) *model.Options {
	return &model.Options{Path: path, Account: testAccount, Folder: "INBOX", Top: 3, Timeout: 2, Set: map[string]bool{}}
}
func TestListUIDOnlyPartialPEEK(t *testing.T) {
	w := newWire()
	w.uids = []uint32{101, 102, 103, 104}
	b := w.start(t)
	o := options("mail.list")
	o.Top = 5
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(w.searchPages, [][]uint32{{104, 103}, {102, 101}, {}}) {
		t.Fatalf("pages %#v", w.searchPages)
	}
	rows := row["results"].([]model.Row)
	if len(rows) != 4 || rows[0]["subject"] != "message 104" {
		t.Fatalf("rows %#v", rows)
	}
	for _, cmd := range []string{"ENABLE UIDONLY", "EXAMINE ", "BODY.PEEK[HEADER]", "UID 1:102", "UID 1:100"} {
		if !containsCommand(w, cmd) {
			t.Errorf("missing %s", cmd)
		}
	}
	if containsCommand(w, "STORE") || containsCommand(w, "EXPUNGE") {
		t.Fatal("unexpected mutation")
	}
	if _, ok := row["nextCursor"]; ok {
		t.Fatal("unexpected next cursor")
	}
}
func TestCursorAndUnicodeSearch(t *testing.T) {
	w := newWire()
	b := w.start(t)
	o := options("mail.search")
	o.Query = `Château "日本" \`
	o.Folder = "inbox"
	o.Cursor = encodeID(testAccount, "INBOX", 777, 102)
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if len(row["results"].([]model.Row)) != 1 || string(w.literals[0]) != o.Query {
		t.Fatal(row, w.literals)
	}
	if !containsCommand(w, "CHARSET UTF-8 UNDELETED UID 1:101 TEXT {") {
		t.Fatal(w.commands)
	}
}
func TestFetchPostLiteralUIDAndRaw(t *testing.T) {
	w := newWire()
	w.afterLiteral = true
	b := w.start(t)
	o := options("mail.get")
	o.ID = encodeID(testAccount, "INBOX", 777, 102)
	o.Format = "eml"
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if string(row["_raw"].([]byte)) != string(testRaw(102)) {
		t.Fatal(row)
	}
	if !containsCommand(w, "BODY.PEEK[]") || containsCommand(w, "STORE") {
		t.Fatal(w.commands)
	}
}
func TestBatchPreservesOrderMissing(t *testing.T) {
	w := newWire()
	b := w.start(t)
	o := options("mail.batch")
	for _, u := range []uint32{102, 199, 101} {
		o.IDs = append(o.IDs, encodeID(testAccount, "INBOX", 777, u))
	}
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	rows := row["results"].([]model.Row)
	for i, r := range rows {
		if r["id"] != o.IDs[i] {
			t.Fatal(rows)
		}
	}
	if rows[1]["unavailable"] != true {
		t.Fatal(rows)
	}
}
func TestMarkVerifiesAndStaleBlocks(t *testing.T) {
	for _, apply := range []bool{true, false} {
		t.Run(fmt.Sprint(apply), func(t *testing.T) {
			w := newWire()
			w.applyStore = apply
			b := w.start(t)
			o := options("mail.mark")
			o.ID = encodeID(testAccount, "INBOX", 777, 102)
			o.Read = true
			row, e := b.run(o, "")
			if apply {
				if e != nil || row["isRead"] != true {
					t.Fatal(row, e)
				}
			} else if e == nil || !strings.Contains(e.Error(), "not confirmed") {
				t.Fatal(e)
			}
		})
	}
	t.Run("stale", func(t *testing.T) {
		w := newWire()
		w.validity = 778
		b := w.start(t)
		o := options("mail.mark")
		o.ID = encodeID(testAccount, "INBOX", 777, 102)
		_, e := b.run(o, "")
		if e == nil || !strings.Contains(e.Error(), "Folder changed") {
			t.Fatal(e)
		}
		if containsCommand(w, "FETCH") || containsCommand(w, "STORE") {
			t.Fatal(w.commands)
		}
	})
}
func TestMoveAndNoExpunge(t *testing.T) {
	w := newWire()
	b := w.start(t)
	o := options("mail.move")
	o.ID = encodeID(testAccount, "INBOX", 777, 102)
	o.Destination = "Archive"
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if row["id"] != encodeID(testAccount, "Archive", 888, 201) || row["previousId"] != o.ID {
		t.Fatal(row)
	}
	if containsCommand(w, "EXPUNGE") || containsCommand(w, "COPY ") {
		t.Fatal(w.commands)
	}
}
func TestFoldersLiteralAndProtectedRename(t *testing.T) {
	w := newWire()
	b := w.start(t)
	rows, e := b.folders()
	if e != nil {
		t.Fatal(e)
	}
	if rows[3]["id"] != "Projects" || rows[3]["delimiter"] != nil {
		t.Fatal(rows)
	}
	o := options("mail.folders.rename")
	o.ID = "Saved Compositions"
	o.Name = "renamed"
	if _, e = b.run(o, ""); e == nil {
		t.Fatal("system folder renamed")
	}
	o.ID = "Projects"
	if _, e = b.run(o, ""); e != nil {
		t.Fatal(e)
	}
	if !containsCommand(w, `RENAME "Projects" "renamed"`) {
		t.Fatal(w.commands)
	}
}
func TestDraftAppendAndCleanupFailure(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		w := newWire()
		b := w.start(t)
		o := options("mail.drafts.create")
		o.To = []string{"user@example.org"}
		o.Subject = "draft subject"
		o.Body = "draft body"
		row, e := b.run(o, "")
		if e != nil {
			t.Fatal(e)
		}
		if row["id"] != encodeID(testAccount, "Saved Compositions", 999, 301) || !containsCommand(w, `APPEND "Saved Compositions" (\Draft \Seen)`) {
			t.Fatal(row, w.commands)
		}
		if len(w.literals) != 1 || !strings.Contains(string(w.literals[0]), "draft body") {
			t.Fatal(w.literals)
		}
	})
	t.Run("cleanup failure", func(t *testing.T) {
		w := newWire()
		w.flags[102] = `\Draft`
		w.badMove = true
		b := w.start(t)
		o := options("mail.drafts.update")
		o.ID = encodeID(testAccount, "Saved Compositions", 777, 102)
		o.Subject = "changed"
		o.Set["subject"] = true
		row, e := b.run(o, "")
		if e != nil {
			t.Fatal(e)
		}
		if row["status"] != "saved" || !strings.Contains(row["warning"].(string), "Do not repeat") {
			t.Fatal(row)
		}
	})
	t.Run("missing append id", func(t *testing.T) {
		w := newWire()
		w.noAppendID = true
		b := w.start(t)
		_, e := b.appendDraft("Saved Compositions", testRaw(102))
		if e == nil || !strings.Contains(e.Error(), "before retrying") {
			t.Fatal(e)
		}
	})
}
func TestSearchRejectsOverlapTruncation(t *testing.T) {
	for _, mode := range []string{"overlap", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			w := newWire()
			w.overlap = mode == "overlap"
			w.truncated = mode == "truncated"
			b := w.start(t)
			_, e := b.search([]string{"UNDELETED"}, 5, false, 0)
			if e == nil {
				t.Fatal("unsafe search accepted")
			}
		})
	}
}
func TestNoUIDOnlyWarningAndDeltaRefusal(t *testing.T) {
	w := newWire()
	w.caps = "IMAP4rev1 MOVE"
	b := w.start(t)
	row, e := b.run(options("mail.list"), "")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(row["warning"].(string), "Older mail") {
		t.Fatal(row)
	}
	_, e = b.delta("", 10)
	if e == nil || !strings.Contains(e.Error(), "UIDONLY") {
		t.Fatal(e)
	}
}
func TestDeltaWireNoBodies(t *testing.T) {
	w := newWire()
	w.flags[102] = `\Flagged`
	b := w.start(t)
	o := options("mail.delta")
	o.Top = 1
	row, e := b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if row["deltaComplete"] != false || len(row["results"].([]model.Row)) != 1 {
		t.Fatal(row)
	}
	o.Token = row["deltaToken"].(string)
	row, e = b.run(o, "")
	if e != nil {
		t.Fatal(e)
	}
	if row["deltaComplete"] != true || row["results"].([]model.Row)[0]["id"] != encodeID(testAccount, "INBOX", 777, 102) {
		t.Fatal(row)
	}
	if containsCommand(w, "FETCH") {
		t.Fatal(w.commands)
	}
}
func TestIdentityAndModifiedUTF7(t *testing.T) {
	for _, folder := range []string{"INBOX", `日本 & Château`, "𐐀", `a\"b`} {
		arg, e := mailboxArg(folder)
		if e != nil {
			t.Fatal(e)
		}
		encoded, e := unquote(arg)
		if e != nil {
			t.Fatal(e)
		}
		decoded, e := mailboxName(encoded)
		if e != nil || decoded != folder {
			t.Fatal(folder, arg, decoded, e)
		}
		id := encodeID(testAccount, folder, 777, 102)
		f, v, u, e := decodeID(testAccount, id)
		if e != nil || f != folder || v != 777 || u != 102 {
			t.Fatal(id, e)
		}
		if _, _, _, e = decodeID("other@example.org", id); e == nil {
			t.Fatal("wrong account accepted")
		}
	}
	for _, bad := range []string{"", "x\r\nLOGOUT", "nul\x00"} {
		if _, e := mailboxArg(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, bad := range []string{"&", "&2AA-", "&3AA-", "&!-", "é", "&//A-", "&AAA-", "a\x1fb"} {
		if _, e := mailboxName(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}
func TestExpandSetBounds(t *testing.T) {
	ids, e := expandSet("4:2,9", 4)
	if e != nil || !reflect.DeepEqual(ids, []uint32{2, 3, 4, 9}) {
		t.Fatal(ids, e)
	}
	for _, bad := range []string{"0", "4294967296", "1:4294967295", "1,1", "1:2,2:3", "*", "-1"} {
		if _, e := expandSet(bad, 10); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}
func TestServerErrorsAreRedacted(t *testing.T) {
	a, z := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer z.Close()
		io.WriteString(z, "* OK ready\r\n")
		r := bufio.NewReader(z)
		line, _ := r.ReadString('\n')
		tag := strings.Fields(line)[0]
		io.WriteString(z, tag+" NO synthetic-password private-subject\r\n")
	}()
	c, e := newClient(a, 1)
	if e != nil {
		t.Fatal(e)
	}
	_, e = login(c, testAccount, "synthetic-password")
	a.Close()
	<-done
	if e == nil || strings.Contains(e.Error(), "synthetic-password") || strings.Contains(e.Error(), "private-subject") {
		t.Fatal(e)
	}
}
func TestDeltaMalformedAndCompression(t *testing.T) {
	b := &box{account: testAccount, folder: "INBOX", validity: 42, uidOnly: true}
	identity := []any{accountHash(testAccount), "INBOX", 42}
	token := func(runs any) string {
		return "yd1." + base64.RawURLEncoding.EncodeToString(asciiJSON(append(append([]any{}, identity...), runs)))
	}
	for _, bad := range []string{"yd1.@@@@", "yd1.a", "other.abc", token(nil), token([][]any{{1, 4294967295, 0}}), token([][]any{{1, 2, 0}, {2, 3, 0}}), token([][]any{{1, 1, true}}), token([][]any{{0, 1, 0}}), token([][]any{{2, 1, 0}}), token([][]any{{1, 1, 4}})} {
		if _, e := b.decodeDelta(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	state := map[uint32]uint8{}
	for u := uint32(1); u <= 10000; u++ {
		state[u] = 0
	}
	encoded, e := b.encodeDelta(state)
	if e != nil || len(encoded) > 200 {
		t.Fatal(len(encoded), e)
	}
	decoded, e := b.decodeDelta(encoded)
	if e != nil || !reflect.DeepEqual(decoded, state) {
		t.Fatal(e)
	}
	b.validity = 43
	if _, e = b.decodeDelta(encoded); e == nil {
		t.Fatal("stale accepted")
	}
}
func TestDeltaConvergence(t *testing.T) {
	b := &box{account: testAccount, folder: "INBOX", validity: 42}
	state := map[uint32]uint8{}
	first, e := b.deltaChanges(state, map[uint32]uint8{1: 0, 2: 1, 4: 2}, 1)
	if e != nil || first["deltaComplete"] != false {
		t.Fatal(first, e)
	}
	second, e := b.deltaChanges(state, map[uint32]uint8{2: 1, 5: 0}, 1)
	if e != nil {
		t.Fatal(e)
	}
	rows := second["results"].([]model.Row)
	if len(rows) != 1 || rows[0]["removed"] != true {
		t.Fatal(second)
	}
	third, e := b.deltaChanges(state, map[uint32]uint8{2: 1, 5: 0}, 10)
	if e != nil || third["deltaComplete"] != true || len(third["results"].([]model.Row)) != 2 {
		t.Fatal(third, e)
	}
}

func TestMutationRefusalsDoNotFallback(t *testing.T) {
	for _, mode := range []string{"no MOVE", "same folder", "missing COPYUID"} {
		t.Run(mode, func(t *testing.T) {
			w := newWire()
			b := w.start(t)
			if e := b.selectFolder("INBOX", 777, true); e != nil {
				t.Fatal(e)
			}
			target := "Archive"
			if mode == "no MOVE" {
				delete(b.caps, "MOVE")
			}
			if mode == "same folder" {
				target = "INBOX"
			}
			if mode == "missing COPYUID" {
				w.badMove = true
			}
			_, e := b.move(102, target)
			if e == nil {
				t.Fatal("unsafe move accepted")
			}
			for _, cmd := range []string{"COPY ", "EXPUNGE", "STORE"} {
				if containsCommand(w, cmd) {
					t.Fatal(w.commands)
				}
			}
		})
	}
}
func TestLiteralSizeAndUnexpectedContinuation(t *testing.T) {
	for _, reply := range []string{"* 1 FETCH (BODY[] {104857601}\r\n", "+ unexpected\r\n"} {
		t.Run(reply[:10], func(t *testing.T) {
			a, z := net.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer z.Close()
				io.WriteString(z, "* OK ready\r\n")
				r := bufio.NewReader(z)
				r.ReadString('\n')
				io.WriteString(z, reply)
			}()
			c, e := newClient(a, 1)
			if e != nil {
				t.Fatal(e)
			}
			_, e = c.command("test", "NOOP", nil)
			a.Close()
			<-done
			if e == nil {
				t.Fatal("unsafe response accepted")
			}
		})
	}
}
func TestDeltaStrictAlphabetAndNull(t *testing.T) {
	b := &box{account: testAccount, folder: "INBOX", validity: 42}
	encoded, e := b.encodeDelta(map[uint32]uint8{1: 0})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.decodeDelta(encoded[:10] + "\n" + encoded[10:]); e == nil {
		t.Fatal("whitespace accepted")
	}
	raw := fmt.Sprintf(`[%q,"INBOX",42, null ]`, accountHash(testAccount))
	if _, e = b.decodeDelta("yd1." + base64.RawURLEncoding.EncodeToString([]byte(raw))); e == nil {
		t.Fatal("null accepted")
	}
}

func TestQuotedFetchBody(t *testing.T) {
	for _, body := range []string{"", `quoted "body" with \ escape`, `UID 999 FLAGS (\Deleted)`} {
		t.Run(body, func(t *testing.T) {
			w := newWire()
			w.quotedBody = &body
			b := w.start(t)
			if e := b.selectFolder("INBOX", 777, false); e != nil {
				t.Fatal(e)
			}
			it, e := b.one(102, true)
			if e != nil {
				t.Fatal(e)
			}
			if string(it.raw) != body || it.uid != 102 || it.flags[`\deleted`] {
				t.Fatalf("wrong body or metadata: %#v", it)
			}
			header, err := b.one(102, false)
			if err != nil || string(header.raw) != body {
				t.Fatalf("quoted header: %#v, %v", header, err)
			}

		})
	}
}
func TestMissingFetchWarns(t *testing.T) {
	w := newWire()
	w.missingBody = true
	b := w.start(t)
	row, e := b.run(options("mail.list"), "")
	if e != nil {
		t.Fatal(e)
	}
	if len(row["results"].([]model.Row)) != 0 || !strings.Contains(row["warning"].(string), "unavailable") {
		t.Fatal(row)
	}
}
func TestInboxMoveCaseVariants(t *testing.T) {
	w := newWire()
	b := w.start(t)
	b.folder = "INBOX"
	for _, target := range []string{"INBOX", "inbox", "InBoX"} {
		if _, e := b.move(102, target); e == nil {
			t.Fatal("same inbox accepted", target)
		}
	}
	if containsCommand(w, "UID MOVE") {
		t.Fatal(w.commands)
	}
}
func TestDraftReviewDoesNotNeedMove(t *testing.T) {
	w := newWire()
	b := w.start(t)
	delete(b.caps, "MOVE")
	b.folder = "Saved Compositions"
	o := options("mail.drafts.send")
	o.Review = true
	o.ConfirmSend = func(model.Row) error { t.Fatal("review prompted send"); return nil }
	raw := []byte(strings.Replace(string(testRaw(102)), "Sender <sender@example.org>", testAccount, 1))
	it := item{uid: 102, flags: map[string]bool{`\draft`: true}, raw: raw}
	row, e := b.draftCommand(o, "", 102, it)
	if e != nil {
		t.Fatal(e)
	}
	if row["review"] != true {
		t.Fatal(row)
	}
	if containsCommand(w, "UID MOVE") || containsCommand(w, "APPEND") {
		t.Fatal(w.commands)
	}
}

func TestPartialResponseIntegrity(t *testing.T) {
	const prefix = `* ESEARCH (TAG "{tag}") UID`
	for _, tc := range []struct {
		reply string
		empty bool
	}{
		{prefix, true},
		{prefix + " PARTIAL (1:2 NIL)", true},
		{prefix + " COUNT 4", false},
		{prefix + " PARTIAL (1:2 bogus)", false},
		{prefix + " PARTIAL (1:3 11)", false},
		{`* ESEARCH (TAG "wrong") UID PARTIAL (1:2 11)`, false},
		{prefix + " PARTIAL (1:2 4)\r\n" + prefix + " PARTIAL (1:2 NIL)", false},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			w := newWire()
			w.searchReply = tc.reply
			b := w.start(t)
			ids, err := b.search([]string{"UNDELETED"}, 2, true, 0)
			if tc.empty && (err != nil || len(ids) != 0) || !tc.empty && err == nil {
				t.Fatal(ids, err)
			}
		})
	}
}

func TestEnabledCapabilitiesReplaceOldOnes(t *testing.T) {
	w := newWire()
	w.enabledCaps = "IMAP4rev1 PARTIAL UIDONLY MESSAGELIMIT=5"
	b := w.start(t)
	if b.caps["MOVE"] || b.limit != 5 {
		t.Fatal(b.caps, b.limit)
	}
}

func TestStatusTextIsNotALiteral(t *testing.T) {
	for _, text := range []string{"* OK ready {1}", "* NO response {12}", "* BYE closing {1}", "+ continue {33}", "Y000001 OK done {4}"} {
		c := client{reader: bufio.NewReader(strings.NewReader(text + "\r\n"))}
		r, err := c.read()
		if err != nil || r.text != text || len(r.literals) != 0 {
			t.Fatal(text, r, err)
		}
	}
}

func TestSplitSearchPreservesAllUIDs(t *testing.T) {
	w := newWire()
	w.caps = "IMAP4rev1"
	w.searchReply = "* SEARCH 101 102\r\n* SEARCH 103 104"
	b := w.start(t)
	got, err := b.search([]string{"UNDELETED"}, 4, true, 0)
	if err != nil || !reflect.DeepEqual(got, []uint32{101, 102, 103, 104}) {
		t.Fatal(got, err)
	}
}
func TestUnrelatedLiteralIsNotMessageBody(t *testing.T) {
	for _, reply := range []string{"* 1 FETCH (UID 101 FLAGS () X-OTHER {5}\r\nfake!)", "* 1 FETCH (UID 101 FLAGS () BODY[HEADER] {5}\r\nfake!)", "* 1 OTHER (UID 101 FLAGS () BODY[] {5}\r\nfake!)"} {
		w := newWire()
		w.fetchReply = reply
		b := w.start(t)
		items, _ := b.fetch([]uint32{101}, true)
		if len(items) != 0 {
			t.Fatal("accepted unrelated data", items)
		}
	}
}
func TestThreadLimits(t *testing.T) {
	w := newWire()
	b := w.start(t)
	o := options("mail.thread")
	o.Top = 1
	o.Conversation = "<test@example.test>"
	out, err := b.run(o, "")
	if err != nil || !strings.Contains(fmt.Sprint(out["warning"]), "--complete") {
		t.Fatal(out, err)
	}
	o.Conversation = "<café@example.test>"
	if _, err = b.run(o, ""); err == nil || !strings.Contains(err.Error(), "ASCII conversation") {
		t.Fatal(err)
	}
}

func TestDeltaAtSnapshotLimit(t *testing.T) {
	b := &box{account: testAccount, folder: "INBOX", validity: 7}
	old, current := map[uint32]uint8{}, map[uint32]uint8{}
	for u := uint32(1); u <= maxUIDs; u++ {
		old[u+1] = 0
		current[u] = 0
	}
	page, err := b.deltaChanges(old, current, 1)
	if err != nil || page["deltaComplete"] != false || page["results"].([]model.Row)[0]["removed"] != true {
		t.Fatal("expected removal before addition", err)
	}
	page, err = b.deltaChanges(old, current, 1)
	if err != nil || page["deltaComplete"] != true || len(old) != maxUIDs {
		t.Fatal("did not converge", err)
	}
}
