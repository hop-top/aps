package umabridge

import (
	"context"
	"fmt"
	"net"
	netsmtp "net/smtp"
	"net/textproto"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/logging"
	"hop.top/uma/adapter/mail/smtp"
)

const mailRelayPassword = "relay-password-0123" // #nosec G101 -- fixture value

// noDNS answers every sender evidence lookup with "no such name", so the
// listener never reaches the network.
type noDNS struct{}

func (noDNS) LookupTXT(context.Context, string) ([]string, error) { return nil, notFound() }
func (noDNS) LookupMX(context.Context, string) ([]*net.MX, error) { return nil, notFound() }
func (noDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return nil, notFound()
}
func (noDNS) LookupAddr(context.Context, string) ([]string, error) { return nil, notFound() }

func notFound() error { return &net.DNSError{Err: "no such host", IsNotFound: true} }

var _ smtp.Resolver = noDNS{}

func smtpService(listen string, relayPort int) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "mail-mx", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvSMTPUsername: mailBox,
			core.EnvSMTPPassword: "secret:SMTP_PASSWORD",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     core.UmaAdapterSMTPMail,
			core.OptionSMTPListen:     listen,
			core.OptionRecipients:     "support@Example.com, help@example.com",
			core.OptionMailAddress:    mailBox,
			core.OptionRelayHost:      "127.0.0.1",
			core.OptionRelayPort:      fmt.Sprint(relayPort),
			core.OptionRelaySecurity:  core.MailSecurityPlain,
			"default_action":          "triage",
			core.OptionAllowedSenders: "*@example.com",
		},
	}
}

var smtpSecrets = mailStore(map[string]string{"SMTP_PASSWORD": mailRelayPassword})

func relayWithPassword(t *testing.T) *fakeSubmission {
	return newFakeSubmission(t, func(mech, user, secret string) bool {
		return mech == "PLAIN" && user == mailBox && secret == mailRelayPassword
	})
}

func newSMTPHarness(t *testing.T, svc *core.ServiceConfig, mutate func(*Config)) *mailHarness {
	t.Helper()
	return newMailHarness(t, svc, smtpSecrets, func(c *Config) {
		c.Options.Mail.Resolver = noDNS{}
		if mutate != nil {
			mutate(c)
		}
	}, replyWith("received, thanks"))
}

// post sends a message to the listener as an MTA does, over plain SMTP.
func post(addr, from string, to []string, msg []byte) error {
	return netsmtp.SendMail(addr, nil, from, to, msg)
}

func waitListening(t *testing.T, addr string) {
	t.Helper()
	waitFor(t, "listener on "+addr, func() bool {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
}

func TestSMTPInboundRunsActionAndRepliesThroughTheRelay(t *testing.T) {
	relay := relayWithPassword(t)
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	h := newSMTPHarness(t, smtpService(addr, relay.port), nil)
	require.True(t, h.bridge.Receives())
	assert.Equal(t, msgtypes.IngressModeStream, h.bridge.ingressMode())
	stop := h.receive(t)
	waitListening(t, addr)

	msg := rfc822{
		from: "Alice <" + mailPeer + ">", to: "support@example.com", subject: "Invoice question", body: "where is it",
		messageID: "<q2@example.com>", inReplyTo: "<q1@example.com>", references: "<q0@example.com> <q1@example.com>",
	}.bytes()
	require.NoError(t, post(addr, mailPeer, []string{"support@example.com"}, msg))

	waitFor(t, "action and reply", func() bool { return len(h.exec.calls()) == 1 && len(relay.sent()) == 1 })
	got := h.exec.calls()[0].Message
	assert.Equal(t, "email", got.Platform)
	assert.Equal(t, mailPeer, got.Sender.ID)
	assert.Equal(t, "support@example.com", got.Channel.ID, "the recipient the message was addressed to is the channel")
	assert.Equal(t, "where is it", got.Text)
	assert.Equal(t, "Invoice question", got.PlatformMetadata["subject"])
	assert.Equal(t, "<q2@example.com>", got.PlatformMetadata["message_id"])
	assert.Equal(t, "<q1@example.com>", got.PlatformMetadata["in_reply_to"])
	assert.Equal(t, "<q0@example.com> <q1@example.com>", got.PlatformMetadata["references"])
	require.NotNil(t, got.Thread)
	assert.Equal(t, "<q0@example.com>", got.Thread.ID)

	sent := relay.sent()[0]
	assert.Equal(t, mailBox, sent.from)
	assert.Equal(t, []string{mailPeer}, sent.rcpts)
	body := string(sent.data)
	assert.Contains(t, body, "In-Reply-To: <q2@example.com>")
	assert.Contains(t, body, "Subject: Re: Invoice question")
	assert.Contains(t, body, "received, thanks")
	assert.Equal(t, mailRelayPassword, sent.secret, "the relay credential is the smtp.relay purpose's")
	assert.ErrorIs(t, stop(), context.Canceled)

	// Stopping the receiver closes the listener: nothing answers any more.
	_, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr)
	assert.Error(t, err)
}

func TestSMTPRejectsMailForAnUnlistedRecipient(t *testing.T) {
	relay := relayWithPassword(t)
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	h := newSMTPHarness(t, smtpService(addr, relay.port), nil)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitListening(t, addr)

	msg := rfc822{from: mailPeer, to: "ceo@example.com", subject: "s", body: "b", messageID: "<x@example.com>"}.bytes()
	err := post(addr, mailPeer, []string{"ceo@example.com"}, msg)
	var perr *textproto.Error
	require.ErrorAs(t, err, &perr)
	assert.Equal(t, 550, perr.Code, "an address the service does not list is refused at RCPT")

	// A listed recipient, in any case of its domain, is accepted.
	require.NoError(t, post(addr, mailPeer, []string{"help@EXAMPLE.com"}, rfc822{from: mailPeer, to: "help@example.com", subject: "s", body: "ok", messageID: "<y@example.com>"}.bytes()))
	waitFor(t, "the listed message", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "ok", h.exec.calls()[0].Message.Text)
	time.Sleep(100 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1, "nothing ran for the unlisted recipient")
}

func TestSMTPBouncesAndSendersOutsideTheAllowlistRunNothing(t *testing.T) {
	relay := relayWithPassword(t)
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	h := newSMTPHarness(t, smtpService(addr, relay.port), nil)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitListening(t, addr)

	// A null reverse path is a bounce: answering it starts a loop.
	c, err := netsmtp.Dial(addr)
	require.NoError(t, err)
	require.NoError(t, c.Mail(""))
	require.NoError(t, c.Rcpt("support@example.com"))
	w, err := c.Data()
	require.NoError(t, err)
	_, err = w.Write(rfc822{from: "MAILER-DAEMON@example.com", to: "support@example.com", subject: "Undelivered", body: "bounce", messageID: "<bounce@example.com>"}.bytes())
	require.NoError(t, err)
	require.NoError(t, w.Close())
	require.NoError(t, c.Quit())

	require.NoError(t, post(addr, "mallory@evil.test", []string{"support@example.com"}, rfc822{from: "mallory@evil.test", to: "support@example.com", subject: "s", body: "spam", messageID: "<m@evil.test>"}.bytes()))
	require.NoError(t, post(addr, mailPeer, []string{"support@example.com"}, rfc822{from: mailPeer, to: "support@example.com", subject: "s", body: "a person", messageID: "<p@example.com>"}.bytes()))

	waitFor(t, "the person's message", func() bool { return len(h.exec.calls()) == 1 && len(relay.sent()) == 1 })
	assert.Equal(t, "a person", h.exec.calls()[0].Message.Text)
	time.Sleep(100 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1)
	assert.Len(t, relay.sent(), 1)
}

func TestSMTPListenRefusesNonLoopbackWithoutInsecureRemote(t *testing.T) {
	refused := []string{"0.0.0.0:2525", ":2525", "[::]:2525", "192.0.2.10:2525", "mail.example.com:2525", "localhost.evil.test:2525", "[2001:db8::1]:25"}
	for _, listen := range refused {
		t.Run(listen, func(t *testing.T) {
			opts := smtpService(listen, 1).Options
			_, _, err := smtpListenAddress(opts)
			require.Error(t, err)
			assert.Contains(t, err.Error(), core.OptionInsecureRemote)

			_, err = New(t.Context(), Config{
				Service: smtpService(listen, 1), Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
				Store: smtpSecrets, Host: &core.UmaHostConfig{}, Options: Options{Mail: MailOptions{Resolver: noDNS{}}},
			})
			require.Error(t, err, "the bridge does not start a service whose listener would be reachable off-host")
		})
	}
	for _, listen := range []string{"127.0.0.1:2525", "[::1]:2525", "localhost:2525", "127.0.0.2:2525"} {
		t.Run(listen, func(t *testing.T) {
			addr, insecure, err := smtpListenAddress(smtpService(listen, 1).Options)
			require.NoError(t, err)
			assert.Equal(t, listen, addr)
			assert.False(t, insecure, "loopback needs no consent and warns of nothing")
		})
	}
}

func TestSMTPListenOffLoopbackWithInsecureRemoteBindsAndWarns(t *testing.T) {
	relay := relayWithPassword(t)
	port := freePort(t)
	svc := smtpService(fmt.Sprintf("0.0.0.0:%d", port), relay.port)
	svc.Options[core.OptionInsecureRemote] = "true"
	var logs lockedBuffer
	h := newSMTPHarness(t, svc, func(c *Config) { c.Options.Mail.Log = logging.NewLoggerTo(&logs) })
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitListening(t, fmt.Sprintf("127.0.0.1:%d", port))

	assert.Contains(t, logs.String(), "non-loopback", "the listener says it is open to the network")
	assert.NotContains(t, logs.String(), "example.com", "no address of the service's mail in the warning")
}

func TestSMTPListenerBindsOnlyTheNamedAddress(t *testing.T) {
	relay := relayWithPassword(t)
	port := freePort(t)
	h := newSMTPHarness(t, smtpService(fmt.Sprintf("127.0.0.1:%d", port), relay.port), nil)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitListening(t, fmt.Sprintf("127.0.0.1:%d", port))
	// Another loopback address of the host does not answer: the bind is to
	// 127.0.0.1 and not to every interface.
	conn, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(t.Context(), "tcp", fmt.Sprintf("127.0.0.2:%d", port))
	if err == nil {
		_ = conn.Close()
	}
	assert.Error(t, err)
}

func TestSMTPChannelMapsRecipientsAndRelay(t *testing.T) {
	opts := smtpService("127.0.0.1:2525", 2587).Options
	opts[core.OptionRelayPort] = "2587"
	ext, dest, err := smtpChannel(opts, nil)
	require.NoError(t, err)
	assert.Equal(t, mailDestination, dest)
	cfg, issues := smtp.ParseConfig(ext)
	require.Empty(t, issues)
	assert.Equal(t, "example.com", cfg.Hostname, "the greeting defaults to the address's domain")
	assert.Equal(t, mailBox, cfg.From)
	assert.Equal(t, []smtp.Recipient{
		{Address: "support@example.com", Destination: mailDestination},
		{Address: "help@example.com", Destination: mailDestination},
	}, cfg.Recipients)
	assert.Equal(t, 2587, cfg.Relay.PlainPort)
	assert.True(t, cfg.Relay.AllowPlaintextLoopback)

	// Without recipients the adapter has nothing to accept mail for, and
	// refuses the configuration.
	delete(opts, core.OptionRecipients)
	ext, _, err = smtpChannel(opts, nil)
	require.NoError(t, err)
	_, issues = smtp.ParseConfig(ext)
	assert.NotEmpty(t, issues)

	opts[core.OptionSMTPListen] = ""
	_, _, err = smtpChannel(opts, nil)
	require.Error(t, err)
}
