package messenger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

func rxGmailService(id string, push bool) *core.ServiceConfig {
	svc := &core.ServiceConfig{
		ID: id, Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{core.EnvGoogleClientID: "client-id", core.EnvGoogleRefreshToken: "refresh-token-0123456789"},
		Options: map[string]string{
			core.OptionUmaAdapter: core.UmaAdapterGoogleMail, "default_action": "triage", "reply": "text",
			core.OptionAllowedSenders: "*@example.com",
		},
	}
	if push {
		svc.Options[core.OptionMailTopic] = "projects/aps-test/topics/gmail"
		svc.Options[core.OptionMailPushAudience] = "https://aps.example.com/services/" + id + "/webhook"
		svc.Options[core.OptionMailPushServiceAccount] = "push@aps-test.iam.gserviceaccount.com"
	}
	return svc
}

func postWebhook(r *rxRig, t *testing.T, id, bearer string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/"+id+"/webhook", strings.NewReader("{}"))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec.Code
}

func TestUmaReceivers_MailPushMountsTheWebhookOnTheReceiversBridge(t *testing.T) {
	r := newRxRig(t, newTgBots(), 0, 0)
	// A token endpoint that refuses: the receiver of these services never gets
	// as far as the mailbox, and nothing leaves the test.
	deny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusBadRequest)
	}))
	defer deny.Close()
	r.adapter.uma.options.OAuth.TokenURLs = map[string]string{"google": deny.URL}
	require.NoError(t, core.SaveService(rxGmailService("gmail-push", true)))
	require.NoError(t, core.SaveService(rxGmailService("gmail-poll", false)))

	assert.Equal(t, http.StatusServiceUnavailable, postWebhook(r, t, "gmail-push", ""),
		"until its receiver runs, the push is retried by the provider")
	assert.Equal(t, http.StatusNotFound, postWebhook(r, t, "gmail-poll", ""), "push off: the route stays refused")

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.ElementsMatch(t, []string{"gmail-push", "gmail-poll"}, r.receiverIDs())

	// The adapter answers for itself: it asks for the push token.
	umaWait(t, "the push webhook", func() bool { return postWebhook(r, t, "gmail-push", "") == http.StatusUnauthorized })
	assert.Equal(t, http.StatusNotFound, postWebhook(r, t, "gmail-poll", ""), "still refused with its receiver running")
	assert.Equal(t, http.StatusNotFound, postWebhook(r, t, "gmail-poll", "a-token"))

	r.stopWithin(t, cancel)
	assert.Equal(t, http.StatusServiceUnavailable, postWebhook(r, t, "gmail-push", ""), "no receiver, no push webhook")
}
