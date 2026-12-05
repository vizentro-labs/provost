package notify

import (
	"bufio"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
)

// A server that never offers STARTTLS must be refused when TLS is required, so
// credentials and message text are never sent in clear text by accident.
func TestStartTLSIsRequiredByDefault(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	sawMail := make(chan bool, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		_, _ = io.WriteString(c, "220 plain\r\n")
		mail := false
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				break
			}
			if strings.HasPrefix(strings.ToUpper(l), "MAIL") {
				mail = true
			}
			if strings.HasPrefix(strings.ToUpper(l), "EHLO") {
				_, _ = io.WriteString(c, "250 plain\r\n")
			} else {
				_, _ = io.WriteString(c, "250 ok\r\n")
			}
		}
		sawMail <- mail
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	s := SMTP{Host: host, Port: p, From: "Provost <a@example.com>", Security: "starttls", Username: "u", Password: "secret"}
	err = s.Send(context.Background(), []string{"b@example.com"}, []byte("Subject: x\r\n\r\nbody"))
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("want a STARTTLS refusal, got %v", err)
	}
	if <-sawMail {
		t.Fatal("a message was started over an unencrypted connection")
	}
}

func TestHeaderStripsLineBreaks(t *testing.T) {
	if got := header("a\r\nBcc: x\nY\x00"); strings.ContainsAny(got, "\r\n\x00") {
		t.Fatalf("%q", got)
	}
}
