package messenger

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

const (
	umaSlackSecret = "signing-fixture" // #nosec G101 -- fixture value
	umaSlackTeam   = "T0123ABCD"
)

// umaSlackService is a Slack service with replies off: nothing it receives
// is answered, so no test of it reaches slack.com.
func umaSlackService(id string) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: id, Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvSlackBotToken:      "secret:SLACK_BOT_TOKEN",
			core.EnvSlackSigningSecret: "secret:SLACK_SIGNING_SECRET",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     "slack.chat",
			core.OptionSlackTeamID:    umaSlackTeam,
			core.OptionSlackBotUserID: "U0BOT0001",
			"default_action":          "triage",
			"receive":                 "webhook",
			"reply":                   "none",
		},
	}
}

func (r *umaRoutes) postSlack(t *testing.T, body []byte, stamp time.Time, secret string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/slack-uma/webhook", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		ts := strconv.FormatInt(stamp.Unix(), 10)
		m := hmac.New(sha256.New, []byte(secret))
		m.Write([]byte("v0:" + ts + ":"))
		m.Write(body)
		req.Header.Set("X-Slack-Request-Timestamp", ts)
		req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(m.Sum(nil)))
	}
	return r.do(t, req)
}

func umaSlackEvent(eventID, text string) []byte {
	b, _ := json.Marshal(map[string]any{
		"type": "event_callback", "team_id": umaSlackTeam, "event_id": eventID,
		"event": map[string]any{
			"type": "message", "channel": "C0ROOM0001", "channel_type": "channel", "user": "U0USER0001",
			"text": text, "ts": fmt.Sprintf("%d.000100", time.Now().Unix()),
		},
	})
	return b
}

func TestUmaRoute_SlackVerifiesRequestSignatureAndAnswersTheChallenge(t *testing.T) {
	r := newUmaRoutes(t)
	t.Setenv("SLACK_BOT_TOKEN", "xoxb-fixture")
	t.Setenv("SLACK_SIGNING_SECRET", umaSlackSecret)
	require.NoError(t, core.SaveService(umaSlackService("slack-uma")))
	challenge := []byte(`{"type":"url_verification","challenge":"3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P"}`)

	ok := r.postSlack(t, challenge, time.Now(), umaSlackSecret)
	require.Equal(t, http.StatusOK, ok.Code, ok.Body.String())
	assert.Equal(t, "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P", strings.TrimSpace(ok.Body.String()))

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"unsigned":     r.postSlack(t, challenge, time.Time{}, ""),
		"wrong secret": r.postSlack(t, challenge, time.Now(), "another-secret"),
		"stale":        r.postSlack(t, challenge, time.Now().Add(-10*time.Minute), umaSlackSecret),
	} {
		assert.Equal(t, http.StatusUnauthorized, rec.Code, name)
		assert.NotContains(t, rec.Body.String(), "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P", name)
	}
}

func TestUmaRoute_SlackEventRunsTheActionOnlyWhenSigned(t *testing.T) {
	r := newUmaRoutes(t)
	t.Setenv("SLACK_BOT_TOKEN", "xoxb-fixture")
	t.Setenv("SLACK_SIGNING_SECRET", umaSlackSecret)
	require.NoError(t, core.SaveService(umaSlackService("slack-uma")))

	forged := r.postSlack(t, umaSlackEvent("Ev0001", "forged"), time.Now(), "another-secret")
	assert.Equal(t, http.StatusUnauthorized, forged.Code)
	assert.Equal(t, http.StatusUnauthorized, r.postSlack(t, umaSlackEvent("Ev0002", "unsigned"), time.Time{}, "").Code)

	good := r.postSlack(t, umaSlackEvent("Ev0003", "hello"), time.Now(), umaSlackSecret)
	require.Equal(t, http.StatusOK, good.Code, good.Body.String())
	umaWait(t, "action run", func() bool { return len(r.core.calls()) == 1 })
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, r.core.calls(), 1, "the forged and unsigned events never ran")
	assert.Equal(t, "triage", r.core.calls()[0].ActionID)
}
