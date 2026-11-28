package core

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Values of messaging.agent_messages.mode.
const (
	// AgentMessagesMention runs an agent message only when it mentions this
	// agent. It is the default.
	AgentMessagesMention = "mention"
	// AgentMessagesNone runs no agent message.
	AgentMessagesNone = "none"
	// AgentMessagesAll runs every agent message.
	AgentMessagesAll = "all"
	// AgentMessagesTopics runs an agent message that mentions this agent or
	// matches a listed topic.
	AgentMessagesTopics = "topics"
)

const (
	agentMessagesKey = "messaging.agent_messages"
	yamlNull         = "!!null"
)

// MessagingConfig is the messaging block of a profile and of the aps
// configuration.
type MessagingConfig struct {
	AgentMessages *AgentMessagesConfig `yaml:"agent_messages,omitempty" json:"agent_messages,omitempty"`
}

// AgentMessagesConfig says which messages sent by other agents (bot accounts,
// as the platform marks them) an agent runs. Mode is one of mention (the
// default), none, all and topics. A profile's values win over the aps
// configuration's, which win over the defaults.
//
// A block that does not decode (a mode that is not a string, a topic list
// that is not a list, an unknown key) does not fail the file it sits in: the
// error is kept and Validate returns it, naming the key, so that a bad block
// is refused where it is used and never read as the default.
type AgentMessagesConfig struct {
	Mode   string              `yaml:"mode,omitempty" json:"mode,omitempty"`
	Topics *AgentMessageTopics `yaml:"topics,omitempty" json:"topics,omitempty"`

	invalid string
}

// AgentMessageTopics are the interests that let an agent message run in
// topics mode: a hashtag in the text, a channel (id or name), a thread (id)
// or a sender (a platform user id, or an agent's name).
type AgentMessageTopics struct {
	Hashtags []string `yaml:"hashtags,omitempty" json:"hashtags,omitempty"`
	Channels []string `yaml:"channels,omitempty" json:"channels,omitempty"`
	Threads  []string `yaml:"threads,omitempty" json:"threads,omitempty"`
	Senders  []string `yaml:"senders,omitempty" json:"senders,omitempty"`
}

// empty reports whether no topic is listed.
func (t *AgentMessageTopics) empty() bool {
	return t == nil || len(t.Hashtags)+len(t.Channels)+len(t.Threads)+len(t.Senders) == 0
}

// UnmarshalYAML reads the block key by key so that each fault names its key.
// It never fails: see AgentMessagesConfig.
func (c *AgentMessagesConfig) UnmarshalYAML(n *yaml.Node) error {
	*c = AgentMessagesConfig{}
	if n.Kind == yaml.ScalarNode && n.Tag == yamlNull {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		c.invalid = agentMessagesKey + ": must be a mapping"
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i].Value, n.Content[i+1]
		switch key {
		case "mode":
			if val.Kind != yaml.ScalarNode || val.Decode(&c.Mode) != nil {
				c.fault(agentMessagesKey + ".mode: must be a string")
			}
		case "topics":
			c.readTopics(val)
		default:
			c.fault(agentMessagesKey + "." + key + ": unknown key")
		}
	}
	return nil
}

func (c *AgentMessagesConfig) fault(msg string) {
	if c.invalid == "" {
		c.invalid = msg
	}
}

func (c *AgentMessagesConfig) readTopics(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == yamlNull {
		return
	}
	if n.Kind != yaml.MappingNode {
		c.fault(agentMessagesKey + ".topics: must be a mapping")
		return
	}
	c.Topics = &AgentMessageTopics{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i].Value, n.Content[i+1]
		var dst *[]string
		switch key {
		case "hashtags":
			dst = &c.Topics.Hashtags
		case "channels":
			dst = &c.Topics.Channels
		case "threads":
			dst = &c.Topics.Threads
		case "senders":
			dst = &c.Topics.Senders
		default:
			c.fault(agentMessagesKey + ".topics." + key + ": unknown key")
			continue
		}
		if val.Kind == yaml.ScalarNode && val.Tag == yamlNull {
			continue
		}
		if !stringList(val, dst) {
			c.fault(agentMessagesKey + ".topics." + key + ": must be a list of strings")
		}
	}
}

// stringList reads a sequence of scalars into dst (a number is its text, as
// a Telegram chat id is) and reports whether n was one.
func stringList(n *yaml.Node, dst *[]string) bool {
	if n.Kind != yaml.SequenceNode {
		return false
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		if item.Kind != yaml.ScalarNode || item.Tag == yamlNull {
			return false
		}
		out = append(out, item.Value)
	}
	*dst = out
	return true
}

// Validate returns the error of a block that is not valid: it names the key.
// A nil block is valid.
func (c *AgentMessagesConfig) Validate() error {
	if c == nil {
		return nil
	}
	if c.invalid != "" {
		return errors.New(c.invalid)
	}
	switch c.Mode {
	case "", AgentMessagesMention, AgentMessagesNone, AgentMessagesAll, AgentMessagesTopics:
	default:
		return fmt.Errorf("%s.mode: unknown mode %q (one of %s, %s, %s, %s)", agentMessagesKey, c.Mode,
			AgentMessagesMention, AgentMessagesNone, AgentMessagesAll, AgentMessagesTopics)
	}
	if c.Topics != nil {
		for key, list := range map[string][]string{
			"hashtags": c.Topics.Hashtags, "channels": c.Topics.Channels,
			"threads": c.Topics.Threads, "senders": c.Topics.Senders,
		} {
			for _, v := range list {
				if strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(v), "#@")) == "" {
					return fmt.Errorf("%s.topics.%s: an entry is empty", agentMessagesKey, key)
				}
			}
		}
	}
	return nil
}

// AgentMessagePolicy is the resolved policy of one agent for messages sent by
// other agents.
type AgentMessagePolicy struct {
	// Mode is one of the AgentMessages* values; never empty.
	Mode   string
	Topics AgentMessageTopics
	// Names are what an @mention in text may call this agent: the profile id
	// and its display name.
	Names []string
}

// ResolveAgentMessagePolicy merges the profile's block over the aps
// configuration's over the defaults. The mode is taken from the first layer
// that sets one; the topics of the profile replace the configuration's when
// the profile lists any. A block that is not valid in either layer is an
// error naming the key and the layer. Either argument may be nil.
func ResolveAgentMessagePolicy(profile *Profile, cfg *Config) (AgentMessagePolicy, error) {
	var fromProfile, fromConfig *AgentMessagesConfig
	if profile != nil && profile.Messaging != nil {
		fromProfile = profile.Messaging.AgentMessages
	}
	if cfg != nil && cfg.Messaging != nil {
		fromConfig = cfg.Messaging.AgentMessages
	}
	if err := fromProfile.Validate(); err != nil {
		return AgentMessagePolicy{}, fmt.Errorf("profile %q: %w", profile.ID, err)
	}
	if err := fromConfig.Validate(); err != nil {
		return AgentMessagePolicy{}, fmt.Errorf("aps config: %w", err)
	}
	policy := AgentMessagePolicy{Mode: AgentMessagesMention}
	for _, layer := range []*AgentMessagesConfig{fromConfig, fromProfile} {
		if layer == nil {
			continue
		}
		if layer.Mode != "" {
			policy.Mode = layer.Mode
		}
		if !layer.Topics.empty() {
			policy.Topics = *layer.Topics
		}
	}
	if profile != nil {
		policy.Names = appendName(policy.Names, profile.ID)
		policy.Names = appendName(policy.Names, profile.DisplayName)
	}
	return policy, nil
}

func appendName(names []string, name string) []string {
	if name = strings.TrimSpace(name); name != "" {
		names = append(names, name)
	}
	return names
}

// LoadAgentMessagePolicy resolves the policy of the profile id from its
// profile.yaml and the global configuration. A profile that does not exist
// has no block and is known by its id alone; one that cannot be read is an
// error.
var LoadAgentMessagePolicy = func(profileID string) (AgentMessagePolicy, error) {
	profile, err := LoadProfile(profileID)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		profile = &Profile{ID: profileID}
	default:
		return AgentMessagePolicy{}, fmt.Errorf("agent message policy: %w", err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		return AgentMessagePolicy{}, fmt.Errorf("agent message policy: %w", err)
	}
	return ResolveAgentMessagePolicy(profile, cfg)
}
