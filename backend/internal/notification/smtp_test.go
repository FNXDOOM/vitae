package notification

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"mime"
	"net"
	"strings"
	"testing"
	"time"
)

const (
	smtpFrom   = "dossier@example.test"
	smtpTo     = "me@example.test"
	smtpUser   = "fixture-user"
	smtpSecret = "fixture-pass"
)

// smtpOptions steers the synthetic loopback SMTP server.
type smtpOptions struct {
	advertiseSTARTTLS bool
	failAuth          bool
	rejectRcpt        bool
	dataReply         string        // reply after the terminating dot; empty means 250
	dropAfterData     bool          // close the connection instead of replying
	stallAfterData    time.Duration // wait before replying after the dot
}

// smtpSession is written only by the server goroutine and read by the test
// after done is closed.
type smtpSession struct {
	commands []string
	auth     string
	data     string
	tls      bool
	gotData  bool
}

type fakeSMTP struct {
	t    *testing.T
	ln   net.Listener
	fix  tlsFixture
	opts smtpOptions
	done chan struct{}
	sess smtpSession
}

// startFakeSMTP serves exactly one SMTP session on a loopback listener.
func startFakeSMTP(t *testing.T, implicit bool, opts smtpOptions) *fakeSMTP {
	t.Helper()
	fix := newTLSFixture(t)
	var ln net.Listener
	var err error
	if implicit {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{fix.cert}})
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{t: t, ln: ln, fix: fix, opts: opts, done: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	go f.accept(implicit)
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) accept(implicit bool) {
	conn, err := f.ln.Accept()
	if err != nil {
		return
	}
	defer close(f.done)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	f.serve(conn, implicit)
}

func (f *fakeSMTP) wait() {
	f.t.Helper()
	select {
	case <-f.done:
	case <-time.After(5 * time.Second):
		f.t.Fatal("synthetic SMTP session did not finish")
	}
}

func (s *smtpSession) hasCommand(prefix string) bool {
	for _, command := range s.commands {
		if strings.HasPrefix(command, prefix) {
			return true
		}
	}
	return false
}

func (f *fakeSMTP) serve(conn net.Conn, tlsOn bool) {
	sess := &f.sess
	sess.tls = tlsOn
	reader := bufio.NewReader(conn)
	reply := func(text string) bool {
		_, err := conn.Write([]byte(text + "\r\n"))
		return err == nil
	}
	if !reply("220 fixture ESMTP") {
		return
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		command, _, _ := strings.Cut(line, " ")
		sess.commands = append(sess.commands, line)
		switch {
		case strings.EqualFold(command, "EHLO"):
			switch {
			case tlsOn:
				reply("250-fixture")
				reply("250 AUTH PLAIN")
			case f.opts.advertiseSTARTTLS:
				reply("250-fixture")
				reply("250 STARTTLS")
			default:
				reply("250 fixture")
			}
		case strings.EqualFold(command, "HELO"):
			reply("250 fixture")
		case strings.EqualFold(command, "STARTTLS"):
			if tlsOn || !f.opts.advertiseSTARTTLS {
				reply("454 4.7.0 TLS not available")
				continue
			}
			if !reply("220 2.0.0 ready for TLS") {
				return
			}
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{f.fix.cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			reader = bufio.NewReader(conn)
			tlsOn = true
			sess.tls = true
		case strings.EqualFold(command, "AUTH"):
			fields := strings.Fields(line)
			if len(fields) == 3 && strings.EqualFold(fields[1], "PLAIN") {
				sess.auth = fields[2]
			}
			decoded, decodeErr := base64.StdEncoding.DecodeString(sess.auth)
			if !f.opts.failAuth && decodeErr == nil && string(decoded) == "\x00"+smtpUser+"\x00"+smtpSecret {
				reply("235 2.7.0 authentication successful")
			} else {
				reply("535 5.7.8 authentication credentials invalid")
			}
		case strings.EqualFold(command, "MAIL"):
			reply("250 2.1.0 ok")
		case strings.EqualFold(command, "RCPT"):
			if f.opts.rejectRcpt {
				reply("550 5.1.1 mailbox unavailable")
			} else {
				reply("250 2.1.5 ok")
			}
		case strings.EqualFold(command, "DATA"):
			if !reply("354 end data with <CR><LF>.<CR><LF>") {
				return
			}
			var data strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if dataLine == ".\r\n" || dataLine == ".\n" {
					break
				}
				data.WriteString(dataLine)
			}
			sess.data = data.String()
			sess.gotData = true
			if f.opts.dropAfterData {
				return
			}
			if f.opts.stallAfterData > 0 {
				time.Sleep(f.opts.stallAfterData)
			}
			if f.opts.dataReply != "" {
				reply(f.opts.dataReply)
			} else {
				reply("250 2.0.0 queued as fixture")
			}
		case strings.EqualFold(command, "QUIT"):
			reply("221 2.0.0 bye")
			return
		default:
			reply("250 2.0.0 ok")
		}
	}
}

func emailTarget(port int) Target {
	return Target{Kind: "EMAIL", Host: "127.0.0.1", Port: port, User: smtpUser, Secret: smtpSecret, From: smtpFrom, To: smtpTo}
}

func TestImplicitTLSPortSelection(t *testing.T) {
	if !implicitTLS(465) {
		t.Error("port 465 must use implicit TLS")
	}
	for _, port := range []int{25, 587, 2525, 1025, 0} {
		if implicitTLS(port) {
			t.Errorf("port %d must require STARTTLS", port)
		}
	}
}

func TestSMTPSuccessWithSTARTTLS(t *testing.T) {
	f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true})
	link := "https://app.example/jobs/9"
	msg := Message{
		Event: "application.created",
		Title: "New application: Héllo <world> & 書",
		Text:  "First line\nSecond line",
		Link:  &link,
		At:    "2026-03-04T05:06:07Z",
		Data:  map[string]bool{"application.created": true},
	}
	if got := fixtureSender(f.fix).Send(context.Background(), emailTarget(f.port()), msg); got != StatusSent {
		t.Fatalf("Send = %q, want SENT", got)
	}
	f.wait()
	session := f.sess
	if !session.tls {
		t.Fatal("session did not upgrade to TLS")
	}

	wantPrefixes := []string{
		"EHLO ",
		"STARTTLS",
		"EHLO ",
		"AUTH PLAIN ",
		"MAIL FROM:<" + smtpFrom + ">",
		"RCPT TO:<" + smtpTo + ">",
		"DATA",
	}
	if len(session.commands) != len(wantPrefixes) {
		t.Fatalf("commands = %q, want %q", session.commands, wantPrefixes)
	}
	for i, prefix := range wantPrefixes {
		if !strings.HasPrefix(session.commands[i], prefix) {
			t.Errorf("command %d = %q, want prefix %q", i, session.commands[i], prefix)
		}
	}
	decodedAuth, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(session.commands[3], "AUTH PLAIN "))
	if err != nil || string(decodedAuth) != "\x00"+smtpUser+"\x00"+smtpSecret {
		t.Errorf("AUTH PLAIN payload = %q, %v", decodedAuth, err)
	}
	if !session.gotData {
		t.Fatal("server received no message data")
	}

	head, encodedBody, ok := strings.Cut(session.data, "\r\n\r\n")
	if !ok {
		t.Fatalf("message has no header/body separator: %q", session.data)
	}
	headers := strings.Split(head, "\r\n")
	if headers[0] != "From: "+smtpFrom || headers[1] != "To: "+smtpTo {
		t.Errorf("envelope headers = %q", headers[:2])
	}
	if !strings.Contains(head, "\r\nX-Dossier-Event: application.created\r\n") {
		t.Errorf("missing event header in %q", head)
	}
	var subject string
	for _, line := range headers {
		if strings.HasPrefix(line, "Subject: ") {
			subject = strings.TrimPrefix(line, "Subject: ")
		}
		if strings.HasPrefix(line, "Bcc:") {
			t.Errorf("unexpected injected header line %q", line)
		}
	}
	decodedSubject, err := new(mime.WordDecoder).DecodeHeader(subject)
	if err != nil || decodedSubject != msg.Title {
		t.Errorf("decoded subject = %q, %v; want %q", decodedSubject, err, msg.Title)
	}

	for _, line := range strings.Split(strings.TrimSuffix(encodedBody, "\r\n"), "\r\n") {
		if len(line) > 76 {
			t.Errorf("base64 line is %d characters, want at most 76", len(line))
		}
	}
	bodyBytes, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encodedBody, "\r\n", ""))
	if err != nil {
		t.Fatalf("body is not base64: %v", err)
	}
	const wantBody = "First line\r\nSecond line\r\n\r\nhttps://app.example/jobs/9"
	if string(bodyBytes) != wantBody {
		t.Errorf("body = %q, want %q", bodyBytes, wantBody)
	}
}

func TestSMTPSuccessWithoutAuth(t *testing.T) {
	f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true})
	target := emailTarget(f.port())
	target.User, target.Secret = "", ""
	msg := Message{Event: "test", Title: "Plain subject", Text: "Hello <world> & goodbye"}
	if got := fixtureSender(f.fix).Send(context.Background(), target, msg); got != StatusSent {
		t.Fatalf("Send = %q, want SENT", got)
	}
	f.wait()
	session := f.sess
	if !session.tls || !session.gotData {
		t.Fatalf("tls = %v, gotData = %v", session.tls, session.gotData)
	}
	if session.hasCommand("AUTH") {
		t.Errorf("unexpected AUTH command in %q", session.commands)
	}
	head, encodedBody, ok := strings.Cut(session.data, "\r\n\r\n")
	if !ok || !strings.Contains(head, "\r\nSubject: Plain subject\r\n") {
		t.Errorf("unexpected message head %q", head)
	}
	bodyBytes, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encodedBody, "\r\n", ""))
	if err != nil || string(bodyBytes) != "Hello <world> & goodbye" {
		t.Errorf("body = %q, %v", bodyBytes, err)
	}
}

func TestSMTPRequiresSTARTTLS(t *testing.T) {
	f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: false})
	if got := fixtureSender(f.fix).Send(context.Background(), emailTarget(f.port()), Message{Event: "test", Title: "t", Text: "x"}); got != StatusFailed {
		t.Fatalf("Send = %q, want FAILED", got)
	}
	f.wait()
	session := f.sess
	if session.tls {
		t.Error("session reported TLS without STARTTLS")
	}
	for _, prefix := range []string{"STARTTLS", "AUTH", "MAIL", "RCPT", "DATA"} {
		if session.hasCommand(prefix) {
			t.Errorf("server saw %s after refusing STARTTLS: %q", prefix, session.commands)
		}
	}
}

func TestSMTPRejectsUntrustedCertificate(t *testing.T) {
	senders := map[string]Sender{
		"system roots":          {},
		"insecure flag ignored": {TLSConfig: &tls.Config{InsecureSkipVerify: true}},
	}
	for name, sender := range senders {
		t.Run(name, func(t *testing.T) {
			f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true})
			if got := sender.Send(context.Background(), emailTarget(f.port()), Message{Event: "test", Title: "t", Text: "x"}); got != StatusFailed {
				t.Fatalf("Send = %q, want FAILED", got)
			}
			f.wait()
			session := f.sess
			if session.tls {
				t.Error("session completed TLS despite untrusted certificate")
			}
			for _, prefix := range []string{"AUTH", "MAIL", "RCPT", "DATA"} {
				if session.hasCommand(prefix) {
					t.Errorf("server saw %s after failed verification: %q", prefix, session.commands)
				}
			}
		})
	}
}

func TestSMTPRejections(t *testing.T) {
	cases := []struct {
		name       string
		opts       smtpOptions
		wantTLS    bool
		wantRcpt   bool
		wantData   bool
		wantPrefix string
	}{
		{"auth refused", smtpOptions{advertiseSTARTTLS: true, failAuth: true}, true, false, false, "AUTH PLAIN "},
		{"recipient refused", smtpOptions{advertiseSTARTTLS: true, rejectRcpt: true}, true, true, false, "RCPT TO:"},
		{"data refused", smtpOptions{advertiseSTARTTLS: true, dataReply: "554 5.6.0 message rejected"}, true, true, true, "DATA"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeSMTP(t, false, tc.opts)
			if got := fixtureSender(f.fix).Send(context.Background(), emailTarget(f.port()), Message{Event: "test", Title: "t", Text: "x"}); got != StatusFailed {
				t.Fatalf("Send = %q, want FAILED", got)
			}
			f.wait()
			session := f.sess
			if session.tls != tc.wantTLS || session.hasCommand("RCPT") != tc.wantRcpt || session.gotData != tc.wantData {
				t.Fatalf("session tls=%v rcpt=%v data=%v, want %v %v %v", session.tls, session.hasCommand("RCPT"), session.gotData, tc.wantTLS, tc.wantRcpt, tc.wantData)
			}
			if !session.hasCommand(tc.wantPrefix) {
				t.Errorf("expected a %q command, got %q", tc.wantPrefix, session.commands)
			}
			switch tc.name {
			case "auth refused":
				if session.hasCommand("MAIL") {
					t.Errorf("MAIL sent after refused auth: %q", session.commands)
				}
			case "recipient refused":
				if session.hasCommand("DATA") {
					t.Errorf("DATA sent after refused recipient: %q", session.commands)
				}
			}
		})
	}
}

func TestSMTPAmbiguousAfterMessageAccepted(t *testing.T) {
	t.Run("connection dropped after the dot", func(t *testing.T) {
		f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true, dropAfterData: true})
		if got := fixtureSender(f.fix).Send(context.Background(), emailTarget(f.port()), Message{Event: "test", Title: "t", Text: "x"}); got != StatusUnknown {
			t.Fatalf("Send = %q, want UNKNOWN", got)
		}
		f.wait()
		if !f.sess.gotData {
			t.Fatal("server never received the message body")
		}
	})

	t.Run("timeout waiting for the final reply", func(t *testing.T) {
		f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true, stallAfterData: 400 * time.Millisecond})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if got := fixtureSender(f.fix).Send(ctx, emailTarget(f.port()), Message{Event: "test", Title: "t", Text: "x"}); got != StatusUnknown {
			t.Fatalf("Send = %q, want UNKNOWN", got)
		}
		f.wait()
		if !f.sess.gotData {
			t.Fatal("server never received the message body")
		}
	})
}

func TestSMTPImplicitTLS(t *testing.T) {
	f := startFakeSMTP(t, true, smtpOptions{})
	link := "https://app.example/1"
	msg := Message{Event: "test", Title: "T", Text: "Body", Link: &link}
	target := emailTarget(465)
	data, ok := composeEmail(target, msg, time.Now().UTC())
	if !ok {
		t.Fatal("composeEmail failed")
	}
	got := fixtureSender(f.fix).deliverSMTP(context.Background(), f.ln.Addr().String(), target, data, implicitTLS(target.Port))
	if got != StatusSent {
		t.Fatalf("deliverSMTP = %q, want SENT", got)
	}
	f.wait()
	session := f.sess
	if !session.tls {
		t.Fatal("implicit TLS session was not encrypted")
	}
	for _, prefix := range []string{"EHLO ", "AUTH PLAIN ", "MAIL FROM:<" + smtpFrom + ">", "RCPT TO:<" + smtpTo + ">", "DATA"} {
		if !session.hasCommand(prefix) {
			t.Errorf("missing %q command in %q", prefix, session.commands)
		}
	}
	if session.hasCommand("STARTTLS") {
		t.Errorf("implicit TLS must not send STARTTLS: %q", session.commands)
	}
	if !session.gotData {
		t.Fatal("server received no message data")
	}
}

func TestSMTPImplicitTLSRejectsUntrustedCertificate(t *testing.T) {
	f := startFakeSMTP(t, true, smtpOptions{})
	target := emailTarget(465)
	data, _ := composeEmail(target, Message{Event: "test", Title: "T", Text: "Body"}, time.Now().UTC())
	got := (Sender{TLSConfig: &tls.Config{InsecureSkipVerify: true}}).deliverSMTP(context.Background(), f.ln.Addr().String(), target, data, true)
	if got != StatusFailed {
		t.Fatalf("deliverSMTP = %q, want FAILED", got)
	}
	f.wait()
	if f.sess.hasCommand("AUTH") || f.sess.hasCommand("MAIL") {
		t.Fatalf("credentials or message sent over untrusted TLS: %q", f.sess.commands)
	}
}

func TestSMTPDialFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if got := (Sender{}).Send(context.Background(), emailTarget(port), Message{Event: "test", Title: "t", Text: "x"}); got != StatusFailed {
		t.Fatalf("Send = %q, want FAILED", got)
	}
}

func TestSMTPDoesNotConnectForInvalidEnvelope(t *testing.T) {
	f := startFakeSMTP(t, false, smtpOptions{advertiseSTARTTLS: true})
	target := emailTarget(f.port())
	target.From = "dossier@example.test\r\nBcc: evil@example.test"
	if got := fixtureSender(f.fix).Send(context.Background(), target, Message{Event: "test", Title: "t", Text: "x"}); got != StatusFailed {
		t.Fatalf("Send = %q, want FAILED", got)
	}
	select {
	case <-f.done:
		t.Fatal("synthetic SMTP server accepted a connection for an invalid envelope")
	case <-time.After(60 * time.Millisecond):
	}
}

func TestComposeEmailSanitisesSubjectAndWrapsBody(t *testing.T) {
	title := "Line1\r\nBcc: evil@example.test 書"
	long := strings.Repeat("abcdefghij", 30) // more than 76 base64 characters
	data, ok := composeEmail(Target{From: smtpFrom, To: smtpTo}, Message{Event: "test", Title: title, Text: long}, time.Now().UTC())
	if !ok {
		t.Fatal("composeEmail failed")
	}
	head, encodedBody, found := strings.Cut(string(data), "\r\n\r\n")
	if !found {
		t.Fatal("missing header separator")
	}
	var subject string
	for _, line := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(line, "Bcc:") {
			t.Fatalf("header injection survived: %q", line)
		}
		if strings.HasPrefix(line, "Subject: ") {
			subject = strings.TrimPrefix(line, "Subject: ")
		}
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(subject)
	if err != nil || decoded != "Line1  Bcc: evil@example.test 書" {
		t.Errorf("decoded subject = %q, %v", decoded, err)
	}
	lines := strings.Split(strings.TrimSuffix(encodedBody, "\r\n"), "\r\n")
	if len(lines) < 2 {
		t.Fatalf("long body was not wrapped: %q", encodedBody)
	}
	for _, line := range lines {
		if len(line) > 76 {
			t.Errorf("base64 line is %d characters, want at most 76", len(line))
		}
	}
	decodedBody, err := base64.StdEncoding.DecodeString(strings.Join(lines, ""))
	if err != nil || string(decodedBody) != long {
		t.Errorf("body round trip failed: %v", err)
	}
}
