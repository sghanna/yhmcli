package message

// Copy to internal/message/zz_smtp_test.go, then:
//   go test -count=1 -run 'TestSMTPFinding' ./internal/message

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/sghanna/yhmcli/internal/model"
)

// fakeYahoo answers one TLS session. reply replaces the answer to a command;
// "END" is the answer after the message. perLine slows how fast it reads mail.
func fakeYahoo(t *testing.T, reply map[string]string, perLine time.Duration) {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: smtpHost}, DNSNames: []string{smtpHost}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, e := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, key)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	cert, _ := x509.ParseCertificate(der)
	pool.AddCert(cert)
	old := dialSMTP
	t.Cleanup(func() { dialSMTP = old })
	dialSMTP = func(timeout time.Duration) (net.Conn, error) {
		a, b := net.Pipe()
		srv := tls.Server(b, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
		go func() {
			defer b.Close()
			r := textproto.NewReader(bufio.NewReader(srv))
			say := func(s string) {
				if s == "CLOSE" {
					b.Close()
					return
				}
				_, _ = srv.Write([]byte(s + "\r\n"))
			}
			normal := map[string]string{"EHLO": "250-synthetic\r\n250 AUTH PLAIN", "AUTH": "235 ok", "MAIL": "250 ok", "RCPT": "250 ok", "DATA": "354 go", "END": "250 accepted", "QUIT": "221 bye"}
			for k, v := range reply {
				normal[k] = v
			}
			say("220 synthetic")
			for {
				line, e := r.ReadLine()
				if e != nil {
					return
				}
				verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
				say(normal[verb])
				if verb == "DATA" && strings.HasPrefix(normal[verb], "354") {
					for {
						l, e := r.ReadLine()
						if e != nil {
							return
						}
						time.Sleep(perLine)
						if l == "." {
							break
						}
					}
					say(normal["END"])
				}
			}
		}()
		return smtpTLSClient(a, &tls.Config{RootCAs: pool, ServerName: smtpHost}, timeout), nil
	}
}
func deliver(t *testing.T, timeout int, text string) error {
	o := &model.Options{Path: "mail.send", Account: account, To: []string{"to@example.org"}, Body: text, Timeout: timeout, ConfirmSend: func(model.Row) error { return nil }}
	_, e := Deliver(o, "synthetic", composeTest(t, o, nil))
	return e
}

// P: Yahoo clearly refuses the message, but the error says it may have been sent.
func TestSMTPFindingP(t *testing.T) {
	for name, reply := range map[string]map[string]string{
		"sender refused":            {"MAIL": "550 refused"},
		"temporary sender refusal":  {"MAIL": "450 try later"},
		"temporary data refusal":    {"DATA": "451 try later"},
		"temporary final refusal":   {"END": "451 try later"},
		"too large, before message": {"DATA": "552 too large"},
		"spam, after message":       {"END": "554 rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeYahoo(t, reply, 0)
			if e := deliver(t, 5, "Hi"); e == nil || strings.Contains(e.Error(), "uncertain") {
				t.Errorf("clear refusal reported as %v", e)
			}
		})
	}
}

// J: a steady but slow upload is cut off when the whole send passes --timeout.
func TestSMTPFindingJ(t *testing.T) {
	fakeYahoo(t, nil, 10*time.Millisecond)
	if e := deliver(t, 1, strings.Repeat("a line of text that keeps the upload moving along\n", 300)); e != nil {
		t.Errorf("data never stopped moving, but the send failed: %v", e)
	}
}

func TestSMTPFindingPLostReplyStaysUncertain(t *testing.T) {
	for _, stage := range []string{"MAIL", "RCPT", "DATA", "END"} {
		t.Run(stage, func(t *testing.T) {
			fakeYahoo(t, map[string]string{stage: "CLOSE"}, 0)
			o := &model.Options{Path: "mail.send", Account: account, To: []string{"to@example.org"}, Body: "Hello", Timeout: 1, ConfirmSend: func(model.Row) error { return nil }}
			_, e := Deliver(o, "synthetic", composeTest(t, o, nil))
			if e == nil || !strings.Contains(e.Error(), "uncertain") || o.Accepted {
				t.Fatalf("error=%v accepted=%v", e, o.Accepted)
			}
		})
	}
}

func TestSMTPFindingJIdleTimeout(t *testing.T) {
	for _, upload := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "write"}[upload], func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			c := &smtpIdleConn{Conn: a, timeout: 40 * time.Millisecond}
			var e error
			if upload {
				_, e = c.Write([]byte("x"))
			} else {
				_, e = c.Read(make([]byte, 1))
			}
			if e == nil {
				t.Fatal("stalled transport succeeded")
			}
		})
	}
}

func TestSMTPFindingJSlowUnderlyingWrite(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &smtpIdleConn{Conn: a, timeout: 100 * time.Millisecond}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 8; i++ {
			time.Sleep(30 * time.Millisecond)
			if _, e := io.ReadFull(b, make([]byte, 4096)); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	if _, e := c.Write(make([]byte, 8*4096)); e != nil {
		t.Fatal(e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}
