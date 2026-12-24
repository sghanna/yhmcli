package message

import (
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/sghanna/yhmcli/internal/model"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"time"
)

const smtpHost = "smtp.mail.yahoo.com"

// dialSMTP is private so synthetic tests can substitute an in-memory connection.
var dialSMTP = func(timeout time.Duration) (net.Conn, error) {
	raw, err := (&net.Dialer{Timeout: timeout}).Dial("tcp", smtpHost+":465")
	if err != nil {
		return nil, err
	}
	conn := smtpTLSClient(raw, &tls.Config{ServerName: smtpHost, MinVersion: tls.VersionTLS12}, timeout)
	if err = conn.Handshake(); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}

func smtpTLSClient(conn net.Conn, config *tls.Config, timeout time.Duration) *tls.Conn {
	return tls.Client(&smtpIdleConn{Conn: conn, timeout: timeout}, config)
}

// Keep the wrapper below TLS so net/smtp can verify the TLS session before AUTH.
type smtpIdleConn struct {
	net.Conn
	timeout time.Duration
}

func (c *smtpIdleConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	return c.Conn.Read(p)
}
func (c *smtpIdleConn) Write(p []byte) (int, error) {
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
func smtpOutcome(err error) error {
	var response *textproto.Error
	if errors.As(err, &response) && response.Code >= 400 && response.Code < 600 {
		return errors.New("Yahoo SMTP refused the message. Check the sender, recipients and message limits")
	}
	return errors.New("SMTP outcome uncertain. Check Sent before retrying")
}

func envelope(p *part) ([]string, error) {
	values := []string{}
	for _, key := range []string{"To", "Cc", "Bcc"} {
		v := p.h.Values(key)
		if len(v) > 1 {
			return nil, errors.New("Ambiguous recipient headers. Review the draft in Yahoo")
		}
		values = append(values, v...)
	}
	a, e := ValidateAddresses(values)
	if e != nil {
		return nil, e
	}
	if len(a) == 0 {
		return nil, errors.New("At least one recipient is required")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range a {
		p, _ := mail.ParseAddress(v)
		if !seen[addressKey(p.Address)] {
			seen[addressKey(p.Address)] = true
			out = append(out, mailboxAddress(p))
		}
	}
	return out, nil
}
func Deliver(o *model.Options, secret string, raw []byte) (model.Row, error) {
	p, e := parse(raw)
	if e != nil {
		return nil, e
	}
	if e = senderValid(p, o.Account); e != nil {
		return nil, e
	}
	recipients, e := envelope(p)
	if e != nil {
		return nil, e
	}
	names := []string{}
	for _, a := range attachments(p) {
		names = append(names, a.meta["name"].(string))
	}
	review := model.Row{"review": true, "account": o.Account, "recipients": recipients, "subject": decode(p.h.Get("Subject")), "body": body(p, "text"), "attachments": names}
	if o.Review {
		return review, nil
	}
	if o.NoSend || o.NoWrite {
		return nil, errors.New("Delivery blocked by --no-send or --no-write")
	}
	if o.ConfirmSend == nil {
		return nil, errors.New("Send confirmation is required")
	}
	if e = o.ConfirmSend(review); e != nil {
		return nil, e
	}
	stripBlind(p)
	payload, e := p.checkedWire()
	if e != nil {
		return nil, e
	}
	timeout := time.Duration(o.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	conn, e := dialSMTP(timeout)
	if e != nil {
		return nil, errors.New("Unable to connect to Yahoo SMTP")
	}
	defer conn.Close()
	client, e := smtp.NewClient(conn, smtpHost)
	if e != nil {
		return nil, errors.New("Unable to start Yahoo SMTP session")
	}
	defer client.Close()
	if e = client.Hello("[127.0.0.1]"); e != nil {
		return nil, errors.New("Unable to start Yahoo SMTP session")
	}
	if e = client.Auth(smtp.PlainAuth("", o.Account, secret, smtpHost)); e != nil {
		return nil, errors.New("Yahoo SMTP login failed. Check the Yahoo app password")
	}
	if e = client.Mail(o.Account); e != nil {
		return nil, smtpOutcome(e)
	}
	refused := 0
	for _, r := range recipients {
		if e = client.Rcpt(r); e != nil {
			var response *textproto.Error
			if errors.As(e, &response) && response.Code >= 400 && response.Code < 600 {
				refused++
				continue
			}
			return nil, smtpOutcome(e)
		}
	}
	if refused == len(recipients) {
		return nil, errors.New("Yahoo rejected all recipients")
	}
	w, e := client.Data()
	if e != nil {
		return nil, smtpOutcome(e)
	}
	if _, e = w.Write(payload); e != nil {
		return nil, smtpOutcome(e)
	}
	if e = w.Close(); e != nil {
		return nil, smtpOutcome(e)
	}
	o.Accepted = true
	_ = client.Quit()
	if refused > 0 {
		return nil, fmt.Errorf("Partial delivery. Yahoo refused %d recipient(s). Check Sent before retrying", refused)
	}
	return model.Row{"status": "accepted", "internetMessageId": p.h.Get("Message-ID")}, nil
}
