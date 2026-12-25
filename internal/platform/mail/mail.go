// Package mail sends plain text email through the SMTP server of the installation.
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
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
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

// Message is one plain text email.
type Message struct {
	To, Subject, Text string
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
	var b bytes.Buffer
	for _, header := range [][2]string{
		{"From", s.from.String()},
		{"To", (&netmail.Address{Address: m.To}).String()},
		// Also encodes line breaks, so a name cannot add headers.
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", time.Now().UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + s.domain() + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
	} {
		b.WriteString(header[0] + ": " + header[1] + "\r\n")
	}
	b.WriteString("\r\n")
	w := quotedprintable.NewWriter(&b)
	if _, err := w.Write([]byte(m.Text)); err != nil {
		return nil, err
	}
	return b.Bytes(), w.Close()
}
