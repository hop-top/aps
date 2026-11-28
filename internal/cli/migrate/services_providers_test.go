package migrate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

const (
	hookSecret   = "0123456789abcdef-hook-secret" // #nosec G101 -- fixture value
	signingValue = "slack-signing-literal-value"  // #nosec G101 -- fixture value
)

// The three retired chat providers, as the command finds and moves them.
func TestMigrateServices_ChatProviders(t *testing.T) {
	isolate(t)
	save(t, &core.ServiceConfig{
		ID: "tg", Type: "message", Adapter: "telegram", Profile: "p",
		Env:     map[string]string{"TELEGRAM_BOT_TOKEN": "secret:TG_TOKEN"},
		Options: map[string]string{"default_action": "p=a", "webhook_secret_token": hookSecret, "allowed_chats": "1"},
	})
	save(t, &core.ServiceConfig{
		ID: "sl", Type: "message", Adapter: "slack", Profile: "p",
		Env:     map[string]string{"SLACK_BOT_TOKEN": "secret:SL_TOKEN"},
		Options: map[string]string{"default_action": "p=a", "signing_secret": signingValue, "bot_user_id": "U012BOT"},
	})
	save(t, &core.ServiceConfig{
		ID: "tm", Type: "message", Adapter: "teams", Profile: "p",
		Env:     map[string]string{"TEAMS_APP_ID": "secret:A", "TEAMS_APP_PASSWORD": "secret:B"},
		Options: map[string]string{"default_action": "p=a", "tenant_id": "f8cdef31-a31e-4b4a-93e4-5f571e91255a"},
	})

	out, err := runServices(t, "json")
	require.NoError(t, err)
	assert.NotContains(t, out, hookSecret)
	assert.NotContains(t, out, signingValue)
	var reports []serviceReport
	require.NoError(t, json.Unmarshal([]byte(out), &reports))
	missing := map[string][]string{}
	to := map[string]string{}
	for _, r := range reports {
		to[r.Service] = r.To
		assert.Equal(t, actionMigrated, r.Action)
		for _, m := range r.Missing {
			missing[r.Service] = append(missing[r.Service], m.Name)
		}
	}
	assert.Equal(t, map[string]string{"tg": "telegram.messages", "sl": "slack.chat", "tm": "microsoft.teams"}, to)
	assert.Equal(t, []string{"bot_username"}, missing["tg"])
	assert.Equal(t, []string{"team_id"}, missing["sl"])
	assert.Equal(t, []string{"service_url"}, missing["tm"])

	tg, err := core.LoadService("tg")
	require.NoError(t, err)
	assert.Equal(t, core.AdapterUma, tg.Adapter)
	assert.Equal(t, hookSecret, tg.Env[core.EnvTelegramWebhookSecret])
	assert.NotContains(t, tg.Options, "webhook_secret_token")
	sl, err := core.LoadService("sl")
	require.NoError(t, err)
	assert.Equal(t, signingValue, sl.Env[core.EnvSlackSigningSecret])

	// Nothing left to migrate, and the table form says so.
	out, err = runServices(t, "")
	require.NoError(t, err)
	assert.True(t, strings.Contains(out, "No services use a retired adapter"), out)
}
