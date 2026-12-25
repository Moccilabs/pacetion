package mail

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	netmail "net/mail"
	"net/url"
	"strings"
	"testing"
)

// fakeServer speaks just enough SMTP for one connection. It returns its address and
// a channel with everything it received, one line per element.
func fakeServer(t *testing.T, implicitTLS, offerSTARTTLS bool) (address string, roots *x509.CertPool, received chan []string) {
	t.Helper()
	// Borrow the test certificate for 127.0.0.1 from the standard library.
	web := httptest.NewTLSServer(nil)
	t.Cleanup(web.Close)
	config := &tls.Config{Certificates: web.TLS.Certificates}
	roots = x509.NewCertPool()
	roots.AddCert(web.Certificate())

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	received = make(chan []string, 1)
	go func() {
		var lines []string
		defer func() { received <- lines }()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { conn.Close() }()
		if implicitTLS {
			conn = tls.Server(conn, config)
		}
		r := bufio.NewReader(conn)
		reply := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
		reply("220 ready")
		for inData := false; ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			lines = append(lines, line)
			verb, _, _ := strings.Cut(line, " ")
			switch {
			case inData:
				if line == "." {
					inData = false
					reply("250 queued")
				}
			case verb == "EHLO":
				reply("250-mail.example.com") // the first line only says hello
				if offerSTARTTLS {
					reply("250-STARTTLS")
				}
				reply("250 AUTH PLAIN")
			case verb == "STARTTLS":
				reply("220 go ahead")
				conn = tls.Server(conn, config)
				r = bufio.NewReader(conn)
				offerSTARTTLS = false
			case verb == "AUTH":
				reply("235 welcome")
			case verb == "DATA":
				inData = true
				reply("354 go ahead")
			case verb == "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 ok")
			}
		}
	}()
	return listener.Addr().String(), roots, received
}

func sender(scheme, address string, roots *x509.CertPool) *Sender {
	s := NewSender(&url.URL{Scheme: scheme, Host: address, User: url.UserPassword("user", "secret")},
		netmail.Address{Name: "Pacetion", Address: "pacetion@example.com"})
	s.roots = roots
	return s
}

func TestSendIsEncrypted(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		scheme                 string
		implicitTLS, startsTLS bool
	}{
		"STARTTLS":     {SchemeSTARTTLS, false, true},
		"implicit TLS": {SchemeTLS, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			address, roots, received := fakeServer(t, tc.implicitTLS, tc.startsTLS)
			link := "https://pacetion.example.com/invite/" + strings.Repeat("x", 80)
			err := sender(tc.scheme, address, roots).Send(t.Context(), Message{
				To: "maya@example.com", Subject: "Café\r\nBcc: eve@example.com", Text: "Open this:\n\n" + link + "\n", ID: "invite-1",
			})
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(<-received, "\r\n")
			for _, want := range []string{"MAIL FROM:<pacetion@example.com>", "RCPT TO:<maya@example.com>", "To: <maya@example.com>", "Message-ID: <invite-1@example.com>"} {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in\n%s", want, got)
				}
			}
			if strings.Contains(got, "\r\nBcc:") {
				t.Errorf("the subject adds a header:\n%s", got)
			}
			_, body, _ := strings.Cut(got, "\r\n\r\n")
			text, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
			if err != nil || !strings.Contains(string(text), link) {
				t.Errorf("the link does not survive the encoding (%v):\n%s", err, text)
			}
		})
	}
}

func TestSendNeverFallsBackToPlainText(t *testing.T) {
	t.Parallel()
	address, roots, received := fakeServer(t, false, false)
	err := sender(SchemeSTARTTLS, address, roots).Send(t.Context(), Message{To: "maya@example.com", Subject: "Hi", Text: "secret link"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("Send() = %v", err)
	}
	if got := strings.Join(<-received, "\n"); strings.Contains(got, "AUTH") || strings.Contains(got, "MAIL") {
		t.Errorf("sent in plain text:\n%s", got)
	}
}

func TestSendChecksTheCertificate(t *testing.T) {
	t.Parallel()
	address, _, _ := fakeServer(t, true, false)
	if err := sender(SchemeTLS, address, x509.NewCertPool()).Send(t.Context(), Message{To: "maya@example.com"}); err == nil {
		t.Error("accepted a certificate that nobody signed")
	}
}

func TestParseAddress(t *testing.T) {
	t.Parallel()
	if got, ok := ParseAddress(" Maya@Example.com "); !ok || got != "maya@example.com" {
		t.Errorf("ParseAddress() = %q, %v", got, ok)
	}
	for _, bad := range []string{"", "maya", "Maya <maya@example.com>", "a@b, c@d", "a@b\r\nBcc: c@d", "a\x00@b"} {
		if got, ok := ParseAddress(bad); ok {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
}
