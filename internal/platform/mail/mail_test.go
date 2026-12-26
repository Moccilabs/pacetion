package mail

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime"
	"mime/multipart"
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

func TestComposeHTML(t *testing.T) {
	t.Parallel()
	s := sender(SchemeTLS, "127.0.0.1:465", nil)
	page := "https://pacetion.example.com/unsubscribe/mention.abc"
	raw, err := s.compose(Message{To: "maya@example.com", Subject: "Hi", Text: "Café", HTML: "<p>Café</p>", Unsubscribe: page})
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Header.Get("List-Unsubscribe"); got != "<"+page+">" {
		t.Errorf("List-Unsubscribe: %s", got)
	}
	if got := m.Header.Get("List-Unsubscribe-Post"); got != "List-Unsubscribe=One-Click" {
		t.Errorf("List-Unsubscribe-Post: %s", got)
	}
	kind, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("Content-Type %q (%v)", kind, err)
	}
	parts := multipart.NewReader(m.Body, params["boundary"])
	for _, want := range [][2]string{{"text/plain; charset=utf-8", "Café"}, {"text/html; charset=utf-8", "<p>Café</p>"}} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(part); err != nil || part.Header.Get("Content-Type") != want[0] || string(body) != want[1] {
			t.Errorf("part %q: %q (%v), want %q", part.Header.Get("Content-Type"), body, err, want)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Errorf("after the last part: %v", err)
	}

	for _, bad := range []string{page + "\r\nBcc: eve@example.com", page + ">, <https://eve.example.com"} {
		if _, err := s.compose(Message{To: "maya@example.com", Unsubscribe: bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if raw, err := s.compose(Message{To: "maya@example.com", Text: "Hi"}); err != nil || strings.Contains(string(raw), "List-Unsubscribe") || strings.Contains(string(raw), "multipart") {
		t.Errorf("a plain email is\n%s (%v)", raw, err)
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
