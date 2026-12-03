package smtp_test

import (
	"bufio"
	"context"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	smtpmail "github.com/Lmare/lightning-playground/api/internal/infra/smtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sender = "noreply@lightning-playground.test"

// delivery is what the fake server received.
type delivery struct {
	from  string
	rcpts []string
	data  string
}

// fakeServer is a minimal SMTP server: no TLS, no authentication, no extension.
type fakeServer struct {
	addr string
	mu   sync.Mutex
	got  []delivery
}

func (s *fakeServer) deliveries() []delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]delivery(nil), s.got...)
}

func startServer(t *testing.T) *fakeServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &fakeServer{addr: l.Addr().String()}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// address returns what is between the angle brackets of a command argument.
func address(arg string) string {
	start, end := strings.Index(arg, "<"), strings.LastIndex(arg, ">")
	if start < 0 || end < start {
		return strings.TrimSpace(arg)
	}
	return arg[start+1 : end]
}

func (s *fakeServer) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	reply := func(line string) { io.WriteString(conn, line+"\r\n") }
	var current delivery
	reply("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			reply("250 fake")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			current = delivery{from: address(line[len("MAIL FROM:"):])}
			reply("250 ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			current.rcpts = append(current.rcpts, address(line[len("RCPT TO:"):]))
			reply("250 ok")
		case upper == "DATA":
			reply("354 go ahead")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, ".")) // dot-stuffing
			}
			current.data = data.String()
			s.mu.Lock()
			s.got = append(s.got, current)
			s.mu.Unlock()
			reply("250 queued")
		case upper == "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

// parsed is a delivery read as an email.
type parsed struct {
	msg  *mail.Message
	body string
}

func parse(t *testing.T, d delivery) parsed {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(d.data))
	require.NoError(t, err, "the data is a mail: %q", d.data)
	var reader io.Reader = msg.Body
	if strings.EqualFold(msg.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
		reader = quotedprintable.NewReader(msg.Body)
	}
	body, err := io.ReadAll(reader)
	require.NoError(t, err)
	return parsed{msg, strings.ReplaceAll(string(body), "\r\n", "\n")}
}

// fake-mailbox case 26: the message has From, To, Subject and the body, in plain text.
func TestMailer_SendsAPlainTextMail(t *testing.T) {
	server := startServer(t)
	mailer := smtpmail.NewMailer(server.addr, sender)
	body := "Open the link to choose your password:\nhttp://app.test/set-password?token=abc123\n"

	err := mailer.Send(context.Background(), port.Message{To: "bob@example.test", Subject: "Your invitation", Body: body})

	require.NoError(t, err)
	got := server.deliveries()
	require.Len(t, got, 1)
	assert.Equal(t, sender, got[0].from, "envelope sender")
	assert.Equal(t, []string{"bob@example.test"}, got[0].rcpts, "envelope recipients")
	m := parse(t, got[0])
	from, err := m.msg.Header.AddressList("From")
	require.NoError(t, err)
	require.Len(t, from, 1)
	assert.Equal(t, sender, from[0].Address)
	to, err := m.msg.Header.AddressList("To")
	require.NoError(t, err)
	require.Len(t, to, 1)
	assert.Equal(t, "bob@example.test", to[0].Address)
	assert.Equal(t, "Your invitation", m.msg.Header.Get("Subject"))
	mediaType, params, err := mime.ParseMediaType(m.msg.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "text/plain", mediaType)
	assert.True(t, strings.EqualFold("utf-8", params["charset"]), "charset is utf-8, got %q", params["charset"])
	assert.Equal(t, strings.TrimSpace(body), strings.TrimSpace(m.body))
}

// fake-mailbox case 26: a line break in the subject or the address cannot add a header or a
// recipient.
func TestMailer_DoesNotInjectHeaders(t *testing.T) {
	cases := map[string]port.Message{
		"CRLF in the subject": {To: "bob@example.test", Subject: "Hello\r\nBcc: eve@example.test", Body: "x"},
		"LF in the subject":   {To: "bob@example.test", Subject: "Hello\nBcc: eve@example.test", Body: "x"},
		"CR in the subject":   {To: "bob@example.test", Subject: "Hello\rBcc: eve@example.test", Body: "x"},
		"CRLF in the address": {To: "bob@example.test\r\nBcc: eve@example.test", Subject: "Hello", Body: "x"},
		"LF in the address":   {To: "bob@example.test\nBcc: eve@example.test", Subject: "Hello", Body: "x"},
	}
	for name, message := range cases {
		t.Run(name, func(t *testing.T) {
			server := startServer(t)
			mailer := smtpmail.NewMailer(server.addr, sender)

			err := mailer.Send(context.Background(), message)

			got := server.deliveries()
			if err != nil {
				assert.Empty(t, got, "a refused message is not half sent")
				return
			}
			require.Len(t, got, 1)
			assert.LessOrEqual(t, len(got[0].rcpts), 1, "no extra recipient")
			for _, rcpt := range got[0].rcpts {
				assert.NotContains(t, rcpt, "\n")
			}
			m := parse(t, got[0])
			for header := range m.msg.Header {
				assert.NotEqual(t, "Bcc", header, "no header added")
			}
			assert.NotContains(t, m.body, "Bcc:", "nothing leaks into the body either")
			assert.NotContains(t, m.msg.Header.Get("Subject"), "\n")
		})
	}
}

// fake-mailbox case 26: a server that does not answer is an error for the caller.
func TestMailer_ReportsAnUnreachableServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())

	err = smtpmail.NewMailer(addr, sender).Send(context.Background(), port.Message{To: "bob@example.test", Subject: "s", Body: "b"})

	assert.Error(t, err)
}
