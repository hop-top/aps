package umabridge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter/mail/imap"
	"hop.top/uma/adapter/mail/smtp"
	"hop.top/uma/ports"
)

func imapService(imapPort, smtpPort int) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "mail-imap", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvIMAPUsername: mailBox,
			core.EnvIMAPPassword: "secret:IMAP_PASSWORD",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     core.UmaAdapterIMAPMail,
			core.OptionMailAddress:    mailBox,
			core.OptionIMAPHost:       "127.0.0.1",
			core.OptionIMAPPort:       fmt.Sprint(imapPort),
			core.OptionIMAPSecurity:   core.MailSecurityPlain,
			core.OptionSMTPHost:       "127.0.0.1",
			core.OptionSMTPPort:       fmt.Sprint(smtpPort),
			core.OptionSMTPSecurity:   core.MailSecurityPlain,
			"default_action":          "triage",
			core.OptionAllowedSenders: "*@example.com",
		},
	}
}

var imapSecrets = mailStore(map[string]string{"IMAP_PASSWORD": mailPassword})

// passwordRelay accepts the mailbox's password and nothing else.
func passwordRelay(t *testing.T) *fakeSubmission {
	return newFakeSubmission(t, func(mech, user, secret string) bool {
		return mech == "PLAIN" && user == mailBox && secret == mailPassword
	})
}

func TestIMAPInboundRunsActionAndRepliesOverSubmission(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("thanks"))
	require.True(t, h.bridge.Receives())
	server.deliver(rfc822{
		from: "Alice <" + mailPeer + ">", to: mailBox, subject: "Where is my order", body: "please help",
		messageID: "<m2@example.com>", inReplyTo: "<m1@example.com>", references: "<m0@example.com> <m1@example.com>",
	}.bytes())
	stop := h.receive(t)

	waitFor(t, "action and reply", func() bool { return len(h.exec.calls()) == 1 && len(relay.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "email", msg.Platform)
	assert.Equal(t, mailPeer, msg.Sender.ID)
	assert.Equal(t, mailBox, msg.Channel.ID)
	assert.Equal(t, "please help", msg.Text)
	assert.Equal(t, "Where is my order", msg.PlatformMetadata["subject"])
	assert.Equal(t, "<m2@example.com>", msg.PlatformMetadata["message_id"])
	assert.Equal(t, "<m1@example.com>", msg.PlatformMetadata["in_reply_to"])
	assert.Equal(t, "<m0@example.com> <m1@example.com>", msg.PlatformMetadata["references"])
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "<m0@example.com>", msg.Thread.ID, "the thread is the conversation's root Message-ID")
	assert.Regexp(t, `^imap:INBOX:\d+:\d+$`, msg.ID, "the id is the server's mailbox position, not the sender-chosen Message-ID")

	sent := relay.sent()[0]
	assert.Equal(t, mailBox, sent.from)
	assert.Equal(t, []string{mailPeer}, sent.rcpts)
	body := string(sent.data)
	assert.Contains(t, body, "In-Reply-To: <m2@example.com>")
	assert.Contains(t, body, "References: <m0@example.com> <m1@example.com> <m2@example.com>")
	assert.Contains(t, body, "Subject: Re: Where is my order")
	assert.Contains(t, body, "thanks")
	assert.Equal(t, "PLAIN", sent.auth)
	assert.Equal(t, mailBox, sent.user, "submission is authenticated with the mailbox's credential")
	assert.Equal(t, []string{mailBox}, server.loggedIn()[:1])
	assert.ErrorIs(t, stop(), context.Canceled)
}

func TestIMAPThreadFollowsMessageIDInReplyToReferences(t *testing.T) {
	cases := []struct {
		name                       string
		id, inReplyTo, references  string
		wantThread                 string
		wantParent, wantReferences string
	}{
		{"fresh message is its own thread", "<a@example.com>", "", "", "<a@example.com>", "", ""},
		{"reply without references threads under the parent", "<b@example.com>", "<a@example.com>", "", "<a@example.com>", "<a@example.com>", ""},
		{"references name the root", "<c@example.com>", "<b@example.com>", "<a@example.com> <b@example.com>", "<a@example.com>", "<b@example.com>", "<a@example.com> <b@example.com>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newFakeIMAP(t, mailPassword)
			relay := passwordRelay(t)
			h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
			server.deliver(rfc822{
				from: mailPeer, to: mailBox, subject: "s", body: "b",
				messageID: tc.id, inReplyTo: tc.inReplyTo, references: tc.references,
			}.bytes())
			stop := h.receive(t)
			defer func() { _ = stop() }()

			waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
			msg := h.exec.calls()[0].Message
			require.NotNil(t, msg.Thread)
			assert.Equal(t, tc.wantThread, msg.Thread.ID)
			assert.Equal(t, tc.id, msg.PlatformMetadata["message_id"])
			assert.Equal(t, orNil(tc.wantParent), msg.PlatformMetadata["in_reply_to"])
			assert.Equal(t, orNil(tc.wantReferences), msg.PlatformMetadata["references"])
		})
	}
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func TestIMAPAutomatedAndUnlistedSendersDoNotRunTheAction(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
	server.deliver(rfc822{from: mailPeer, to: mailBox, subject: "out of office", body: "away", messageID: "<auto@example.com>", autoSubmitted: "auto-replied"}.bytes())
	server.deliver(rfc822{from: "mallory@evil.test", to: mailBox, subject: "hi", body: "hi", messageID: "<mal@evil.test>"}.bytes())
	server.deliver(rfc822{from: mailPeer, to: mailBox, subject: "real", body: "a person", messageID: "<real@example.com>"}.bytes())
	stop := h.receive(t)
	defer func() { _ = stop() }()

	waitFor(t, "the one real message", func() bool { return len(h.exec.calls()) == 1 && len(relay.sent()) == 1 })
	assert.Equal(t, "a person", h.exec.calls()[0].Message.Text)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1, "an automated message and a sender outside allowed_senders run nothing")
	assert.Len(t, relay.sent(), 1, "and are not answered")
}

func TestIMAPServiceHasNoWebhook(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
	assert.Equal(t, msgtypes.IngressModePolling, h.bridge.ingressMode())
	rec := httptest.NewRecorder()
	h.bridge.Webhook().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, h.exec.calls())
}

func TestIMAPReceiverStopsAndStartsAgainOverTheSameBridge(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
	stop := h.receive(t)
	require.ErrorIs(t, stop(), context.Canceled)

	server.deliver(rfc822{from: mailPeer, to: mailBox, subject: "later", body: "after the restart", messageID: "<later@example.com>"}.bytes())
	stop = h.receive(t)
	waitFor(t, "mail after a restart", func() bool { return len(h.exec.calls()) == 1 })
	assert.ErrorIs(t, stop(), context.Canceled)
}

func TestIMAPWrongPasswordEndsTheReceiverWithoutLeakingIt(t *testing.T) {
	server := newFakeIMAP(t, "another-password-9876")
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := h.bridge.Receive(ctx)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), mailPassword)
	_, reason := ErrorSummary(err)
	assert.NotContains(t, reason, mailPassword)
}

func TestIMAPSecretsNeverReachTheLogOrTheMessage(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	h := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, nil, replyWith("ok"))
	server.deliver(rfc822{from: mailPeer, to: mailBox, subject: "s", body: "b", messageID: "<s@example.com>"}.bytes())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	for k, v := range h.exec.calls()[0].Message.PlatformMetadata {
		assert.NotContains(t, fmt.Sprint(v), mailPassword, k)
	}
}

func TestIMAPChannelDefaultsAndSecurityModes(t *testing.T) {
	opts := func(extra map[string]string) map[string]string {
		o := map[string]string{
			core.OptionMailAddress: "Support@Example.COM", core.OptionIMAPHost: "imap.example.com", core.OptionSMTPHost: "smtp.example.com",
		}
		for k, v := range extra {
			o[k] = v
		}
		return o
	}
	ext, dest, err := imapChannel(opts(nil), nil)
	require.NoError(t, err)
	assert.Equal(t, "Support@example.com", dest, "the domain is normalized, as uma keys the address")
	cfg, issues := imap.ParseConfig(ext)
	require.Empty(t, issues)
	assert.Equal(t, imap.Server{Host: "imap.example.com", TLSPort: 993}, cfg.IMAP, "IMAP is implicit TLS on 993 unless told otherwise")
	assert.Equal(t, imap.Server{Host: "smtp.example.com", StartTLSPort: 587}, cfg.Submission, "submission is STARTTLS on 587")

	ext, _, err = imapChannel(opts(map[string]string{
		core.OptionIMAPSecurity: core.MailSecurityStartTLS, core.OptionIMAPPort: "1143",
		core.OptionSMTPSecurity: core.MailSecurityTLS, core.OptionMailMailbox: "Support",
	}), nil)
	require.NoError(t, err)
	cfg, _ = imap.ParseConfig(ext)
	assert.Equal(t, imap.Server{Host: "imap.example.com", StartTLSPort: 1143}, cfg.IMAP)
	assert.Equal(t, imap.Server{Host: "smtp.example.com", TLSPort: 465}, cfg.Submission)
	assert.Equal(t, "Support", cfg.Mailbox)

	_, _, err = imapChannel(opts(map[string]string{core.OptionIMAPSecurity: "ssl"}), nil)
	require.Error(t, err)
	_, _, err = imapChannel(opts(map[string]string{core.OptionIMAPPort: "99999"}), nil)
	require.Error(t, err)
}

// credentialsFor builds the credentials of a mail service as the bridge does.
func credentialsFor(t *testing.T, ent entry, svc *core.ServiceConfig, opts Options) *credentials {
	t.Helper()
	creds := newCredentials(ent.purposes(svc.Options), svc.Env, mailStore(nil))
	creds.environ = func(string) (string, bool) { return "", false }
	require.NoError(t, attachCredentialKinds(creds, ent, svc, Config{Service: svc, Options: opts}))
	return creds
}

func TestIMAPCredentialKindsResolveForBothPurposes(t *testing.T) {
	certPEM, keyPEM, _ := testCertPEM(t)
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("access-1", "") })
	oauth := Options{OAuth: OAuthOptions{TokenURLs: map[string]string{"google": ep.srv.URL + "/token"}}}
	purposes := []string{imap.PurposeIMAP, imap.PurposeSubmission}
	accept := []ports.CredentialKind{ports.KindOAuth2, ports.KindPassword, ports.KindClientCert}
	resolve := func(creds *credentials, purpose string) ports.Credential {
		got, err := creds.Resolve(t.Context(), ports.CredentialRequest{Purpose: purpose, Accept: accept})
		require.NoError(t, err, purpose)
		return got
	}

	t.Run("password", func(t *testing.T) {
		svc := imapService(1, 2)
		svc.Env = map[string]string{core.EnvIMAPUsername: "ann@example.com", core.EnvIMAPPassword: "pw-1"}
		creds := credentialsFor(t, imapEntry, svc, Options{})
		for _, p := range purposes {
			assert.Equal(t, ports.Password{User: "ann@example.com", Secret: []byte("pw-1")}, resolve(creds, p), p)
		}
	})
	t.Run("client certificate", func(t *testing.T) {
		svc := imapService(1, 2)
		svc.Env = map[string]string{core.EnvIMAPClientCert: certPEM, core.EnvIMAPClientKey: keyPEM}
		creds := credentialsFor(t, imapEntry, svc, Options{})
		for _, p := range purposes {
			got, ok := resolve(creds, p).(ports.ClientCert)
			require.True(t, ok, p)
			assert.NotEmpty(t, got.Certificate.Certificate, p)
		}
	})
	t.Run("OAuth2 refresh token, refreshed once for both purposes", func(t *testing.T) {
		svc := imapService(1, 2)
		svc.Options[core.OptionOAuthProvider] = core.MailOAuthGoogle
		svc.Env = map[string]string{
			core.EnvIMAPUsername: "ann@example.com", core.EnvIMAPOAuthClientID: "cid",
			core.EnvIMAPOAuthClientSecret: "csecret", core.EnvIMAPOAuthRefreshToken: "rtoken",
		}
		creds := credentialsFor(t, imapEntry, svc, oauth)
		for _, p := range purposes {
			got, ok := resolve(creds, p).(ports.OAuth2)
			require.True(t, ok, p)
			assert.Equal(t, "access-1", got.AccessToken, p)
			assert.Equal(t, "ann@example.com", got.User, p)
		}
		assert.EqualValues(t, 1, ep.calls.Load(), "IMAP and submission share one refresh")
		f := ep.form(0)
		assert.Equal(t, "rtoken", f.Get("refresh_token"))
		assert.Equal(t, "cid", f.Get("client_id"))
		assert.Equal(t, "csecret", f.Get("client_secret"))
	})
	t.Run("OAuth2 at Microsoft takes the tenant's endpoint", func(t *testing.T) {
		provider, err := mailOAuth(map[string]string{core.OptionOAuthProvider: core.MailOAuthMicrosoft, core.OptionTeamsTenantID: "contoso.example.com"})
		require.NoError(t, err)
		assert.Equal(t, "https://login.microsoftonline.com/contoso.example.com/oauth2/v2.0/token", provider.tokenURL)
		_, err = mailOAuth(map[string]string{core.OptionOAuthProvider: core.MailOAuthMicrosoft, core.OptionTeamsTenantID: "a/b?x"})
		require.Error(t, err, "a tenant that would change the URL's shape is refused")
		_, err = mailOAuth(map[string]string{core.OptionOAuthProvider: "evil"})
		require.Error(t, err)
	})
	t.Run("nothing bound names the bindings", func(t *testing.T) {
		svc := imapService(1, 2)
		svc.Env = map[string]string{}
		creds := credentialsFor(t, imapEntry, svc, Options{})
		_, err := creds.Resolve(t.Context(), ports.CredentialRequest{Purpose: imap.PurposeIMAP, Accept: accept})
		require.Error(t, err)
		assert.Contains(t, err.Error(), core.EnvIMAPPassword)
	})
}

func TestSMTPRelayPurposeTakesTheRelayBindings(t *testing.T) {
	specs, err := smtpCredentialSpecs(map[string]string{})
	require.NoError(t, err)
	spec, ok := specs[smtp.PurposeRelay]
	require.True(t, ok)
	assert.Equal(t, &passwordSpec{User: core.EnvSMTPUsername, Secret: core.EnvSMTPPassword}, spec.Password)
	assert.Equal(t, &certSpec{Cert: core.EnvSMTPClientCert, Key: core.EnvSMTPClientKey}, spec.Cert)
	assert.Nil(t, spec.OAuth, "no OAuth2 until the service names its provider")
	specs, err = smtpCredentialSpecs(map[string]string{core.OptionOAuthProvider: core.MailOAuthGoogle})
	require.NoError(t, err)
	assert.Equal(t, core.EnvSMTPOAuthRefreshToken, specs[smtp.PurposeRelay].OAuth.RefreshToken)
}

func TestIMAPMessageAlreadyAnsweredIsNotRunAgainAfterARestart(t *testing.T) {
	server := newFakeIMAP(t, mailPassword)
	relay := passwordRelay(t)
	history := openHistory(t, historyFile(t))
	server.deliver(rfc822{from: mailPeer, to: mailBox, subject: "once", body: "answer me once", messageID: "<once@example.com>"}.bytes())

	first := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, withHistory(history), replyWith("answered"))
	stop := first.receive(t)
	waitFor(t, "first answer", func() bool {
		return len(relay.sent()) == 1 && len(outboundTurns(turnsOf(t, history, first.exec.calls()[0].Message))) == 1
	})
	require.ErrorIs(t, stop(), context.Canceled)
	first.stop()

	// A new process: a new engine with no cursor, so the receiver reads the
	// last hour of the mailbox again.
	second := newMailHarness(t, imapService(server.port, relay.port), imapSecrets, withHistory(history), replyWith("answered again"))
	stop = second.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "the message read again", func() bool { return len(second.outcomes()) == 1 })
	assert.Equal(t, StatusDuplicate, second.outcomes()[0].result.Result.Status)
	assert.Empty(t, second.exec.calls(), "the action does not run again")
	assert.Len(t, relay.sent(), 1, "and nothing is sent again")
}
