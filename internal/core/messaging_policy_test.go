package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func parseProfile(t *testing.T, doc string) *Profile {
	t.Helper()
	var p Profile
	require.NoError(t, yaml.Unmarshal([]byte(doc), &p), "a bad block must not fail the file it sits in")
	return &p
}

func parseConfig(t *testing.T, doc string) *Config {
	t.Helper()
	var c Config
	require.NoError(t, yaml.Unmarshal([]byte(doc), &c))
	return &c
}

func TestAgentMessagePolicyDefaultsToMention(t *testing.T) {
	got, err := ResolveAgentMessagePolicy(&Profile{ID: "noor", DisplayName: "Noor A"}, &Config{})
	require.NoError(t, err)
	assert.Equal(t, AgentMessagesMention, got.Mode)
	assert.Equal(t, AgentMessageTopics{}, got.Topics)
	assert.Equal(t, []string{"noor", "Noor A"}, got.Names)

	got, err = ResolveAgentMessagePolicy(nil, nil)
	require.NoError(t, err)
	assert.Equal(t, AgentMessagesMention, got.Mode)
}

func TestAgentMessagePolicyProfileWinsOverConfigWinsOverDefault(t *testing.T) {
	cfgAll := parseConfig(t, "messaging:\n  agent_messages:\n    mode: all\n")
	cfgTopics := parseConfig(t, `
messaging:
  agent_messages:
    mode: topics
    topics:
      hashtags: [deploys]
      senders: [U456]
`)
	cases := []struct {
		name    string
		profile string
		cfg     *Config
		mode    string
		topics  AgentMessageTopics
	}{
		{"nothing set", "id: a\n", &Config{}, AgentMessagesMention, AgentMessageTopics{}},
		{"config over default", "id: a\n", cfgAll, AgentMessagesAll, AgentMessageTopics{}},
		{"profile over config", "id: a\nmessaging:\n  agent_messages:\n    mode: none\n", cfgAll, AgentMessagesNone, AgentMessageTopics{}},
		{"profile without mode inherits config", "id: a\nmessaging:\n  agent_messages: {}\n", cfgAll, AgentMessagesAll, AgentMessageTopics{}},
		{
			"config topics", "id: a\n", cfgTopics, AgentMessagesTopics,
			AgentMessageTopics{Hashtags: []string{"deploys"}, Senders: []string{"U456"}},
		},
		{"profile topics replace config topics", `
id: a
messaging:
  agent_messages:
    topics:
      channels: [C0123, incidents]
`, cfgTopics, AgentMessagesTopics, AgentMessageTopics{Channels: []string{"C0123", "incidents"}}},
		{
			"profile mode over config topics mode", "id: a\nmessaging:\n  agent_messages:\n    mode: mention\n", cfgTopics, AgentMessagesMention,
			AgentMessageTopics{Hashtags: []string{"deploys"}, Senders: []string{"U456"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveAgentMessagePolicy(parseProfile(t, tc.profile), tc.cfg)
			require.NoError(t, err)
			assert.Equal(t, tc.mode, got.Mode)
			assert.Equal(t, tc.topics, got.Topics)
		})
	}
}

func TestAgentMessagePolicyReadsTheDocumentedBlock(t *testing.T) {
	p := parseProfile(t, `
id: a
messaging:
  agent_messages:
    mode: topics
    topics:
      hashtags: [deploys, incidents]
      channels: [C0123, incidents]
      threads: [1700000000.000100, 42]
      senders: [U456, agent-b]
`)
	got, err := ResolveAgentMessagePolicy(p, nil)
	require.NoError(t, err)
	assert.Equal(t, AgentMessageTopics{
		Hashtags: []string{"deploys", "incidents"},
		Channels: []string{"C0123", "incidents"},
		Threads:  []string{"1700000000.000100", "42"},
		Senders:  []string{"U456", "agent-b"},
	}, got.Topics, "numbers are read as the text of an id")
}

func TestAgentMessagePolicyRejectsABadBlockNamingTheKey(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		key  string
	}{
		{"unknown mode", "mode: sometimes", "messaging.agent_messages.mode"},
		{"mode not a string", "mode: [all]", "messaging.agent_messages.mode"},
		{"mode of another case", "mode: Mention", "messaging.agent_messages.mode"},
		{"unknown key", "mod: all", "messaging.agent_messages.mod"},
		{"topics not a mapping", "mode: topics\ntopics: deploys", "messaging.agent_messages.topics"},
		{"hashtags not a list", "mode: topics\ntopics:\n  hashtags: deploys", "messaging.agent_messages.topics.hashtags"},
		{"channels with a mapping inside", "mode: topics\ntopics:\n  channels: [{a: b}]", "messaging.agent_messages.topics.channels"},
		{"unknown topic kind", "mode: topics\ntopics:\n  emojis: [x]", "messaging.agent_messages.topics.emojis"},
		{"empty entry", "mode: topics\ntopics:\n  senders: ['#']", "messaging.agent_messages.topics.senders"},
		{"block not a mapping", "[all]", "messaging.agent_messages"},
	}
	indent := func(doc string) string {
		out := ""
		for _, line := range splitLines(doc) {
			out += "    " + line + "\n"
		}
		return out
	}
	for _, tc := range cases {
		t.Run("profile "+tc.name, func(t *testing.T) {
			p := parseProfile(t, "id: a\nmessaging:\n  agent_messages:\n"+indent(tc.doc))
			if tc.name == "block not a mapping" {
				p = parseProfile(t, "id: a\nmessaging:\n  agent_messages: [all]\n")
			}
			_, err := ResolveAgentMessagePolicy(p, &Config{})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.key)
			assert.Contains(t, err.Error(), `profile "a"`)
		})
		t.Run("config "+tc.name, func(t *testing.T) {
			c := parseConfig(t, "messaging:\n  agent_messages:\n"+indent(tc.doc))
			if tc.name == "block not a mapping" {
				c = parseConfig(t, "messaging:\n  agent_messages: [all]\n")
			}
			_, err := ResolveAgentMessagePolicy(&Profile{ID: "a"}, c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.key)
			assert.Contains(t, err.Error(), "aps config")
		})
	}
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	return append(out, cur)
}

// The values are read from the files aps reads: profile.yaml under the data
// directory and config.yaml under the config directory.
func TestLoadAgentMessagePolicyFromTheFilesOnDisk(t *testing.T) {
	data, cfgHome := t.TempDir(), t.TempDir()
	t.Setenv("APS_DATA_PATH", data)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Chdir(t.TempDir())

	writeCfg := func(doc string) {
		dir := filepath.Join(cfgHome, "aps")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(doc), 0o644))
	}
	writeProfile := func(id, doc string) {
		dir := filepath.Join(data, "profiles", id)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "profile.yaml"), []byte(doc), 0o644))
	}

	got, err := LoadAgentMessagePolicy("ghost")
	require.NoError(t, err, "a profile that does not exist is known by its id")
	assert.Equal(t, AgentMessagesMention, got.Mode)
	assert.Equal(t, []string{"ghost"}, got.Names)

	writeCfg("messaging:\n  agent_messages:\n    mode: all\n")
	writeProfile("quiet", "id: quiet\ndisplay_name: Quiet One\nmessaging:\n  agent_messages:\n    mode: none\n")
	writeProfile("plain", "id: plain\n")

	got, err = LoadAgentMessagePolicy("quiet")
	require.NoError(t, err)
	assert.Equal(t, AgentMessagesNone, got.Mode, "the profile wins over the config")
	assert.Equal(t, []string{"quiet", "Quiet One"}, got.Names)

	got, err = LoadAgentMessagePolicy("plain")
	require.NoError(t, err)
	assert.Equal(t, AgentMessagesAll, got.Mode, "the config wins over the default")

	writeCfg("messaging:\n  agent_messages:\n    mode: bogus\n")
	_, err = LoadAgentMessagePolicy("plain")
	require.Error(t, err, "a bad config is refused, not read as the default")
	assert.Contains(t, err.Error(), "messaging.agent_messages.mode")

	writeCfg("")
	writeProfile("broken", "id: broken\nmessaging:\n  agent_messages:\n    topics:\n      senders: nope\n")
	_, err = LoadAgentMessagePolicy("broken")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "messaging.agent_messages.topics.senders")
}
