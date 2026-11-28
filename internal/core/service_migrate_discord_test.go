package core

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core/msgroute"
)

const (
	migKey     = "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60" // #nosec G101 -- a public key fixture
	migToken   = "literal-bot-token-never-printed"                                  // #nosec G101 -- fixture value
	migApp     = "1000000000000000001"
	migBotUser = "1100000000000000001"
)

// nativeDiscord is a service of the retired native Discord provider, as
// `service add --type discord` saved it, with mutations applied.
func nativeDiscord(mutate func(*ServiceConfig)) *ServiceConfig {
	svc := &ServiceConfig{
		ID: "discord-support", Type: "message", Adapter: "discord", Profile: "assistant",
		Env: map[string]string{"DISCORD_BOT_TOKEN": "secret:DISCORD_BOT_TOKEN"},
		Options: map[string]string{
			"default_action": "assistant=handle_discord",
			"reply":          "text",
		},
	}
	if mutate != nil {
		mutate(svc)
	}
	return svc
}

func TestDiscordMigration(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*ServiceConfig)
		wantReceive string
		wantKey     string // the DISCORD_PUBLIC_KEY binding, "" for none
		wantMissing []string
		// notIn are option keys the result must not carry.
		notIn []string
	}{
		{
			name:        "webhook service",
			wantReceive: "gateway",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name: "receive unset",
			mutate: func(s *ServiceConfig) {
				delete(s.Options, "receive")
			},
			wantReceive: "gateway",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name:        "polling service",
			mutate:      func(s *ServiceConfig) { s.Options["receive"] = "polling" },
			wantReceive: "gateway",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name: "interaction receive with the key bound",
			mutate: func(s *ServiceConfig) {
				s.Options["receive"] = "interaction"
				s.Env["DISCORD_PUBLIC_KEY"] = "secret:DISCORD_PUBLIC_KEY"
			},
			wantReceive: "interactions",
			wantKey:     "secret:DISCORD_PUBLIC_KEY",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name: "interactions spelled the other ways",
			mutate: func(s *ServiceConfig) {
				s.Options["receive"] = " Discord-Interactions "
				s.Env["DISCORD_PUBLIC_KEY"] = migKey
			},
			wantReceive: "interactions",
			wantKey:     migKey,
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name: "key held in an option moves to the binding",
			mutate: func(s *ServiceConfig) {
				s.Options["receive"] = "interaction"
				s.Options["discord_public_key"] = migKey
			},
			wantReceive: "interactions",
			wantKey:     migKey,
			wantMissing: []string{"application_id", "bot_user_id"},
			notIn:       []string{"discord_public_key"},
		},
		{
			name: "key named by a variable option",
			mutate: func(s *ServiceConfig) {
				s.Options["receive"] = "interaction"
				s.Options["interaction_public_key_env"] = "MY_APP_KEY"
			},
			wantReceive: "interactions",
			wantKey:     "secret:MY_APP_KEY",
			wantMissing: []string{"application_id", "bot_user_id"},
			notIn:       []string{"interaction_public_key_env"},
		},
		{
			name: "key bound as an env reference",
			mutate: func(s *ServiceConfig) {
				s.Options["receive"] = "interaction"
				s.Env["DISCORD_PUBLIC_KEY"] = "env:MY_APP_KEY"
			},
			wantReceive: "interactions",
			wantKey:     "secret:MY_APP_KEY",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name:        "interaction receive without a key",
			mutate:      func(s *ServiceConfig) { s.Options["receive"] = "interaction" },
			wantReceive: "interactions",
			wantMissing: []string{"application_id", "bot_user_id", "DISCORD_PUBLIC_KEY"},
		},
		{
			name: "gateway service keeps a bound key for later",
			mutate: func(s *ServiceConfig) {
				s.Env["DISCORD_PUBLIC_KEY"] = "secret:DISCORD_PUBLIC_KEY"
			},
			wantReceive: "gateway",
			wantKey:     "secret:DISCORD_PUBLIC_KEY",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
		{
			name: "relay authentication has no replacement",
			mutate: func(s *ServiceConfig) {
				s.Options["auth_scheme"] = "bearer"
				s.Options["auth_token"] = "relay-literal-secret-0123456789"
				s.Options["auth_token_env"] = "RELAY_TOKEN"
				s.Options["signature_secret_env"] = "RELAY_SIGNING"
				s.Options["timestamp_header"] = "X-Relay-Time"
				s.Options["timestamp_tolerance"] = "2m"
				s.Options["require_replay_check"] = "true"
			},
			wantReceive: "gateway",
			wantMissing: []string{"application_id", "bot_user_id"},
			notIn:       []string{"auth_scheme", "auth_token", "auth_token_env", "signature_secret_env", "timestamp_header", "timestamp_tolerance", "require_replay_check"},
		},
		{
			name: "application and bot user already known",
			mutate: func(s *ServiceConfig) {
				s.Options["application_id"] = migApp
				s.Options["bot_user_id"] = migBotUser
			},
			wantReceive: "gateway",
		},
		{
			name: "only the bot user known",
			mutate: func(s *ServiceConfig) {
				s.Options["bot_user_id"] = migBotUser
			},
			wantReceive: "gateway",
			wantMissing: []string{"application_id"},
		},
		{
			name:        "no bot token binding",
			mutate:      func(s *ServiceConfig) { delete(s.Env, "DISCORD_BOT_TOKEN") },
			wantReceive: "gateway",
			wantMissing: []string{"DISCORD_BOT_TOKEN", "application_id", "bot_user_id"},
		},
		{
			name: "allowlists and guild gating carry over",
			mutate: func(s *ServiceConfig) {
				s.Options["allowed_channels"] = "1200000000000000002"
				s.Options["allowed_guilds"] = "1300000000000000003"
				s.Options["allowed_numbers"] = "1400000000000000004"
				s.Env["DISCORD_BOT_TOKEN"] = migToken
				s.Labels = map[string]string{"team": "support"}
				s.Description = "support bot"
			},
			wantReceive: "gateway",
			wantMissing: []string{"application_id", "bot_user_id"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := nativeDiscord(tc.mutate)
			before := cloneForCompare(svc)

			migrate, ok := ServiceMigrationFor(svc)
			require.True(t, ok, "the retired pair has a migration")
			got, missing := migrate(svc)

			assert.Equal(t, before, cloneForCompare(svc), "the old service is not mutated")
			assert.Equal(t, AdapterUma, got.Adapter)
			assert.Equal(t, svc.ID, got.ID)
			assert.Equal(t, svc.Type, got.Type)
			assert.Equal(t, svc.Profile, got.Profile)
			assert.Equal(t, UmaAdapterDiscord, got.Options["uma_adapter"])
			assert.Equal(t, tc.wantReceive, got.Options["receive"])
			assert.Equal(t, tc.wantKey, got.Env[EnvDiscordPublicKey])
			assert.Equal(t, tc.wantMissing, missing)
			for _, option := range tc.notIn {
				assert.NotContains(t, got.Options, option)
			}
			for _, kept := range []string{"default_action", "reply", "allowed_channels", "allowed_guilds", "allowed_numbers"} {
				assert.Equal(t, svc.Options[kept], got.Options[kept], kept)
			}
			assert.Equal(t, svc.Env[EnvDiscordBotToken], got.Env[EnvDiscordBotToken], "the token binding keeps its name and value")
			assert.Equal(t, svc.Labels, got.Labels)
			assert.Equal(t, svc.Description, got.Description)

			// What is reported are names: never a value, a secret or a key.
			for _, name := range missing {
				assert.NotContains(t, name, migToken)
				assert.NotContains(t, name, migKey)
				assert.NotContains(t, name, "relay-literal-secret")
			}
			assert.NotContains(t, fmt.Sprint(missing), migToken)

			// Once the reported names are supplied the service is valid.
			supplyDiscordMissing(got, missing)
			result := ValidateServiceConfig(got)
			assert.True(t, result.Valid, "issues after supplying %v: %v", missing, result.Issues)
			spec, found := UmaAdapterSpecForService(got)
			require.True(t, found)
			assert.Equal(t, tc.wantReceive == "gateway", UmaReceiverService(got) && spec.Key == UmaAdapterDiscord)
		})
	}
}

// supplyDiscordMissing fills in what a migration reported, as an operator
// would with `service` options and bindings.
func supplyDiscordMissing(svc *ServiceConfig, missing []string) {
	for _, name := range missing {
		switch name {
		case EnvDiscordBotToken:
			svc.Env[name] = "secret:DISCORD_BOT_TOKEN"
		case EnvDiscordPublicKey:
			svc.Env[name] = "secret:DISCORD_PUBLIC_KEY"
		case OptionDiscordApplicationID:
			svc.Options[name] = migApp
		case OptionDiscordBotUserID:
			svc.Options[name] = migBotUser
		}
	}
}

func cloneForCompare(svc *ServiceConfig) map[string]any {
	return map[string]any{
		"env": maps.Clone(svc.Env), "options": maps.Clone(svc.Options), "adapter": svc.Adapter,
		"labels": maps.Clone(svc.Labels), "id": svc.ID,
	}
}

func TestDiscordMigrationOfARouteTableServiceKeepsTheRouting(t *testing.T) {
	svc := nativeDiscord(func(s *ServiceConfig) {
		delete(s.Options, "default_action")
	})
	svc.Routing = &msgroute.Config{Routes: []msgroute.Route{
		{Match: "1400000000000000004", Profile: "acme", Action: "inbox"},
		{Match: "unknown", Profile: "triage", Action: "triage"},
	}}

	migrate, ok := ServiceMigrationFor(svc)
	require.True(t, ok)
	got, missing := migrate(svc)
	assert.Same(t, svc.Routing, got.Routing, "routing is the old service's own table, not a copy with invented rules")
	supplyDiscordMissing(got, missing)
	assert.True(t, ValidateServiceConfig(got).Valid)
}

func TestDiscordIsRetired(t *testing.T) {
	assert.Contains(t, RetiredServiceAdapters(), "message/discord")
	_, ok := ServiceMigrationFor(&ServiceConfig{Type: "message", Adapter: "discord"})
	assert.True(t, ok)
	_, ok = ServiceMigrationFor(&ServiceConfig{Type: "message", Adapter: AdapterUma})
	assert.False(t, ok, "a uma service is not retired")
}

func TestDiscordMigrationNeverEchoesASecret(t *testing.T) {
	svc := nativeDiscord(func(s *ServiceConfig) {
		s.Env["DISCORD_BOT_TOKEN"] = migToken
		s.Options["receive"] = "interaction"
		s.Options["discord_public_key"] = migKey
		s.Options["auth_token"] = "relay-literal-secret-0123456789"
	})
	migrate, _ := ServiceMigrationFor(svc)
	_, missing := migrate(svc)
	out := strings.Join(missing, ",")
	for _, secret := range []string{migToken, migKey, "relay-literal-secret"} {
		assert.NotContains(t, out, secret)
	}
}
