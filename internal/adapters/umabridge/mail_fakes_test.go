package umabridge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
)

// Fixtures shared by the mail adapter tests. Every address is example.com's.
const (
	mailBox      = "support@example.com"
	mailPassword = "imap-password-0123" // #nosec G101 -- fixture value
	mailPeer     = "alice@example.com"
)

// rfc822 builds a message as a mail client sends it.
type rfc822 struct {
	from, to, subject, body          string
	messageID, inReplyTo, references string
	autoSubmitted                    string
	date                             time.Time
}

func (m rfc822) bytes() []byte {
	date := m.date
	if date.IsZero() {
		date = time.Now()
	}
	var b strings.Builder
	line := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	line("From", m.from)
	line("To", m.to)
	line("Subject", m.subject)
	line("Date", date.UTC().Format(time.RFC1123Z))
	line("Message-ID", m.messageID)
	line("In-Reply-To", m.inReplyTo)
	line("References", m.references)
	line("Auto-Submitted", m.autoSubmitted)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n")
	b.WriteString(m.body + "\r\n")
	return []byte(b.String())
}

func mailStore(values map[string]string) core.SecretLookup {
	return func(name string) (string, bool) {
		v, ok := values[name]
		return v, ok
	}
}

func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	return ln
}

func portOf(ln net.Addr) int { return ln.(*net.TCPAddr).Port }

// freePort is a loopback port nothing listens on at the moment of the call.
func freePort(t *testing.T) int {
	t.Helper()
	ln := listenLoopback(t)
	p := portOf(ln.Addr())
	require.NoError(t, ln.Close())
	return p
}

// literal is the body of an IMAP APPEND.
type literal struct {
	*bytes.Reader
}

func (l literal) Size() int64 { return int64(l.Len()) }

// fakeIMAP is an in-process IMAP server over imapmemserver with one account,
// plain text on a loopback port, as a bridge to a local mail store is.
type fakeIMAP struct {
	t    *testing.T
	port int
	user *imapmemserver.User

	mu     sync.Mutex
	logins []string
}

func newFakeIMAP(t *testing.T, password string) *fakeIMAP {
	t.Helper()
	f := &fakeIMAP{t: t, user: imapmemserver.NewUser(mailBox, password)}
	require.NoError(t, f.user.Create("INBOX", nil))
	mem := imapmemserver.New()
	mem.AddUser(f.user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &loggingSession{Session: mem.NewSession(), f: f}, nil, nil
		},
		Caps:         goimap.CapSet{goimap.CapIMAP4rev1: {}},
		InsecureAuth: true,
		Logger:       discardLogger{},
	})
	ln := listenLoopback(t)
	f.port = portOf(ln.Addr())
	served := make(chan struct{})
	go func() { defer close(served); _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = ln.Close()
		<-served
		_ = srv.Close()
	})
	return f
}

type discardLogger struct{}

func (discardLogger) Printf(string, ...any) {}
func (discardLogger) Println(...any)        {}

// loggingSession records the logins the server accepts.
type loggingSession struct {
	imapserver.Session
	f *fakeIMAP
}

func (s *loggingSession) Login(username, password string) error {
	if err := s.Session.Login(username, password); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	s.f.mu.Lock()
	s.f.logins = append(s.f.logins, username)
	s.f.mu.Unlock()
	return nil
}

func (f *fakeIMAP) loggedIn() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.logins...)
}

// deliver puts a message in the inbox.
func (f *fakeIMAP) deliver(raw []byte) {
	f.t.Helper()
	_, err := f.user.Append("INBOX", literal{bytes.NewReader(raw)}, &goimap.AppendOptions{Time: time.Now()})
	require.NoError(f.t, err)
}

// submitted is one message a submission server accepted.
type submitted struct {
	from  string
	rcpts []string
	data  []byte
	// auth is the SASL mechanism the client authenticated with, and secret
	// the password or token it presented.
	auth, user, secret string
}

// fakeSubmission is an SMTP submission or relay server on a loopback port: it
// authenticates PLAIN, XOAUTH2 and OAUTHBEARER (accepting what it is told
// to) and records what it is given.
type fakeSubmission struct {
	t    *testing.T
	port int

	mu       sync.Mutex
	accept   func(mech, user, secret string) bool
	messages []submitted
}

func newFakeSubmission(t *testing.T, accept func(mech, user, secret string) bool) *fakeSubmission {
	t.Helper()
	f := &fakeSubmission{t: t, accept: accept}
	srv := gosmtp.NewServer(f)
	srv.Domain = "relay.example.com"
	srv.AllowInsecureAuth = true
	srv.ErrorLog = discardSMTPLog{}
	srv.ReadTimeout, srv.WriteTimeout = 10*time.Second, 10*time.Second
	ln := listenLoopback(t)
	f.port = portOf(ln.Addr())
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f
}

type discardSMTPLog struct{}

func (discardSMTPLog) Printf(string, ...any) {}
func (discardSMTPLog) Println(...any)        {}

func (f *fakeSubmission) sent() []submitted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]submitted(nil), f.messages...)
}

func (f *fakeSubmission) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &submissionSession{f: f}, nil
}

type submissionSession struct {
	f                  *fakeSubmission
	auth, user, secret string
	from               string
	rcpts              []string
}

func (s *submissionSession) AuthMechanisms() []string {
	return []string{sasl.Plain, "XOAUTH2", sasl.OAuthBearer}
}

func (s *submissionSession) grant(mech, user, secret string) error {
	if !s.f.accept(mech, user, secret) {
		return gosmtp.ErrAuthFailed
	}
	s.auth, s.user, s.secret = mech, user, secret
	return nil
}

func (s *submissionSession) Auth(mech string) (sasl.Server, error) {
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(_, user, pass string) error { return s.grant(mech, user, pass) }), nil
	case sasl.OAuthBearer:
		return sasl.NewOAuthBearerServer(func(o sasl.OAuthBearerOptions) *sasl.OAuthBearerError {
			if s.grant(mech, o.Username, o.Token) != nil {
				return &sasl.OAuthBearerError{Status: "invalid_token", Schemes: "bearer"}
			}
			return nil
		}), nil
	case "XOAUTH2":
		return xoauth2Server{s: s}, nil
	}
	return nil, gosmtp.ErrAuthUnknownMechanism
}

type xoauth2Server struct{ s *submissionSession }

func (x xoauth2Server) Next(resp []byte) ([]byte, bool, error) {
	if resp == nil {
		return []byte{}, false, nil
	}
	var user, token string
	for _, kv := range bytes.Split(resp, []byte{0x01}) {
		switch {
		case bytes.HasPrefix(kv, []byte("user=")):
			user = string(kv[len("user="):])
		case bytes.HasPrefix(kv, []byte("auth=Bearer ")):
			token = string(kv[len("auth=Bearer "):])
		}
	}
	if x.s.grant("XOAUTH2", user, token) != nil {
		return nil, true, gosmtp.ErrAuthFailed
	}
	return nil, true, nil
}

func (s *submissionSession) Mail(from string, _ *gosmtp.MailOptions) error {
	s.from = from
	return nil
}

func (s *submissionSession) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	s.rcpts = append(s.rcpts, to)
	return nil
}

func (s *submissionSession) Data(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read data: %w", err)
	}
	s.f.mu.Lock()
	s.f.messages = append(s.f.messages, submitted{
		from: s.from, rcpts: s.rcpts, data: data, auth: s.auth, user: s.user, secret: s.secret,
	})
	s.f.mu.Unlock()
	return nil
}

func (s *submissionSession) Reset()        { s.from, s.rcpts = "", nil }
func (s *submissionSession) Logout() error { return nil }

// mailHarness is a bridge for a mail service whose receiver runs.
type mailHarness struct {
	*harness
}

// receive runs the bridge's receiver until the returned stop is called.
func (h *mailHarness) receive(t *testing.T) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.bridge.Receive(ctx) }()
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Error("receiver did not stop")
			return nil
		}
	}
}

func newMailHarness(t *testing.T, svc *core.ServiceConfig, store core.SecretLookup, mutate func(*Config), fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error)) *mailHarness {
	t.Helper()
	h := newHarnessWith(t, svc, fn, func(c *Config) {
		c.Store = store
		c.Options.Mail.Poll = 25 * time.Millisecond
		c.Host = &core.UmaHostConfig{}
		if mutate != nil {
			mutate(c)
		}
	})
	return &mailHarness{harness: h}
}

// textOf is the decoded text body of a message the bridge sent.
func textOf(t *testing.T, raw string) string {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	require.NoError(t, err)
	r := msg.Body
	if strings.EqualFold(msg.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
		r = quotedprintable.NewReader(r)
	}
	body, err := io.ReadAll(r)
	require.NoError(t, err)
	return strings.TrimSpace(string(body))
}

// lockedBuffer is a log sink the receiver and the test read concurrently.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
