package message

import (
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/sghanna/yhmcli/internal/model"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"time"
)

const smtpHost = "smtp.mail.yahoo.com"

// dialSMTP is private so synthetic tests can substitute an in-memory connection.
var dialSMTP = func(timeout time.Duration) (net.Conn, error) {
	return tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", smtpHost+":465", &tls.Config{ServerName: smtpHost, MinVersion: tls.VersionTLS12})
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
	_ = conn.SetDeadline(time.Now().Add(timeout))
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
	uncertain := errors.New("SMTP outcome uncertain. Check Sent before retrying")
	if e = client.Mail(o.Account); e != nil {
		return nil, uncertain
	}
	refused := 0
	for _, r := range recipients {
		if e = client.Rcpt(r); e != nil {
			var response *textproto.Error
			if errors.As(e, &response) && response.Code >= 400 && response.Code < 600 {
				refused++
				continue
			}
			return nil, uncertain
		}
	}
	if refused == len(recipients) {
		return nil, errors.New("Yahoo rejected all recipients")
	}
	w, e := client.Data()
	if e != nil {
		return nil, uncertain
	}
	if _, e = w.Write(payload); e != nil {
		return nil, uncertain
	}
	if e = w.Close(); e != nil {
		return nil, uncertain
	}
	o.Accepted = true
	_ = client.Quit()
	if refused > 0 {
		return nil, fmt.Errorf("Partial delivery. Yahoo refused %d recipient(s). Check Sent before retrying", refused)
	}
	return model.Row{"status": "accepted", "internetMessageId": p.h.Get("Message-ID")}, nil
}
