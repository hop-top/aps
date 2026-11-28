package umabridge

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/chat/telegram"
	"hop.top/uma/model"
)

// telegramMinSecretBytes is the shortest webhook secret token uma accepts.
const telegramMinSecretBytes = telegram.MinSecretBytes

var telegramEntry = entry{
	typeKey: model.TypeTelegramMessages,
	factory: func(factoryDeps) adapter.Factory { return telegram.NewFactory(telegram.Options{}) },
	purposes: fixed(map[string]string{
		telegram.CredentialPurposeAPI:     core.EnvTelegramBotToken,
		telegram.CredentialPurposeWebhook: core.EnvTelegramWebhookSecret,
	}),
	channel: telegramChannel,
	address: same,
	// A reply goes to the chat the message came from, a group included; the
	// per-contact default would answer in the sender's private chat.
	selection:   model.ModePerRoom,
	normalize:   telegramMessage,
	interaction: telegramInteraction,
	noRedirect:  true,
}

// telegramChannel builds the channel configuration. A service takes updates
// at its webhook by default, as the native Telegram provider does; with
// receive=polling the channel reads them by long polling (getUpdates) from a
// receiver `aps serve` runs, and no webhook secret is involved. The inbox
// destination is the bot's user ID.
func telegramChannel(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
	token, ok := binding(core.EnvTelegramBotToken)
	if !ok || strings.TrimSpace(token) == "" {
		return model.Extension{}, "", fmt.Errorf("bot token binding %s resolves to nothing", core.EnvTelegramBotToken)
	}
	botID, err := telegramBotID(options, token)
	if err != nil {
		return model.Extension{}, "", err
	}
	receive := telegram.ReceiveWebhook
	if strings.EqualFold(strings.TrimSpace(options["receive"]), core.UmaReceivePolling) {
		receive = telegram.ReceivePoll
	} else if err := telegramWebhookSecret(binding); err != nil {
		return model.Extension{}, "", err
	}
	cfg := telegram.Config{
		BotID:        botID,
		BotUsername:  strings.TrimPrefix(strings.TrimSpace(options[core.OptionBotUsername]), "@"),
		MentionsOnly: strings.EqualFold(strings.TrimSpace(options[core.OptionMentionsOnly]), "true"),
		Receive:      receive,
	}
	return cfg.Extension(), strconv.FormatInt(botID, 10), nil
}

// telegramWebhookSecret checks the secret token uma verifies on a webhook.
// uma answers a request 503, with no reason, when it is missing or short; say
// which binding to look at when the bridge starts instead.
func telegramWebhookSecret(binding func(string) (string, bool)) error {
	secret, ok := binding(core.EnvTelegramWebhookSecret)
	if !ok || secret == "" {
		return fmt.Errorf("webhook secret binding %s resolves to nothing", core.EnvTelegramWebhookSecret)
	}
	if len(secret) < telegramMinSecretBytes {
		return fmt.Errorf("webhook secret bound to %s is %d bytes; Telegram webhooks need at least %d",
			core.EnvTelegramWebhookSecret, len(secret), telegramMinSecretBytes)
	}
	return nil
}

// telegramBotID is the bot's user ID: the option when set, else the number
// before the colon of the bot token. The token is never part of an error.
func telegramBotID(options map[string]string, token string) (int64, error) {
	raw := strings.TrimSpace(options[core.OptionBotID])
	if raw == "" {
		prefix, _, found := strings.Cut(strings.TrimSpace(token), ":")
		if !found {
			return 0, fmt.Errorf("bot token bound to %s has no bot id before a colon; set option %s", core.EnvTelegramBotToken, core.OptionBotID)
		}
		raw = prefix
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("telegram bot id is not a positive number; set option %s", core.OptionBotID)
	}
	return id, nil
}

// telegramPayload is the part of uma's message payload the bridge reads.
type telegramPayload struct {
	Chat      int64  `json:"chat"`
	ChatType  string `json:"chat_type"`
	MessageID int64  `json:"message_id"`
	Thread    int64  `json:"thread"`
	ReplyTo   int64  `json:"reply_to"`
	// Addressed is the platform's own sign that the message is meant for the
	// bot: it mentions it, or replies to one of its messages.
	Addressed bool `json:"addressed"`
}

// telegramMedia is uma's description of the files a message carries.
type telegramMedia struct {
	Media []struct {
		Kind     string `json:"kind"`
		FileID   string `json:"file_id"`
		MimeType string `json:"mime_type"`
		Size     int64  `json:"size"`
	} `json:"media"`
}

// telegramMessage keys a Telegram message as the native provider did: the
// chat is the channel (not the bot), a forum topic or the message replied to
// is the thread, and a file is described by a telegram:file: URL, never
// fetched. uma reports ids only, so names stay the ids.
func telegramMessage(m *model.Message, msg *msgtypes.NormalizedMessage) {
	var p telegramPayload
	for _, ext := range m.Metadata {
		if ext.Name == telegram.PayloadSchema {
			_ = json.Unmarshal(ext.Data, &p)
		}
	}
	if p.Chat == 0 {
		return
	}
	chat := strconv.FormatInt(p.Chat, 10)
	msg.ID = "telegram:message:" + chat + ":" + strconv.FormatInt(p.MessageID, 10)
	msg.Channel = msgtypes.Channel{ID: chat, Name: chat, Type: telegramChannelType(p.ChatType), PlatformID: chat}
	msg.PlatformMetadata["telegram_chat_id"] = chat
	msg.PlatformMetadata["telegram_message_id"] = strconv.FormatInt(p.MessageID, 10)
	msg.PlatformMetadata["telegram_bot_mentioned"] = p.Addressed
	switch {
	case p.Thread != 0:
		thread := strconv.FormatInt(p.Thread, 10)
		msg.Thread = &msgtypes.Thread{ID: thread, Type: msgtypes.ThreadTypeTopic}
		msg.PlatformMetadata["telegram_message_thread_id"] = thread
	case p.ReplyTo != 0:
		msg.Thread = &msgtypes.Thread{ID: strconv.FormatInt(p.ReplyTo, 10), Type: msgtypes.ThreadTypeReply}
	}
	for _, part := range m.Content.Parts {
		if part.Kind != model.PartStructured || part.Structured == nil || part.Structured.Name != telegram.MediaSchema {
			continue
		}
		var media telegramMedia
		if json.Unmarshal(part.Structured.Data, &media) != nil {
			continue
		}
		for _, f := range media.Media {
			kind, ok := telegramAttachmentType(f.Kind)
			if !ok || f.FileID == "" {
				continue
			}
			msg.Attachments = append(msg.Attachments, msgtypes.Attachment{
				Type: kind, URL: "telegram:file:" + f.FileID, MimeType: f.MimeType, SizeBytes: f.Size,
			})
		}
	}
}

func telegramChannelType(chatType string) string {
	switch chatType {
	case "group", "supergroup":
		return msgtypes.ChannelTypeGroup
	case "channel":
		return msgtypes.ChannelTypeBroadcast
	}
	return msgtypes.ChannelTypeDirect
}

// telegramAttachmentType names the attachment kinds the native provider
// described; the other kinds uma lists (animations, stickers, video notes)
// it did not.
func telegramAttachmentType(kind string) (string, bool) {
	switch kind {
	case "document":
		return "file", true
	case "audio", "voice":
		return "audio", true
	case "video":
		return "video", true
	case "photo":
		return "image", true
	}
	return "", false
}
