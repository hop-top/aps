package umabridge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/chat/discord"
	"hop.top/uma/model"
)

// discordPublicKeyBytes is the size of an Ed25519 public key.
const discordPublicKeyBytes = 32

// Values of the discord_update_kind metadata of a message that came from an
// interaction, so an action can tell a slash command or a button press from
// text.
const (
	discordKindCommand   = "command"
	discordKindComponent = "component"
)

// discordEntry hosts a Discord bot application. By default the bot reads the
// Gateway from a receiver `aps serve` runs: messages, slash commands and
// component presses all arrive there. With receive=interactions the service
// webhook is the application's Interactions Endpoint URL, which uma verifies
// by Ed25519 signature and which carries interactions only.
//
// Conversations are told apart by room, as the other chat entries do: a reply
// goes to the channel the message was written in, never to the sender's
// direct messages.
var discordEntry = entry{
	typeKey: model.TypeDiscordChat,
	factory: func(d factoryDeps) adapter.Factory {
		return discordFactory{Factory: discord.NewFactory(), apiURL: d.opts.DiscordAPIURL, gatewayURL: d.opts.DiscordGatewayURL}
	},
	purposes: func(options map[string]string) map[string]string {
		purposes := map[string]string{discord.CredentialPurposeAPI: core.EnvDiscordBotToken}
		if discordInteractionsOnly(options) {
			purposes[discord.CredentialPurposeInteractions] = core.EnvDiscordPublicKey
		}
		return purposes
	},
	channel:     discordChannel,
	address:     same,
	selection:   model.ModePerRoom,
	refuse:      refuseDiscordBot,
	thread:      discordReplyThread,
	normalize:   func(m *model.Message, msg *msgtypes.NormalizedMessage) { normalizeDiscord("", m, msg) },
	interaction: discordInteraction,
	bind:        bindDiscord,
	noRedirect:  true,
	socket:      true,
}

// bindDiscord gives the hooks what only the service knows: the bot user, whose
// mention addresses the bot.
func bindDiscord(e entry, options map[string]string) entry {
	botUser := strings.TrimSpace(options[core.OptionDiscordBotUserID])
	e.normalize = func(m *model.Message, msg *msgtypes.NormalizedMessage) { normalizeDiscord(botUser, m, msg) }
	return e
}

// discordInteractionsOnly reports whether the service takes interactions at
// its Interactions Endpoint, and not the Gateway.
func discordInteractionsOnly(options map[string]string) bool {
	return strings.EqualFold(strings.TrimSpace(options["receive"]), core.UmaReceiveInteractions)
}

// discordFactory is the uma factory with the REST and Gateway origins the
// host chooses: tests point them at fakes, and no service option can, so a
// service cannot send its bot token to another origin.
type discordFactory struct {
	*discord.Factory
	apiURL, gatewayURL string
}

// Open opens the instance with the host's origins in its configuration.
func (f discordFactory) Open(ctx context.Context, channel model.Channel, deps adapter.Dependencies) (adapter.Instance, error) {
	if f.apiURL != "" || f.gatewayURL != "" {
		var cfg discord.Config
		if err := json.Unmarshal(channel.Configuration.Data, &cfg); err != nil {
			return nil, fmt.Errorf("discord channel configuration: %w", err)
		}
		if f.apiURL != "" {
			cfg.APIURL = f.apiURL
		}
		if f.gatewayURL != "" {
			cfg.GatewayURL = f.gatewayURL
		}
		channel.Configuration = cfg.Extension()
	}
	instance, err := f.Factory.Open(ctx, channel, deps)
	if err != nil {
		return nil, fmt.Errorf("open discord channel: %w", err)
	}
	return instance, nil
}

// discordChannel builds the channel configuration and the inbox destination,
// the application ID. The Gateway needs the bot token alone; the endpoint
// needs the application's public key as well, a hex Ed25519 key uma reads on
// every request and answers 503 for when it is missing or malformed, with no
// reason, so it is checked when the bridge starts.
func discordChannel(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
	if token, ok := binding(core.EnvDiscordBotToken); !ok || strings.TrimSpace(token) == "" {
		return model.Extension{}, "", fmt.Errorf("bot token binding %s resolves to nothing", core.EnvDiscordBotToken)
	}
	receive := discord.ReceiveGateway
	if discordInteractionsOnly(options) {
		receive = discord.ReceiveInteractions
		if err := discordPublicKey(binding); err != nil {
			return model.Extension{}, "", err
		}
	}
	cfg := discord.Config{
		ApplicationID: strings.TrimSpace(options[core.OptionDiscordApplicationID]),
		BotUserID:     strings.TrimSpace(options[core.OptionDiscordBotUserID]),
		Receive:       receive,
	}
	return cfg.Extension(), cfg.ApplicationID, nil
}

// discordPublicKey checks the public key binding by shape only; the value is
// never part of an error.
func discordPublicKey(binding func(string) (string, bool)) error {
	key, ok := binding(core.EnvDiscordPublicKey)
	if !ok || strings.TrimSpace(key) == "" {
		return fmt.Errorf("public key binding %s resolves to nothing", core.EnvDiscordPublicKey)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(key))
	if err != nil || len(raw) != discordPublicKeyBytes {
		return fmt.Errorf("public key bound to %s is not a %d-byte Ed25519 key in hex", core.EnvDiscordPublicKey, discordPublicKeyBytes)
	}
	return nil
}

// refuseDiscordBot keeps one bot's reply from running another's action: uma
// reports a bot, system or webhook author as an automated message from a bot
// sender. What the application authored itself never reaches here.
func refuseDiscordBot(m *model.Message) string {
	if m.Author.Kind == model.ContactKindBot {
		return "Discord bot message is not handled"
	}
	return ""
}

// discordPayload is the message payload the adapter attaches to every
// message: where it was posted and what Discord said about it. In a thread
// channel_id is the thread and parent_id the channel it hangs off.
type discordPayload struct {
	ChannelID string `json:"channel_id"`
	GuildID   string `json:"guild_id"`
	ParentID  string `json:"parent_id"`
	MessageID string `json:"message_id"`
	Mentioned bool   `json:"mentioned"`
	ReplyTo   string `json:"reply_to"`
}

func discordPayloadOf(m *model.Message) (discordPayload, bool) {
	for _, ext := range m.Metadata {
		if ext.Name != discord.PayloadSchema {
			continue
		}
		var p discordPayload
		if json.Unmarshal(ext.Data, &p) == nil && p.ChannelID != "" {
			return p, true
		}
	}
	return discordPayload{}, false
}

// discordFiles is the description of the files of a message with no text; the
// files themselves are not fetched.
type discordFiles struct {
	Attachments []struct {
		ID          string `json:"id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Size        int64  `json:"size"`
	} `json:"attachments"`
}

// discordReplyThread is the message a reply answers, as the native provider
// keyed it: a Discord reply names the message it quotes. A message written
// inside a thread channel is placed in that thread by normalizeDiscord.
func discordReplyThread(m *model.Message) *msgtypes.Thread {
	if p, ok := discordPayloadOf(m); ok && p.ReplyTo != "" {
		return &msgtypes.Thread{ID: p.ReplyTo, Type: msgtypes.ThreadTypeReply}
	}
	return nil
}

// normalizeDiscord completes the normalized message from the adapter's
// payload: the channel the message was written in (the parent channel for a
// thread, which is a thread of its own), the guild as the workspace, a direct
// message as direct, a leading mention of the bot stripped, and the metadata
// the aps validators and actions read.
func normalizeDiscord(botUser string, m *model.Message, msg *msgtypes.NormalizedMessage) {
	p, ok := discordPayloadOf(m)
	if !ok {
		return
	}
	channel, channelType := p.ChannelID, msgtypes.ChannelTypeGroup
	if p.GuildID == "" {
		channelType = msgtypes.ChannelTypeDirect
	}
	if p.ParentID != "" {
		channel = p.ParentID
		msg.Thread = &msgtypes.Thread{ID: p.ChannelID, Type: msgtypes.ThreadTypeTopic}
	}
	msg.Channel = msgtypes.Channel{ID: channel, Name: channel, Type: channelType, PlatformID: channel}
	msg.WorkspaceID = p.GuildID
	if p.MessageID != "" {
		msg.ID = p.MessageID
	}
	if p.Mentioned {
		msg.Text = stripLeadingDiscordMention(botUser, msg.Text)
	}
	if msg.PlatformMetadata == nil {
		msg.PlatformMetadata = map[string]any{}
	}
	msg.PlatformMetadata["discord_channel_id"] = p.ChannelID
	msg.PlatformMetadata["discord_message_id"] = p.MessageID
	msg.PlatformMetadata["discord_bot_mentioned"] = p.Mentioned
	if p.GuildID != "" {
		msg.PlatformMetadata["discord_guild_id"] = p.GuildID
	}
	if p.ParentID != "" {
		msg.PlatformMetadata["discord_parent_channel_id"] = p.ParentID
	}
	for _, part := range m.Content.Parts {
		if part.Kind != model.PartStructured || part.Structured == nil || part.Structured.Name != discord.AttachmentsSchema {
			continue
		}
		var files discordFiles
		if json.Unmarshal(part.Structured.Data, &files) != nil {
			continue
		}
		for _, f := range files.Attachments {
			msg.Attachments = append(msg.Attachments, msgtypes.Attachment{
				Type: attachmentType(f.ContentType), MimeType: f.ContentType, SizeBytes: f.Size,
			})
		}
	}
}

// stripLeadingDiscordMention drops a leading mention of the bot user, the
// two forms Discord writes (<@ID> and the older <@!ID>), which is how a guild
// message addresses the bot. A mention of anyone else is the message's own.
func stripLeadingDiscordMention(botUser, text string) string {
	text = strings.TrimSpace(text)
	if botUser == "" {
		return text
	}
	for _, mention := range []string{"<@" + botUser + ">", "<@!" + botUser + ">"} {
		if rest, ok := strings.CutPrefix(text, mention); ok {
			return strings.TrimSpace(rest)
		}
	}
	return text
}

// discordInteraction maps what uma reports as an interaction onto the message
// the action runs for: a slash command is "/name arguments" (the name carries
// its subcommands as further words; the arguments are uma's JSON object of
// option name to value, or a context menu command's target), a component
// press is its custom id. The room is the channel and a thread, when the
// interaction came from one, the thread, as for a message. uma reports no
// guild and no channel type for an interaction, so the workspace stays empty
// and the channel is a group. A modal submission, or an interaction with no
// text or no channel, is not run.
func discordInteraction(in *model.Interaction, msg *msgtypes.NormalizedMessage) bool {
	var kind, text string
	switch in.Kind {
	case model.InteractionCommand:
		kind = discordKindCommand
		text = "/" + in.Command
		if args := strings.TrimSpace(in.Arguments); args != "" {
			text += " " + args
		}
		if in.Command != "" {
			msg.PlatformMetadata["discord_command"] = in.Command
		}
	case model.InteractionAction:
		kind = discordKindComponent
		text = in.Action
		if values := strings.TrimSpace(in.Arguments); values != "" {
			msg.PlatformMetadata["discord_values"] = strings.Split(values, "\n")
		}
	default:
		return false
	}
	if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "/" {
		return false
	}
	var room, thread string
	for _, ref := range in.Context {
		if ref.Namespace != discord.Namespace {
			continue
		}
		switch ref.Kind {
		case model.RefKindRoom:
			room = ref.ID
		case model.RefKindThread:
			thread = ref.ID
		}
	}
	if room == "" {
		return false
	}
	msg.Text = text
	msg.Channel = msgtypes.Channel{ID: room, Name: room, Type: msgtypes.ChannelTypeGroup, PlatformID: room}
	msg.PlatformMetadata["discord_update_kind"] = kind
	msg.PlatformMetadata["discord_channel_id"] = room
	if thread != "" {
		msg.Thread = &msgtypes.Thread{ID: thread, Type: msgtypes.ThreadTypeTopic}
		msg.PlatformMetadata["discord_channel_id"] = thread
		msg.PlatformMetadata["discord_parent_channel_id"] = room
	}
	for _, ref := range in.External {
		if ref.Namespace == model.ProviderMessageNamespace && ref.Kind == model.RefKindInteraction && ref.ID != "" {
			msg.ID = "discord:" + ref.ID
		}
	}
	return true
}
