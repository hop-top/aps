package umabridge

import (
	"strconv"
	"strings"

	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter/chat/telegram"
	"hop.top/uma/model"
)

// Values of the telegram_update_kind metadata of a message that came from an
// interaction, so an action can tell a command or a button press from text.
const (
	telegramKindCommand       = "command"
	telegramKindCallbackQuery = "callback_query"
)

// telegramInteraction maps what uma reports as an interaction onto the
// message the native provider ran the action for: a bot command is the
// command text ("/start payload"), a callback query its callback_data. The
// chat and the forum topic are the interaction's context references, the
// sender its actor. uma gives no chat type, so the chat id says it: Telegram
// numbers private chats with positive ids and groups, supergroups and
// channels with negative ones. A command or button of another kind, or one
// with no chat or no text, is not run.
func telegramInteraction(in *model.Interaction, msg *msgtypes.NormalizedMessage) bool {
	var kind, text string
	switch in.Kind {
	case model.InteractionCommand:
		kind = telegramKindCommand
		text = "/" + in.Command
		if args := strings.TrimSpace(in.Arguments); args != "" {
			text += " " + args
		}
		if in.Command != "" {
			msg.PlatformMetadata["telegram_command"] = in.Command
		}
	case model.InteractionAction:
		kind = telegramKindCallbackQuery
		text = in.Action
	default:
		return false
	}
	if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "/" {
		return false
	}
	var chat, thread, source string
	for _, ref := range in.Context {
		if ref.Namespace != telegram.Namespace {
			continue
		}
		switch ref.Kind {
		case model.RefKindRoom:
			chat = ref.ID
		case model.RefKindThread:
			thread = ref.ID
		}
	}
	for _, ref := range in.External {
		if ref.Namespace == model.ProviderMessageNamespace && ref.Kind == model.RefKindInteraction {
			source = ref.ID
		}
	}
	if chat == "" || source == "" {
		return false
	}
	msg.ID = "telegram:" + source
	msg.Text = text
	msg.Channel = msgtypes.Channel{ID: chat, Name: chat, Type: telegramInteractionChannelType(chat), PlatformID: chat}
	msg.PlatformMetadata["telegram_chat_id"] = chat
	msg.PlatformMetadata["telegram_update_kind"] = kind
	if thread != "" {
		msg.Thread = &msgtypes.Thread{ID: thread, Type: msgtypes.ThreadTypeTopic}
		msg.PlatformMetadata["telegram_message_thread_id"] = thread
	}
	if kind == telegramKindCallbackQuery {
		if id, ok := strings.CutPrefix(source, "callback:"); ok {
			msg.PlatformMetadata["telegram_update_id"] = id
		}
		// The message the pressed button sits on, "<chat>:<message>".
		if in.MessageExternal != nil {
			if _, id, ok := strings.Cut(in.MessageExternal.ID, ":"); ok && id != "" {
				msg.PlatformMetadata["telegram_message_id"] = id
			}
		}
	}
	return true
}

func telegramInteractionChannelType(chat string) string {
	if n, err := strconv.ParseInt(chat, 10, 64); err == nil && n < 0 {
		return msgtypes.ChannelTypeGroup
	}
	return msgtypes.ChannelTypeDirect
}
