package core

import (
	"reflect"
	"testing"
)

// TestConfigFieldDocsPinned asserts the generated Fields table content:
// every Config leaf is classified (nil error) and the documented rows
// match the docs/dev/configuration.md table exactly, in struct order.
func TestConfigFieldDocsPinned(t *testing.T) {
	docs, err := ConfigFieldDocs()
	if err != nil {
		t.Fatalf("ConfigFieldDocs: %v", err)
	}
	want := []ConfigFieldDoc{
		{
			Path:        "prefix",
			Default:     "`APS`",
			Description: "Prefix for environment variables injected into sessions",
		},
		{
			Path:        "isolation.default_level",
			Default:     "`process`",
			Description: "Stored only; no run path reads it. A profile without a level runs at `process`",
		},
		{
			Path:        "isolation.fallback_enabled",
			Default:     "`true`",
			Description: "Stored only; no run path reads it, and there is no fallback to a lower level",
		},
		{
			Path:        "capability_sources",
			Default:     "`[]`",
			Description: "Additional directories to search for capability definitions",
		},
		{
			Path:        "uma.relay.callback_hosts",
			Default:     "`[]`",
			Description: "Hosts (`host` or `host:port`, as in the URL) a `relay.messages` service's `callback_url` may name; empty allows none",
		},
		{
			Path:        "uma.relay.allow_http",
			Default:     "`false`",
			Description: "Allow `http` callback URLs for `relay.messages`; local development only, the callback credential travels in clear text",
		},
		{
			Path:        "messaging.agent_messages.mode",
			Default:     "`mention`",
			Description: "Which chat messages sent by other agents (bot accounts) an agent runs: `mention` (only those that mention it), `none`, `all` or `topics` (those that mention it or match a topic). A profile's own `messaging.agent_messages` wins; see [Agent messages](#agent-messages)",
		},
		{
			Path:        "messaging.agent_messages.topics.hashtags",
			Default:     "`[]`",
			Description: "`topics` mode: hashtags (`deploys` or `#deploys`, case-insensitive) that let an agent message run",
		},
		{
			Path:        "messaging.agent_messages.topics.channels",
			Default:     "`[]`",
			Description: "`topics` mode: channels, by id or name, whose agent messages run",
		},
		{
			Path:        "messaging.agent_messages.topics.threads",
			Default:     "`[]`",
			Description: "`topics` mode: thread ids whose agent messages run",
		},
		{
			Path:        "messaging.agent_messages.topics.senders",
			Default:     "`[]`",
			Description: "`topics` mode: senders, by platform user id or agent name, whose messages run",
		},
	}
	if !reflect.DeepEqual(docs, want) {
		t.Errorf("ConfigFieldDocs mismatch:\n got: %#v\nwant: %#v", docs, want)
	}
}

// TestConfigFieldExclusionsHaveLocations asserts every out-of-table
// field names the place that documents it instead.
func TestConfigFieldExclusionsHaveLocations(t *testing.T) {
	for path, where := range configFieldsOutOfTable {
		if where == "" {
			t.Errorf("excluded config field %q has no documentation location", path)
		}
	}
}

// TestConfigLeavesRecursion sanity-checks the reflection walk: nested
// struct fields must surface as dotted leaf paths.
func TestConfigLeavesRecursion(t *testing.T) {
	leaves := configLeaves(reflect.TypeOf(Config{}), "")
	got := map[string]bool{}
	for _, l := range leaves {
		got[l] = true
	}
	for _, path := range []string{
		"prefix",
		"isolation.default_level",
		"secrets.token_env",
		"profile.avatar.provider",
		"idempotency.ttl",
	} {
		if !got[path] {
			t.Errorf("configLeaves missing expected leaf %q (leaves: %v)", path, leaves)
		}
	}
}
