// Package mailbox implements Yahoo IMAP operations using UIDs exclusively.
package mailbox

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const imapHost = "imap.mail.yahoo.com"
const smtpHost = "smtp.mail.yahoo.com"
const maxLiteral = 100 << 20
const maxResponse = 256 << 20

// No server response or credentials are included in errors.
var errTransport = errors.New("Yahoo IMAP connection failed or timed out.")

type refusalError struct{ operation string }

func (e *refusalError) Error() string {
	return fmt.Sprintf("Yahoo rejected %s. Check the folder and server limits.", e.operation)
}

// idleConn refreshes the inactivity deadline on each underlying I/O operation.
// Bounded writes let large uploads refresh the deadline as progress is made.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c *idleConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	return c.Conn.Read(p)
}
func (c *idleConn) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.timeout))
		n, err := c.Conn.Write(p[:min(len(p), 4096)])
		total += n
		p = p[n:]
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

type response struct {
	text     string
	literals [][]byte
}
type client struct {
	conn    net.Conn
	reader  *bufio.Reader
	tag     int
	broken  bool
	timeout time.Duration
}

func tlsDial(host string, port int, timeout int) (*tls.Conn, error) {
	if timeout <= 0 {
		timeout = 30
	}
	d := &net.Dialer{Timeout: time.Duration(timeout) * time.Second}
	raw, err := d.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, errors.New("Yahoo TLS connection failed. Check connectivity and system certificates.")
	}
	c := tls.Client(&idleConn{Conn: raw, timeout: time.Duration(timeout) * time.Second}, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	err = c.Handshake()
	if err != nil {
		raw.Close()
		return nil, errors.New("Yahoo TLS connection failed. Check connectivity and system certificates.")
	}
	return c, nil
}
func newClient(conn net.Conn, timeout int) (*client, error) {
	if timeout <= 0 {
		timeout = 30
	}
	conn = &idleConn{Conn: conn, timeout: time.Duration(timeout) * time.Second}
	c := &client{conn: conn, reader: bufio.NewReader(conn), timeout: time.Duration(timeout) * time.Second}
	c.deadline()
	r, e := c.read()
	if e != nil || !strings.HasPrefix(strings.ToUpper(r.text), "* OK") {
		conn.Close()
		return nil, errTransport
	}
	return c, nil
}
func (c *client) deadline() { _ = c.conn.SetDeadline(time.Now().Add(c.timeout)) }

var literalEnd = regexp.MustCompile(`\{([0-9]+)\+?\}$`)

func (c *client) line() (string, error) {
	var out []byte
	for {
		p, more, e := c.reader.ReadLine()
		if e != nil {
			return "", errTransport
		}
		if len(out)+len(p) > 1<<20 {
			return "", errors.New("IMAP response line exceeds 1 MiB. For mail list or search, narrow the date range.")
		}
		out = append(out, p...)
		if !more {
			return string(out), nil
		}
	}
}
func (c *client) read() (response, error) {
	line, e := c.line()
	if e != nil {
		return response{}, e
	}
	r := response{text: line}
	// Status and continuation text can end with braces without
	// introducing a literal. Only untagged data may carry one.
	if !strings.HasPrefix(line, "* ") {
		return r, nil
	}
	kind, _, _ := strings.Cut(line[2:], " ")
	switch strings.ToUpper(kind) {
	case "OK", "NO", "BAD", "BYE", "PREAUTH":
		return r, nil
	}
	total := len(line)
	for {
		m := literalEnd.FindStringSubmatch(line)
		if m == nil {
			break
		}
		n, e := strconv.Atoi(m[1])
		if e != nil || n > maxLiteral || n < 0 || total+n > maxResponse {
			return response{}, errors.New("IMAP message exceeds the safety limit.")
		}
		raw := make([]byte, n)
		if _, e = io.ReadFull(c.reader, raw); e != nil {
			return response{}, errTransport
		}
		r.literals = append(r.literals, raw)
		line, e = c.line()
		if e != nil {
			return response{}, e
		}
		r.text += " " + line
		total += n + len(line)
	}
	return r, nil
}
func (c *client) tagName() string { return fmt.Sprintf("Y%06d", c.tag) }

func (c *client) command(operation, command string, literal []byte) ([]response, error) {
	// A timeout or malformed response may leave unread bytes. Only the
	// matching tagged completion makes it safe to start another command.
	if c.broken {
		return nil, errTransport
	}
	c.broken = true
	c.deadline()
	c.tag++
	tag := c.tagName()
	line := tag + " " + command
	if literal != nil {
		line += fmt.Sprintf(" {%d}", len(literal))
	}
	if _, e := io.WriteString(c.conn, line+"\r\n"); e != nil {
		return nil, errTransport
	}
	var rows []response
	total := 0
	sent := literal == nil
	for {
		r, e := c.read()
		if e != nil {
			return nil, e
		}
		total += len(r.text)
		for _, l := range r.literals {
			total += len(l)
		}
		if total > maxResponse {
			return nil, errors.New("IMAP response exceeds the safety limit.")
		}
		if strings.HasPrefix(r.text, "+") {
			if sent {
				return nil, errors.New("Unexpected IMAP continuation.")
			}
			if _, e = c.conn.Write(literal); e != nil {
				return nil, errTransport
			}
			if _, e = io.WriteString(c.conn, "\r\n"); e != nil {
				return nil, errTransport
			}
			sent = true
			continue
		}
		if strings.HasPrefix(r.text, tag+" ") {
			parts := strings.Fields(r.text)
			if len(parts) >= 2 && (strings.EqualFold(parts[1], "OK") || strings.EqualFold(parts[1], "NO") || strings.EqualFold(parts[1], "BAD")) {
				c.broken = false
			}
			if len(parts) >= 2 && (strings.EqualFold(parts[1], "NO") || strings.EqualFold(parts[1], "BAD")) {
				return nil, &refusalError{operation: operation}
			}
			if len(parts) < 2 || !strings.EqualFold(parts[1], "OK") {
				return nil, errTransport
			}
			rows = append(rows, r)
			return rows, nil
		}
		if strings.HasPrefix(strings.ToUpper(r.text), "* BYE") && command != "LOGOUT" {
			return nil, errTransport
		}
		if !strings.HasPrefix(r.text, "* ") {
			return nil, errors.New("Unexpected IMAP response.")
		}
		rows = append(rows, r)
	}
}
func (c *client) close() { _, _ = c.command("logout", "LOGOUT", nil); _ = c.conn.Close() }
func quote(s string) (string, error) {
	if s == "" {
		return "", errors.New("Empty values and control characters are invalid in IMAP arguments.")
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return "", errors.New("Empty values and control characters are invalid in IMAP arguments.")
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}

// Doctor checks TLS and advertised capabilities without authentication.
func Doctor(timeout int) (map[string]any, error) {
	conn, e := tlsDial(imapHost, 993, timeout)
	if e != nil {
		return nil, e
	}
	c, e := newClient(conn, timeout)
	if e != nil {
		return nil, e
	}
	defer c.close()
	rows, e := c.command("capabilities", "CAPABILITY", nil)
	if e != nil {
		return nil, e
	}
	caps := capabilities(rows)
	selected := []string{}
	for _, cap := range []string{"MOVE", "PARTIAL", "SPECIAL-USE", "UIDONLY", "UIDPLUS"} {
		if caps[cap] {
			selected = append(selected, cap)
		}
	}
	smtp, e := tlsDial(smtpHost, 465, timeout)
	if e != nil {
		return nil, e
	}
	defer smtp.Close()
	d := time.Duration(timeout) * time.Second
	if d <= 0 {
		d = 30 * time.Second
	}
	_ = smtp.SetDeadline(time.Now().Add(d))
	tp := textproto.NewConn(smtp)
	if _, _, e = tp.ReadResponse(220); e != nil {
		return nil, errors.New("Yahoo SMTP greeting failed.")
	}
	if e = tp.PrintfLine("EHLO [127.0.0.1]"); e != nil {
		return nil, errors.New("Yahoo SMTP check failed.")
	}
	_, msg, e := tp.ReadResponse(250)
	if e != nil {
		return nil, errors.New("Yahoo SMTP check failed.")
	}
	auth := false
	for _, line := range strings.Split(msg, "\n") {
		if strings.HasPrefix(strings.ToUpper(line), "AUTH ") {
			auth = true
		}
	}
	if !auth {
		return nil, errors.New("Yahoo SMTP did not advertise authentication.")
	}
	_ = tp.PrintfLine("QUIT")
	return map[string]any{"imap": imapHost, "imapTLS": tls.VersionName(conn.ConnectionState().Version), "smtp": smtpHost, "smtpTLS": tls.VersionName(smtp.ConnectionState().Version), "capabilities": selected, "authenticated": false}, nil
}
