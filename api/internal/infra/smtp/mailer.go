// Package smtp delivers the mails of the application to an SMTP server (Mailpit on simnet): plain
// text, no TLS, no authentication.
package smtp

import (
	"context"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// timeout bounds a whole delivery.
const timeout = 10 * time.Second

// Mailer implements port.Mailer.
type Mailer struct {
	addr string
	from string
}

var _ port.Mailer = (*Mailer)(nil)

// NewMailer sends the mails from the address `from` through the server at addr (host:port).
func NewMailer(addr, from string) *Mailer {
	return &Mailer{addr: addr, from: from}
}

// header removes the line breaks of a header value, so it cannot add a header.
func header(value string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(value)
}

// Send delivers the message. A line break in the recipient is refused by the SMTP client.
func (m *Mailer) Send(ctx context.Context, message port.Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", m.addr)
	if err != nil {
		return exception.NewError("Cannot reach the SMTP server", err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	host, _, _ := net.SplitHostPort(m.addr)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return exception.NewError("The SMTP server does not answer", err)
	}
	defer client.Close()

	if err := client.Mail(m.from); err != nil {
		return exception.NewError("The SMTP server refused the sender", err)
	}
	if err := client.Rcpt(message.To); err != nil {
		return exception.NewError("The SMTP server refused the recipient", err)
	}
	w, err := client.Data()
	if err != nil {
		return exception.NewError("The SMTP server refused the message", err)
	}
	content := "From: " + header(m.from) + "\r\n" +
		"To: " + header(message.To) + "\r\n" +
		"Subject: " + header(message.Subject) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" + message.Body
	if _, err := w.Write([]byte(content)); err != nil {
		return exception.NewError("Cannot write the message", err)
	}
	if err := w.Close(); err != nil {
		return exception.NewError("The SMTP server did not accept the message", err)
	}
	return client.Quit()
}
