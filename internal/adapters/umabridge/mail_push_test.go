package umabridge

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter/mail/google"
	"hop.top/uma/adapter/mail/microsoft"
	"hop.top/uma/model"
)

const (
	pushTopic    = "projects/aps-test/topics/gmail"
	pushAudience = "https://aps.example.com/services/mail-gmail/webhook"
	pushAccount  = "push@aps-test.iam.gserviceaccount.com"
	pushKeyID    = "push-key-1"

	graphWebhook = "https://aps.example.com/services/mail-graph/webhook"
	graphSecret  = "graph-notification-secret-0123" // #nosec G101 -- fixture value
)

// googleKeys is Google's signing key set (the certs endpoint) and the key a
// Pub/Sub push subscription signs its token with.
type googleKeys struct {
	key *rsa.PrivateKey
	srv *httptest.Server
}

func newGoogleKeys(t *testing.T) *googleKeys {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	k := &googleKeys{key: key}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": pushKeyID,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(k.srv.Close)
	return k
}

// token signs a push token the subscription would carry; edit changes claims.
func (k *googleKeys) token(t *testing.T, key *rsa.PrivateKey, edit func(map[string]any)) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss": "https://accounts.google.com", "aud": pushAudience, "email": pushAccount, "email_verified": true,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
	if edit != nil {
		edit(claims)
	}
	enc := func(v any) string {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := enc(map[string]string{"alg": "RS256", "kid": pushKeyID, "typ": "JWT"}) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	require.NoError(t, err)
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// pubsubBody is a Pub/Sub push body carrying a Gmail notification.
func pubsubBody() string {
	data, _ := json.Marshal(map[string]string{"emailAddress": mailBox, "historyId": "101"})
	body, _ := json.Marshal(map[string]any{
		"message":      map[string]any{"data": base64.StdEncoding.EncodeToString(data), "messageId": "1"},
		"subscription": "projects/aps-test/subscriptions/gmail",
	})
	return string(body)
}

func pushGoogleService() *core.ServiceConfig {
	svc := googleService()
	svc.Options[core.OptionMailTopic] = pushTopic
	svc.Options[core.OptionMailPushAudience] = pushAudience
	svc.Options[core.OptionMailPushServiceAccount] = pushAccount
	// An hour between polls: whatever arrives in these tests arrived by push.
	svc.Options[core.OptionMailPollIntervalMS] = "3600000"
	return svc
}

func newGooglePushHarness(t *testing.T, gmail *fakeGmail, keys *googleKeys) *mailHarness {
	t.Helper()
	token := googleToken(t)
	return newMailHarness(t, pushGoogleService(), googleSecrets, func(c *Config) {
		c.Options.Mail.GmailEndpoint = gmail.srv.URL
		c.Options.Mail.GoogleCertsURL = keys.srv.URL
		c.Options.Mail.Poll = 0 // the service's own interval applies
		c.Options.OAuth.TokenURLs = map[string]string{"google": token.srv.URL + "/token"}
	}, replyWith("on it"))
}

func postTo(h *mailHarness, t *testing.T, target, bearer, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(body))
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.bridge.Webhook().ServeHTTP(rec, r)
	return rec
}

// firstGmailRound waits until the receiver's first synchronization finished
// and a later round has read the history from the stored id, then returns.
func firstGmailRound(t *testing.T, h *mailHarness, gmail *fakeGmail, keys *googleKeys) {
	t.Helper()
	waitFor(t, "first synchronization", func() bool { return gmail.count("GET /users/me/messages") >= 1 })
	// A push that is authenticated but not a Gmail notification only wakes
	// the receiver: the round it runs reads history, which needs the id the
	// first round stored.
	waitFor(t, "a round that reads history", func() bool {
		assert.Equal(t, http.StatusNoContent, postTo(h, t, "/", keys.token(t, keys.key, nil), "{}").Code)
		return gmail.count("GET /users/me/history") >= 1
	})
	// The wakes above may still be running rounds: let them finish, so what
	// a test sees afterwards is its own doing.
	for prev := -1; prev != gmail.count("GET /users/me/history"); {
		prev = gmail.count("GET /users/me/history")
		time.Sleep(150 * time.Millisecond)
	}
}

func TestGooglePushIsMountedAndTheReceiverRunsNextToIt(t *testing.T) {
	gmail, keys := newFakeGmail(t), newGoogleKeys(t)
	h := newGooglePushHarness(t, gmail, keys)
	require.True(t, h.bridge.Receives(), "the receiver stays: polling is the safety net")
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "the watch on the topic", func() bool { return gmail.count("POST /users/me/watch") >= 1 })
	assert.Equal(t, http.StatusUnauthorized, postTo(h, t, "/", "", pubsubBody()).Code,
		"the route is the adapter's, not a 404: it asks for the push token")
}

func TestGooglePushWithAVerifiedTokenIngestsAndWakesTheReceiver(t *testing.T) {
	gmail, keys := newFakeGmail(t), newGoogleKeys(t)
	h := newGooglePushHarness(t, gmail, keys)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	firstGmailRound(t, h, gmail, keys)
	require.Empty(t, h.exec.calls())

	// The mail is in the history and the next poll is an hour away.
	gmail.add("g2", "t2", rfc822{from: mailPeer, to: mailBox, subject: "Pushed", body: "from pub/sub", messageID: "<g2@example.com>"}.bytes(), true)
	rounds := gmail.count("GET /users/me/history")
	rec := postTo(h, t, "/", keys.token(t, keys.key, nil), pubsubBody())
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	waitFor(t, "the action ran for the pushed mail", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "from pub/sub", h.exec.calls()[0].Message.Text)
	// The handler reads one history page itself; the receiver, woken, reads
	// it again: that is the second read.
	waitFor(t, "the woken receiver's round", func() bool { return gmail.count("GET /users/me/history") >= rounds+2 })
}

func TestGooglePushWakeAloneRunsTheReceiverRound(t *testing.T) {
	gmail, keys := newFakeGmail(t), newGoogleKeys(t)
	h := newGooglePushHarness(t, gmail, keys)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	firstGmailRound(t, h, gmail, keys)

	gmail.add("g3", "t3", rfc822{from: mailPeer, to: mailBox, subject: "Woken", body: "found by the woken round", messageID: "<g3@example.com>"}.bytes(), true)
	// A body that is not a Gmail notification, authenticated: the handler
	// reads nothing and only wakes the receiver, so the round is its doing.
	require.Equal(t, http.StatusNoContent, postTo(h, t, "/", keys.token(t, keys.key, nil), "{}").Code)
	waitFor(t, "the mail the woken round read", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "found by the woken round", h.exec.calls()[0].Message.Text)
}

func TestGooglePushRejectsABadOrAbsentTokenAndWakesNothing(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	gmail, keys := newFakeGmail(t), newGoogleKeys(t)
	h := newGooglePushHarness(t, gmail, keys)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	firstGmailRound(t, h, gmail, keys)

	cases := map[string]struct {
		token string
		want  int
	}{
		"absent":          {"", http.StatusUnauthorized},
		"garbage":         {"a.b.c", http.StatusForbidden},
		"foreign key":     {keys.token(t, other, nil), http.StatusForbidden},
		"wrong audience":  {keys.token(t, keys.key, func(c map[string]any) { c["aud"] = "https://evil.example.com/" }), http.StatusForbidden},
		"wrong account":   {keys.token(t, keys.key, func(c map[string]any) { c["email"] = "mallory@evil.iam.gserviceaccount.com" }), http.StatusForbidden},
		"wrong issuer":    {keys.token(t, keys.key, func(c map[string]any) { c["iss"] = "https://evil.example.com" }), http.StatusForbidden},
		"unverified mail": {keys.token(t, keys.key, func(c map[string]any) { c["email_verified"] = false }), http.StatusForbidden},
		"expired":         {keys.token(t, keys.key, func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }), http.StatusForbidden},
	}
	gmail.add("g4", "t4", rfc822{from: mailPeer, to: mailBox, subject: "Forged", body: "must not run", messageID: "<g4@example.com>"}.bytes(), true)
	before := gmail.count("GET /users/me/history")
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, postTo(h, t, "/", c.token, pubsubBody()).Code)
		})
	}
	// A wake would run a round that reads the history and the mail in it.
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, before, gmail.count("GET /users/me/history"), "a rejected push reached Gmail or woke the receiver")
	assert.Empty(t, h.exec.calls(), "a rejected push ran the action")
}

func TestGooglePushOffKeepsTheWebhookRefused(t *testing.T) {
	gmail, token := newFakeGmail(t), googleToken(t)
	h := newGoogleHarness(t, gmail, token, googleService())
	rec := postTo(h, t, "/", "any-token", pubsubBody())
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGoogleChannelCarriesPushAndPollInterval(t *testing.T) {
	ext, _, err := googleChannel(pushGoogleService().Options, nil)
	require.NoError(t, err)
	var cfg google.Config
	require.NoError(t, json.Unmarshal(ext.Data, &cfg))
	assert.Equal(t, pushTopic, cfg.Topic)
	assert.Equal(t, pushAudience, cfg.PushAudience)
	assert.Equal(t, pushAccount, cfg.PushServiceAccount)
	assert.Equal(t, int64(3600000), cfg.PollIntervalMS)

	ext, _, err = googleChannel(googleService().Options, nil)
	require.NoError(t, err)
	cfg = google.Config{}
	require.NoError(t, json.Unmarshal(ext.Data, &cfg))
	assert.Empty(t, cfg.Topic)
	assert.Zero(t, cfg.PollIntervalMS, "unset leaves the adapter's five minutes")
}

func TestMailPollIntervalReachesTheAdapterAndTheHostSeamWins(t *testing.T) {
	for name, tc := range map[string]struct {
		channel func(map[string]string, func(string) (string, bool)) (model.Extension, string, error)
		options map[string]string
	}{
		"google.mail":    {googleChannel, map[string]string{}},
		"microsoft.mail": {microsoftChannel, map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.options[core.OptionMailPollIntervalMS] = "45000"
			ext, _, err := tc.channel(tc.options, nil)
			require.NoError(t, err)
			var cfg struct {
				PollIntervalMS int64 `json:"poll_interval_ms"`
			}
			require.NoError(t, json.Unmarshal(ext.Data, &cfg))
			assert.Equal(t, int64(45000), cfg.PollIntervalMS)

			// A test seam on the host overrides the operator's value.
			ext, err = tuneMailPoll("poll_interval_ms")(ext, Options{Mail: MailOptions{Poll: 25 * time.Millisecond}})
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(ext.Data, &cfg))
			assert.Equal(t, int64(25), cfg.PollIntervalMS)

			tc.options[core.OptionMailPollIntervalMS] = "29999"
			_, _, err = tc.channel(tc.options, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), core.OptionMailPollIntervalMS)
		})
	}
}

func TestMailPollIntervalOutOfBoundsIsRefusedAtStart(t *testing.T) {
	for _, bad := range []string{"1000", "29999", "3600001", "5m"} {
		svc := googleService()
		svc.Options[core.OptionMailPollIntervalMS] = bad
		_, err := New(t.Context(), Config{
			Service: svc, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")}, Store: googleSecrets, Host: &core.UmaHostConfig{},
		})
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), core.OptionMailPollIntervalMS)
	}
}

// graphState are the pieces of a Graph notification the tests send.
func graphNotification(state, event, id string) string {
	n := map[string]any{"subscriptionId": "sub-1", "clientState": state, "tenantId": mailTenant}
	if event != "" {
		n["lifecycleEvent"] = event
	} else {
		n["changeType"] = "created"
		n["resource"] = "Users/me/Messages/" + id
		n["resourceData"] = map[string]string{"id": id}
	}
	body, _ := json.Marshal(map[string]any{"value": []any{n}})
	return string(body)
}

func pushMicrosoftService() *core.ServiceConfig {
	svc := microsoftService()
	svc.Options[core.OptionMailNotificationURL] = graphWebhook
	svc.Options[core.OptionMailPollIntervalMS] = "3600000"
	svc.Env[core.EnvMicrosoftNotificationSecret] = "secret:GRAPH_NOTIFICATION_SECRET"
	return svc
}

func newMicrosoftPushHarness(t *testing.T, graph *fakeOutlook) *mailHarness {
	t.Helper()
	token := microsoftToken(t)
	store := mailStore(map[string]string{
		"MICROSOFT_CLIENT_SECRET": "msecret-0123456789", "MICROSOFT_REFRESH_TOKEN": "mrefresh-0123456789",
		"GRAPH_NOTIFICATION_SECRET": graphSecret,
	})
	return newMailHarness(t, pushMicrosoftService(), store, func(c *Config) {
		c.Options.Mail.GraphEndpoint = graph.srv.URL
		c.Options.Mail.Poll = 0
		c.Options.OAuth.TokenURLs = map[string]string{"microsoft": token.srv.URL + "/token"}
	}, replyWith("on it"))
}

// subscribedState waits for the receiver to subscribe and returns the
// clientState it gave Graph.
func subscribedState(t *testing.T, graph *fakeOutlook) string {
	t.Helper()
	waitFor(t, "the subscription", func() bool {
		return len(graph.subscriptions()) >= 1 && graph.count("GET /me/mailFolders/inbox/messages/delta") >= 1
	})
	sub := graph.subscriptions()[0]
	assert.Equal(t, graphWebhook, sub["notificationUrl"])
	state, _ := sub["clientState"].(string)
	require.NotEmpty(t, state)
	assert.NotContains(t, state, graphSecret, "the secret itself never reaches Graph")
	return state
}

func TestMicrosoftPushAnswersTheValidationHandshake(t *testing.T) {
	graph := newFakeOutlook(t)
	h := newMicrosoftPushHarness(t, graph)
	require.True(t, h.bridge.Receives())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	subscribedState(t, graph)

	rec := postTo(h, t, "/?validationToken=abc%20def%2Bghi", "", "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "abc def+ghi", rec.Body.String(), "the decoded token, verbatim")
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/plain")
	assert.Empty(t, h.exec.calls())
}

func TestMicrosoftPushRejectsAWrongClientStateAndAcceptsTheRight(t *testing.T) {
	graph := newFakeOutlook(t)
	h := newMicrosoftPushHarness(t, graph)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	state := subscribedState(t, graph)

	graph.add("AAMk-push", rfc822{from: mailPeer, to: mailBox, subject: "Pushed", body: "from graph", messageID: "<p1@example.com>"})
	for name, wrong := range map[string]string{"absent": "", "another": "not-the-state", "the secret": graphSecret, "a prefix": state[:len(state)-1]} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, http.StatusForbidden, postTo(h, t, "/", "", graphNotification(wrong, "", "AAMk-push")).Code)
		})
	}
	time.Sleep(300 * time.Millisecond)
	assert.Empty(t, h.exec.calls(), "a notification with a wrong clientState ran the action")

	assert.Equal(t, http.StatusAccepted, postTo(h, t, "/", "", graphNotification(state, "", "AAMk-push")).Code)
	waitFor(t, "the action ran for the notified mail", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "from graph", h.exec.calls()[0].Message.Text)
	assert.Equal(t, "graph:AAMk-push", h.exec.calls()[0].Message.ID)
}

func TestMicrosoftPushLifecycleNotificationWakesTheReceiver(t *testing.T) {
	graph := newFakeOutlook(t)
	h := newMicrosoftPushHarness(t, graph)
	stop := h.receive(t)
	defer func() { _ = stop() }()
	state := subscribedState(t, graph)

	rounds := graph.count("GET /me/mailFolders/inbox/messages/delta")
	graph.add("AAMk-missed", rfc822{from: mailPeer, to: mailBox, subject: "Missed", body: "found by delta", messageID: "<p2@example.com>"})
	assert.Equal(t, http.StatusForbidden, postTo(h, t, "/", "", graphNotification("forged", "missed", "")).Code)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, rounds, graph.count("GET /me/mailFolders/inbox/messages/delta"), "a forged lifecycle notification woke the receiver")

	assert.Equal(t, http.StatusAccepted, postTo(h, t, "/", "", graphNotification(state, "missed", "")).Code)
	waitFor(t, "the delta round after the wake", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "found by delta", h.exec.calls()[0].Message.Text)
}

func TestMicrosoftPushOffKeepsTheWebhookRefused(t *testing.T) {
	graph, token := newFakeOutlook(t), microsoftToken(t)
	h := newMicrosoftHarness(t, graph, token, microsoftService())
	rec := postTo(h, t, "/?validationToken=x", "", graphNotification("anything", "", "m"))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, graph.subscriptions())
}

func TestMicrosoftChannelCarriesPushAndRequiresASecret(t *testing.T) {
	binding := func(name string) (string, bool) {
		if name == core.EnvMicrosoftNotificationSecret {
			return graphSecret, true
		}
		return "", false
	}
	ext, _, err := microsoftChannel(pushMicrosoftService().Options, binding)
	require.NoError(t, err)
	var cfg microsoft.Config
	require.NoError(t, json.Unmarshal(ext.Data, &cfg))
	assert.Equal(t, graphWebhook, cfg.NotificationURL)
	assert.Equal(t, int64(3600000), cfg.PollIntervalMS)

	_, _, err = microsoftChannel(pushMicrosoftService().Options, func(string) (string, bool) { return "", false })
	require.Error(t, err)
	assert.Contains(t, err.Error(), core.EnvMicrosoftNotificationSecret)
	_, _, err = microsoftChannel(pushMicrosoftService().Options, func(string) (string, bool) { return "short", true })
	require.Error(t, err)
	assert.Contains(t, err.Error(), fmt.Sprint(core.MinNotificationSecretBytes))
	assert.NotContains(t, err.Error(), "short", "the secret is never quoted")

	ext, _, err = microsoftChannel(microsoftService().Options, nil)
	require.NoError(t, err)
	cfg = microsoft.Config{}
	require.NoError(t, json.Unmarshal(ext.Data, &cfg))
	assert.Empty(t, cfg.NotificationURL, "off by default, and then no secret is read")
}
