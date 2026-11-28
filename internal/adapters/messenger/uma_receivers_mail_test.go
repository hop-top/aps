package messenger

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	netsmtp "net/smtp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

// noDNS answers every sender evidence lookup with "no such name".
type noDNS struct{}

func (noDNS) LookupTXT(context.Context, string) ([]string, error) { return nil, noSuchName() }
func (noDNS) LookupMX(context.Context, string) ([]*net.MX, error) { return nil, noSuchName() }
func (noDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return nil, noSuchName()
}
func (noDNS) LookupAddr(context.Context, string) ([]string, error) { return nil, noSuchName() }

func noSuchName() error { return &net.DNSError{Err: "no such host", IsNotFound: true} }

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// rxMXService is an smtp.mail service: it listens on one loopback address and
// sends through a relay nothing in these tests reaches (the action says
// nothing, so nothing is sent).
func rxMXService(id, listen string) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: id, Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{core.EnvSMTPUsername: "relay-user", core.EnvSMTPPassword: "secret:RX_RELAY_PASSWORD"},
		Options: map[string]string{
			core.OptionUmaAdapter: core.UmaAdapterSMTPMail, core.OptionSMTPListen: listen,
			core.OptionRecipients: "support@example.com", core.OptionMailAddress: "support@example.com",
			core.OptionRelayHost: "127.0.0.1", core.OptionRelayPort: "9", core.OptionRelaySecurity: core.MailSecurityPlain,
			"default_action": "triage", "reply": "text", core.OptionAllowedSenders: "*@example.com",
		},
	}
}

func mailTo(addr string) error {
	msg := "From: alice@example.com\r\nTo: support@example.com\r\nSubject: hello\r\nMessage-ID: <rx1@example.com>\r\n\r\nplease help\r\n"
	return netsmtp.SendMail(addr, nil, "alice@example.com", []string{"support@example.com"}, []byte(msg))
}

func TestUmaReceivers_SMTPListenerStartsWithServeAndStopsOnShutdown(t *testing.T) {
	r := newRxRig(t, newTgBots(), 0, 0)
	t.Setenv("RX_RELAY_PASSWORD", "relay-password-0123")
	r.core.output = ""
	r.adapter.uma.options.Mail.Resolver = noDNS{}
	addr := fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(t))
	require.NoError(t, core.SaveService(rxMXService("mx", addr)))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Equal(t, []string{"mx"}, r.receiverIDs())
	umaWait(t, "listener", func() bool { return mailTo(addr) == nil })
	umaWait(t, "action ran for the mail", func() bool { return len(r.core.calls()) >= 1 })
	assert.Contains(t, string(r.core.calls()[0].Payload), "please help")

	// The service has no webhook: whatever posts there is not the provider.
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/mx/webhook", strings.NewReader("{}")))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	r.stopWithin(t, cancel)
	_, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr)
	assert.Error(t, err, "the listener is closed with the receiver")
}

func TestUmaReceivers_SMTPListenerOffLoopbackIsNotStartedWithoutConsent(t *testing.T) {
	r := newRxRig(t, newTgBots(), 0, 0)
	t.Setenv("RX_RELAY_PASSWORD", "relay-password-0123")
	port := freeLoopbackPort(t)
	require.NoError(t, core.SaveService(rxMXService("mx-open", fmt.Sprintf("0.0.0.0:%d", port))))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Empty(t, r.receiverIDs(), "an invalid service has no receiver")
	assert.Contains(t, r.logs.String(), "uma receiver not started")
	assert.Contains(t, r.logs.String(), core.OptionInsecureRemote)
	_, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	assert.Error(t, err, "nothing listens")
	r.stopWithin(t, cancel)
}
