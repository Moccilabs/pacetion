// Package mail sends email through the SMTP server of the installation.
// SMTP is optional: without it there is no Sender, and the app shows links to copy.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

// Schemes of an SMTP URL.
const (
	SchemeSTARTTLS = "smtp"  // connects in plain text and switches to TLS before anything else
	SchemeTLS      = "smtps" // TLS from the first byte
)

var defaultPorts = map[string]string{SchemeSTARTTLS: "587", SchemeTLS: "465"}

const sendTimeout = 30 * time.Second

// Message is one email.
type Message struct {
	To, Subject, Text string
	// HTML says the same as Text, for mail programs that can show it. It is empty in most emails.
	HTML string
	// Unsubscribe is empty or, for an email that people can turn off, the address of a page to do
	// so. The same address accepts a POST, with which mail programs do it in one click (RFC 8058).
	Unsubscribe string
	// ID is empty or, for an email that must not arrive twice, the same on every attempt to send
	// it. Mail programs then show it once.
	ID string
}

// Sender talks to one SMTP server. Every message uses a new connection.
type Sender struct {
	server *url.URL
	from   netmail.Address
	roots  *x509.CertPool // nil means the certificates that the system trusts
}

// NewSender returns a sender for an smtp:// or smtps:// URL, which may contain a
// user name and a password.
func NewSender(server *url.URL, from netmail.Address) *Sender {
	return &Sender{server: server, from: from}
}

// Send delivers the message to the SMTP server.
func (s *Sender) Send(ctx context.Context, m Message) error {
	body, err := s.compose(m)
	if err != nil {
		return fmt.Errorf("compose email: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	client, err := s.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect to the mail server: %w", err)
	}
	defer client.Close()
	if user := s.server.User; user != nil {
		password, _ := user.Password()
		if err := client.Auth(smtp.PlainAuth("", user.Username(), password, s.server.Hostname())); err != nil {
			return fmt.Errorf("sign in to the mail server: %w", err)
		}
	}
	if err := client.Mail(s.from.Address); err != nil {
		return fmt.Errorf("the mail server refuses the sender: %w", err)
	}
	if err := client.Rcpt(m.To); err != nil {
		return fmt.Errorf("the mail server refuses the recipient: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("the mail server refuses the email: %w", err)
	}
	// The server has accepted the email. An error now must not cause a second one.
	_ = client.Quit()
	return nil
}

// connect returns a client whose connection is encrypted.
func (s *Sender) connect(ctx context.Context) (*smtp.Client, error) {
	host, port := s.server.Hostname(), s.server.Port()
	if port == "" {
		port = defaultPorts[s.server.Scheme]
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			conn.Close()
			return nil, err
		}
	}
	tlsConfig := &tls.Config{ServerName: host, RootCAs: s.roots}
	if s.server.Scheme == SchemeTLS {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err := s.greet(client, tlsConfig); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

func (s *Sender) greet(client *smtp.Client, tlsConfig *tls.Config) error {
	if err := client.Hello(s.domain()); err != nil {
		return err
	}
	if s.server.Scheme == SchemeTLS {
		return nil
	}
	// Never continue in plain text: emails contain links that open an account.
	if ok, _ := client.Extension("STARTTLS"); !ok {
		return errors.New("it does not offer STARTTLS, so the email would travel unencrypted")
	}
	return client.StartTLS(tlsConfig)
}

func (s *Sender) domain() string { return s.from.Address[strings.LastIndex(s.from.Address, "@")+1:] }

func (s *Sender) compose(m Message) ([]byte, error) {
	id := m.ID
	if id == "" {
		id = strings.ToLower(rand.Text())
	}
	headers := [][2]string{
		{"From", s.from.String()},
		{"To", (&netmail.Address{Address: m.To}).String()},
		// Also encodes line breaks, so a name cannot add headers.
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", time.Now().UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + s.domain() + ">"},
		{"MIME-Version", "1.0"},
		{"Auto-Submitted", "auto-generated"},
	}
	if m.Unsubscribe != "" {
		if strings.ContainsFunc(m.Unsubscribe, func(c rune) bool { return c <= ' ' || c >= 0x7f || c == '<' || c == '>' }) {
			return nil, errors.New("the address to unsubscribe is no URL")
		}
		headers = append(headers, [2]string{"List-Unsubscribe", "<" + m.Unsubscribe + ">"}, [2]string{"List-Unsubscribe-Post", "List-Unsubscribe=One-Click"})
	}
	var b bytes.Buffer
	write := func(headers ...[2]string) {
		for _, header := range headers {
			b.WriteString(header[0] + ": " + header[1] + "\r\n")
		}
	}
	write(headers...)
	if m.HTML == "" {
		write(contentHeaders("text/plain")...)
		b.WriteString("\r\n")
		err := writeQuoted(&b, m.Text)
		return b.Bytes(), err
	}
	parts := multipart.NewWriter(&b)
	write([2]string{"Content-Type", "multipart/alternative; boundary=" + parts.Boundary()})
	b.WriteString("\r\n")
	// The last one is the best one, for mail programs that can show both.
	for _, part := range [][2]string{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		header := textproto.MIMEHeader{}
		for _, h := range contentHeaders(part[0]) {
			header.Set(h[0], h[1])
		}
		w, err := parts.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if err := writeQuoted(w, part[1]); err != nil {
			return nil, err
		}
	}
	err := parts.Close()
	return b.Bytes(), err
}

func contentHeaders(kind string) [][2]string {
	return [][2]string{{"Content-Type", kind + "; charset=utf-8"}, {"Content-Transfer-Encoding", "quoted-printable"}}
}

func writeQuoted(to io.Writer, text string) error {
	w := quotedprintable.NewWriter(to)
	if _, err := io.WriteString(w, text); err != nil {
		return err
	}
	return w.Close()
}
