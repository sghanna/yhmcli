package mailbox

// Run these regression tests with go test -count=1 -run 'TestFinding' ./internal/mailbox

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sghanna/yhmcli/internal/model"
)

// oneReply logs in to a tiny server that answers every other command with body.
func oneReply(t *testing.T, timeout int, body func(cmd string) (string, time.Duration)) *box {
	t.Helper()
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		r := bufio.NewReader(b)
		_, _ = io.WriteString(b, "* OK ready\r\n")
		for {
			line, e := r.ReadString('\n')
			if e != nil {
				return
			}
			tag, cmd, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch {
			case strings.HasPrefix(cmd, "LOGIN"), cmd == "LOGOUT":
				_, _ = io.WriteString(b, tag+" OK done\r\n")
			case cmd == "CAPABILITY":
				_, _ = io.WriteString(b, "* CAPABILITY IMAP4rev1 MOVE UIDPLUS\r\n"+tag+" OK done\r\n")
			default:
				reply, pause := body(cmd)
				reply = strings.ReplaceAll(reply, "{tag}", tag)
				if pause == 0 {
					_, _ = io.WriteString(b, reply)
					continue
				}
				for len(reply) > 0 {
					n := min(1000, len(reply))
					if _, e := io.WriteString(b, reply[:n]); e != nil {
						return
					}
					reply = reply[n:]
					time.Sleep(pause)
				}
			}
		}
	}()
	c, e := newClient(a, timeout)
	if e != nil {
		t.Fatal(e)
	}
	x, e := login(c, testAccount, "synthetic")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	return x
}

// H: one folder with an unusual name stops delete and every draft command.
func TestFindingH(t *testing.T) {
	list := "* LIST (\\Trash) \"/\" \"Trash\"\r\n* LIST (\\Drafts) \"/\" \"Draft\"\r\n* LIST () \"/\" \"R&D\"\r\n{tag} OK done\r\n"
	b := oneReply(t, 2, func(string) (string, time.Duration) { return list, 0 })
	if _, e := b.special("trash"); e != nil {
		t.Errorf("Trash is listed with its role, but: %v", e)
	}
	if rows, e := b.folders(); e != nil {
		t.Errorf("folder list fails, %d rows: %v", len(rows), e)
	}
}

// J: a steady but slow download is cut off when one reply passes --timeout.
func TestFindingJDownload(t *testing.T) {
	raw := strings.Repeat("x", 30000)
	b := oneReply(t, 1, func(string) (string, time.Duration) {
		return "* 1 FETCH (UID 101 FLAGS () BODY[] {30000}\r\n" + raw + ")\r\n{tag} OK done\r\n", 60 * time.Millisecond
	})
	if _, e := b.fetch([]uint32{101}, true); e != nil {
		t.Errorf("data never stopped moving, but the read failed: %v", e)
	}
}

// P: a clear refusal to move or save is reported as uncertain.
func TestFindingPMove(t *testing.T) {
	b := oneReply(t, 2, func(string) (string, time.Duration) { return "{tag} NO [TRYCREATE] no such folder\r\n", 0 })
	b.folder, b.validity = "INBOX", 777
	if _, e := b.move(101, "Reciepts"); e == nil || strings.Contains(e.Error(), "uncertain") {
		t.Errorf("Yahoo refused the move, reported as: %v", e)
	}
}

func TestFindingPRefusalAndUncertain(t *testing.T) {
	for _, operation := range []string{"move", "append"} {
		for _, reply := range []string{"{tag} NO synthetic private refusal\r\n", "{tag} BAD synthetic private refusal\r\n", "{tag} WHAT malformed\r\n", ""} {
			t.Run(operation+reply, func(t *testing.T) {
				b := oneReply(t, 2, func(string) (string, time.Duration) { return reply, 0 })
				b.c.timeout = 30 * time.Millisecond
				b.c.conn.(*idleConn).timeout = b.c.timeout
				b.folder, b.validity = "INBOX", 777
				var e error
				if operation == "move" {
					_, e = b.move(101, "Receipts")
				} else {
					_, e = b.appendDraft("Draft", []byte("From: a@example.org\r\n\r\nHi"))
				}
				refused := strings.Contains(reply, " NO ") || strings.Contains(reply, " BAD ")
				if e == nil || strings.Contains(e.Error(), "uncertain") == refused || strings.Contains(e.Error(), "synthetic private") {
					t.Fatalf("refused=%v error=%v", refused, e)
				}
				if b.c.broken == refused {
					t.Fatalf("connection broken=%v after refused=%v", b.c.broken, refused)
				}
			})
		}
	}
}

func TestFindingHNeverTargetsUndecodableFolder(t *testing.T) {
	list := "* LIST (\\Trash) \"/\" \"R&D\"\r\n* LIST (\\Drafts) \"/\" \"Draft\"\r\n{tag} OK done\r\n"
	b := oneReply(t, 2, func(string) (string, time.Duration) { return list, 0 })
	if name, e := b.special("trash"); e == nil {
		t.Fatalf("unsafe target %q", name)
	}
	if name, e := b.special("drafts"); e != nil || name != "Draft" {
		t.Fatalf("valid drafts lost: %q %v", name, e)
	}
	rows, e := b.folders()
	if e != nil || len(rows) != 1 || rows[0]["id"] != "Draft" {
		t.Fatalf("rows %v error %v", rows, e)
	}
}

func TestFindingJIdleReadAndUpload(t *testing.T) {
	for _, upload := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "upload"}[upload], func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			c := &idleConn{Conn: a, timeout: 100 * time.Millisecond}
			done := make(chan error, 1)
			go func() {
				for i := 0; i < 8; i++ {
					time.Sleep(30 * time.Millisecond)
					var e error
					if upload {
						_, e = io.ReadFull(b, make([]byte, 4096))
					} else {
						_, e = b.Write([]byte("x"))
					}
					if e != nil {
						done <- e
						return
					}
				}
				done <- nil
			}()
			var e error
			if upload {
				_, e = c.Write(make([]byte, 8*4096))
			} else {
				_, e = io.ReadFull(c, make([]byte, 8))
			}
			if e != nil {
				t.Fatal(e)
			}
			if e = <-done; e != nil {
				t.Fatal(e)
			}
			start := time.Now()
			if _, e = c.Read(make([]byte, 1)); e == nil {
				t.Fatal("idle read succeeded")
			}
			if time.Since(start) > time.Second {
				t.Fatal("idle timeout not enforced")
			}
		})
	}
}

func TestFolderListReportsSkippedNames(t *testing.T) {
	for _, skipped := range []int{0, 1, 2} {
		list := "* LIST () \"/\" \"INBOX\"\r\n"
		if skipped > 0 {
			list += "* LIST () \"/\" \"R&D\"\r\n"
		}
		if skipped == 2 {
			list += "* LIST () \"/\" \"R&E\"\r\n"
		}
		b := oneReply(t, 2, func(string) (string, time.Duration) { return list + "{tag} OK done\r\n", 0 })
		r, err := b.folderCommand(&model.Options{Path: "mail.folders.list"})
		if err != nil || len(r["results"].([]model.Row)) != 1 {
			t.Fatal(r, err)
		}
		if skipped > 0 {
			w, _ := r["warning"].(string)
			if !strings.Contains(w, []string{"", "one folder", "2 folders"}[skipped]) || strings.Contains(w, "R&") {
				t.Fatalf("expected skipped count without folder names: %v", r)
			}
		} else if r["warning"] != nil {
			t.Fatalf("unexpected warning: %v", r)
		}
	}
}
