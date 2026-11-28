package messenger

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

const retiredSecret = "retired-service-literal-secret" // #nosec G101 -- fixture value

func init() {
	// A retired pair of the tests' own: serve is generic over the registry.
	core.RegisterServiceMigration("message", "fakeretired", func(svc *core.ServiceConfig) (*core.ServiceConfig, []string) {
		return svc, nil
	})
}

func retiredService(id string) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: id, Type: "message", Adapter: "fakeretired", Profile: "assistant",
		Env:     map[string]string{"FAKE_TOKEN": retiredSecret},
		Options: map[string]string{"default_action": "triage", "tenant_id": "tenant-detail"},
	}
}

// The webhook route of a retired adapter answers 410 Gone for every method,
// with a body that names the command and none of the configuration.
func TestRetiredService_WebhookRouteAnswers410(t *testing.T) {
	r := newRxRig(t, newTgBots(rxOKToken), 0, 0)
	require.NoError(t, core.SaveService(retiredService("old")))

	for _, method := range []string{http.MethodPost, http.MethodGet} {
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, httptest.NewRequest(method, "/services/old/webhook", strings.NewReader(`{}`)))
		assert.Equal(t, http.StatusGone, rec.Code, method)
		body := rec.Body.String()
		assert.Contains(t, body, "aps migrate services", method)
		for _, leak := range []string{"fakeretired", "assistant", retiredSecret, "tenant-detail", "FAKE_TOKEN"} {
			assert.NotContains(t, body, leak, "the body must not carry configuration")
		}
	}
}

// A service that is not retired keeps its answers: an unknown service is 404
// and a uma service is not touched by the retired check.
func TestRetiredService_OtherRoutesUnchanged(t *testing.T) {
	r := newRxRig(t, newTgBots(rxOKToken), 0, 0)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services/absent/webhook", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))
	rec = httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services/tg-poll/webhook", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusNotFound, rec.Code, "a polling service takes no webhook, as before")
}

// Serve logs a retired service once, at start, with the hint, starts no
// receiver for it and still starts the receivers of the other services.
func TestRetiredService_ServeLogsOnceAndSkips(t *testing.T) {
	api := newTgBots(rxOKToken)
	r := newRxRig(t, api, 0, 0)
	require.NoError(t, core.SaveService(retiredService("old")))
	require.NoError(t, core.SaveService(retiredService("older")))
	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))

	require.NoError(t, r.adapter.StartReceivers(t.Context()))
	umaWait(t, "the healthy receiver polls", func() bool { return api.polls(rxOKToken) >= 1 })

	logs := r.logs.String()
	assert.Equal(t, 2, strings.Count(logs, "service not served"), "one line per retired service:\n%s", logs)
	for _, id := range []string{"old", "older"} {
		assert.Len(t, regexp.MustCompile(`service=`+id+`\b`).FindAllString(logs, -1), 1, "service %s logged once:\n%s", id, logs)
	}
	assert.Contains(t, logs, "aps migrate services")
	assert.NotContains(t, logs, retiredSecret)
	assert.ElementsMatch(t, []string{"tg-poll"}, r.receiverIDs(), "no receiver for a retired service")
}
