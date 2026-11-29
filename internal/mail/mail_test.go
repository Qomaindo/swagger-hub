package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

	"swagger-hub/internal/config"
)

func TestBuildRefusesHeaderInjection(t *testing.T) {
	from := &mail.Address{Name: "Swagger Hub", Address: "no-reply@example.com"}
	for _, m := range []Message{
		{To: "a@example.com\r\nBcc: evil@example.com", Subject: "x", Text: "x"},
		{To: "a@example.com", Subject: "Hi\nBcc: evil@example.com", Text: "x"},
		{To: "not an address", Subject: "x", Text: "x"},
	} {
		if _, err := Build(from, m, time.Now()); err == nil {
			t.Errorf("accepted %+v", m)
		}
	}

	msg, err := Build(from, Message{To: "Ana <ana@example.com>", Subject: "Atur ulang kata sandi ✓", Text: "Line one\nhttps://hub.example.com/reset-password#token=abc"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(msg)
	head, body, _ := strings.Cut(s, "\r\n\r\n")
	for _, want := range []string{"From: \"Swagger Hub\" <no-reply@example.com>", "To: \"Ana\" <ana@example.com>", "Subject: =?utf-8?q?", "Content-Transfer-Encoding: quoted-printable"} {
		if !strings.Contains(head, want) {
			t.Errorf("missing %q in headers:\n%s", want, head)
		}
	}
	decoded, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	if !strings.Contains(string(decoded), "https://hub.example.com/reset-password#token=abc") {
		t.Errorf("body = %q", decoded)
	}
}

// fakeSMTP accepts one message and returns what it received.
func fakeSMTP(t *testing.T) (addr string, got chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		var log strings.Builder
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.TrimRight(line, "\r\n")
			log.WriteString(cmd + "\n")
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake\r\n250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH PLAIN"):
				say("235 ok")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
				say("250 ok")
			case cmd == "DATA":
				say("354 go")
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					log.WriteString(l)
				}
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				got <- log.String()
				return
			default:
				say("500 ?")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestSMTPSend(t *testing.T) {
	addr, got := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	p := 0
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	s, err := NewSMTP(config.SMTPConfig{Host: host, Port: p, TLS: "none", Username: "mailer", Password: "pw", From: "Swagger Hub <no-reply@example.com>"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), Message{To: "ana@example.com", Subject: "Reset", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	log := <-got
	creds := base64.StdEncoding.EncodeToString([]byte("\x00mailer\x00pw"))
	for _, want := range []string{"AUTH PLAIN " + creds, "MAIL FROM:<no-reply@example.com>", "RCPT TO:<ana@example.com>", "Subject: Reset", "hello"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in session:\n%s", want, log)
		}
	}
}

func TestSMTPRequiresStartTLS(t *testing.T) {
	addr, _ := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	p := 0
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	s, _ := NewSMTP(config.SMTPConfig{Host: host, Port: p, TLS: "starttls", From: "no-reply@example.com"})
	err := s.Send(context.Background(), Message{To: "ana@example.com", Subject: "Reset", Text: "hello"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
}
