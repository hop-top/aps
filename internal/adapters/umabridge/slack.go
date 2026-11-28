package umabridge

import (
	"encoding/json"
	"strings"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/chat/slack"
	"hop.top/uma/model"
)

// slackEntry hosts Slack workspace chat. The Events API request URL is the
// service webhook: uma verifies X-Slack-Signature over the raw body inside
// its replay window, answers url_verification, and records the message. Socket
// Mode is not hosted (the channel is configured for the request URL only), so
// the adapter never offers it.
//
// Conversations are told apart by room, as the native provider keys a
// session on the Slack channel; a reply goes to the room, in the thread of the
// message it answers.
var slackEntry = entry{
	typeKey: model.TypeSlackChat,
	factory: func(factoryDeps) adapter.Factory { return slack.NewFactory(slack.Options{}) },
	purposes: fixed(map[string]string{
		slack.CredentialPurposeAPI:     core.EnvSlackBotToken,
		slack.CredentialPurposeSigning: core.EnvSlackSigningSecret,
	}),
	channel: func(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
		cfg := slack.Config{
			TeamID:       strings.TrimSpace(options[core.OptionSlackTeamID]),
			BotUserID:    strings.TrimSpace(options[core.OptionSlackBotUserID]),
			AppID:        strings.TrimSpace(options[core.OptionSlackAppID]),
			MentionsOnly: truthy(options[core.OptionSlackRequireMention]),
			Receive:      slack.ReceiveEventsAPI,
		}
		return cfg.Extension(), cfg.TeamID, nil
	},
	address:    same,
	selection:  model.ModePerRoom,
	refuse:     refuseSlackBot,
	normalize:  normalizeSlack,
	noRedirect: true,
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on":
		return true
	}
	return false
}

// refuseSlackBot keeps the native provider's rule that a message of another
// bot is not run: uma reports it as an automated message from a bot sender.
func refuseSlackBot(m *model.Message) string {
	if m.Author.Kind == model.ContactKindBot {
		return "Slack bot message is not handled"
	}
	return ""
}

// slackPayload is the message payload the adapter attaches to every message:
// where it was posted and what Slack said about it.
type slackPayload struct {
	TeamID       string `json:"team_id"`
	Conversation string `json:"conversation"`
	TS           string `json:"ts"`
	EventType    string `json:"event_type"`
	Mentioned    bool   `json:"mentioned"`
	ChannelType  string `json:"channel_type"`
	ThreadTS     string `json:"thread_ts"`
}

// slackFiles is the description of the files of a message with no text; the
// files themselves are not fetched.
type slackFiles struct {
	Files []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Mimetype string `json:"mimetype"`
		Size     int64  `json:"size"`
	} `json:"files"`
}

// normalizeSlack completes the normalized message from the adapter's payload:
// the conversation (not the workspace) is the channel, a thread reply names
// its thread, and the metadata the aps validators and actions read carries
// the native provider's keys.
func normalizeSlack(m *model.Message, msg *msgtypes.NormalizedMessage) {
	var p slackPayload
	for _, ext := range m.Metadata {
		if ext.Name == slack.PayloadSchema {
			_ = json.Unmarshal(ext.Data, &p)
			break
		}
	}
	if p.Conversation == "" {
		return
	}
	channelType := msgtypes.ChannelTypeGroup
	if p.ChannelType == "im" || (p.ChannelType == "" && strings.HasPrefix(p.Conversation, "D")) {
		channelType = msgtypes.ChannelTypeDirect
	}
	msg.Channel = msgtypes.Channel{ID: p.Conversation, Name: p.Conversation, Type: channelType, PlatformID: p.Conversation}
	msg.WorkspaceID = p.TeamID
	if p.ThreadTS != "" {
		msg.Thread = &msgtypes.Thread{ID: p.ThreadTS, Type: msgtypes.ThreadTypeReply}
	}
	if p.Mentioned {
		msg.Text = stripLeadingSlackMention(msg.Text)
	}
	if msg.PlatformMetadata == nil {
		msg.PlatformMetadata = map[string]any{}
	}
	msg.PlatformMetadata["slack_event_type"] = p.EventType
	msg.PlatformMetadata["slack_bot_mentioned"] = p.Mentioned
	msg.PlatformMetadata["slack_channel_type"] = p.ChannelType
	msg.PlatformMetadata["slack_ts"] = p.TS
	for _, part := range m.Content.Parts {
		if part.Kind != model.PartStructured || part.Structured == nil || part.Structured.Name != slack.FilesSchema {
			continue
		}
		var files slackFiles
		if json.Unmarshal(part.Structured.Data, &files) != nil {
			continue
		}
		for _, f := range files.Files {
			msg.Attachments = append(msg.Attachments, msgtypes.Attachment{
				Type: attachmentType(f.Mimetype), MimeType: f.Mimetype, SizeBytes: f.Size,
			})
		}
	}
}

// stripLeadingSlackMention drops a leading <@U...> mention, which is how a
// channel message addresses the bot.
func stripLeadingSlackMention(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "<@") || !strings.HasSuffix(fields[0], ">") {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(strings.Join(fields[1:], " "))
}
