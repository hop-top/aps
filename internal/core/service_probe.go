package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// SyntheticProbeIdentity reports which sender, channel, and workspace
// identities a synthetic webhook probe impersonates and which service
// option supplied each one. A source of "synthetic" means no option
// constrained that identity and the built-in placeholder was used.
type SyntheticProbeIdentity struct {
	Sender          string
	SenderSource    string
	Channel         string
	ChannelSource   string
	Workspace       string
	WorkspaceSource string
}

// Service option keys the probe reads to pick an identity the service
// already allows. They mirror the messenger validator's allowlist keys.
const (
	probeOptionAllowedNumbers    = "allowed_numbers"
	probeOptionAllowedChannels   = "allowed_channels"
	probeOptionFrom              = "from"
	probeOptionPhoneNumberID     = "phone_number_id"
	probeOptionProvider          = "provider"
	probeIdentitySourceSynthetic = "synthetic"
	probeText                    = "aps service test"
	probeSenderName              = "APS"
	probeSenderHandle            = "aps"
	probeWhatsAppTextType        = "text"
)

// Message adapter names the probe can synthesise payloads for.
const (
	probeAdapterTelegram = "telegram"
	probeAdapterSlack    = "slack"
	probeAdapterTeams    = "teams"
	probeAdapterDiscord  = "discord"
	probeAdapterSMS      = "sms"
	probeAdapterWhatsApp = "whatsapp"
	probeAdapterEmail    = "email"
)

// SyntheticMessageWebhookPayload builds the adapter-shaped inbound payload
// that `aps service test --probe` POSTs at a service webhook.
//
// The payload impersonates the first value of each configured allowlist
// (allowed_numbers, allowed_chats, allowed_channels, allowed_guilds) and
// the service's own channel identity (sms/whatsapp `from`, WhatsApp
// `phone_number_id`) so a correctly configured service accepts the probe
// through its real validation path. No marker bypasses validation: the
// probe passes only because it presents an identity the operator already
// allowed. Services without allowlists fall back to fixed placeholder
// identities.
func SyntheticMessageWebhookPayload(adapter string, options map[string]string) ([]byte, SyntheticProbeIdentity, error) {
	adapter = strings.TrimSpace(strings.ToLower(adapter))
	var (
		identity SyntheticProbeIdentity
		payload  any
	)
	switch adapter {
	case probeAdapterSMS:
		payload, identity = syntheticPhoneProbe(options)
	case probeAdapterEmail:
		payload, identity = syntheticEmailProbe(options)
	case probeAdapterWhatsApp:
		if strings.EqualFold(strings.TrimSpace(options[probeOptionProvider]), "twilio") {
			payload, identity = syntheticPhoneProbe(options)
		} else {
			payload, identity = syntheticWhatsAppCloudProbe(options)
		}
	default:
		return nil, identity, fmt.Errorf("no synthetic webhook payload for message adapter %q", adapter)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, identity, fmt.Errorf("encoding %s probe payload: %w", adapter, err)
	}
	return body, identity, nil
}

// phoneProbeMessage is the Twilio-shaped inbound shared by sms and
// Twilio-backed whatsapp: the sender is the remote number and the channel
// is the service's own number.
type phoneProbeMessage struct {
	MessageSid string `json:"MessageSid"`
	From       string `json:"From"`
	To         string `json:"To"`
	Body       string `json:"Body"`
}

func syntheticPhoneProbe(options map[string]string) (phoneProbeMessage, SyntheticProbeIdentity) {
	identity := SyntheticProbeIdentity{
		Sender: "+15550100001", SenderSource: probeIdentitySourceSynthetic,
		Channel: "+15550100002", ChannelSource: probeIdentitySourceSynthetic,
	}
	if allowed := firstCSVOption(options, probeOptionAllowedNumbers); allowed != "" {
		identity.Sender, identity.SenderSource = allowed, probeOptionAllowedNumbers
	}
	if from := strings.TrimSpace(options[probeOptionFrom]); from != "" {
		identity.Channel, identity.ChannelSource = from, probeOptionFrom
	}
	return phoneProbeMessage{
		MessageSid: "SMAPS000000000000000000000000000000",
		From:       identity.Sender,
		To:         identity.Channel,
		Body:       probeText,
	}, identity
}

type whatsAppCloudProbe struct {
	Object string               `json:"object"`
	Entry  []whatsAppProbeEntry `json:"entry"`
}

type whatsAppProbeEntry struct {
	ID      string                `json:"id"`
	Changes []whatsAppProbeChange `json:"changes"`
}

type whatsAppProbeChange struct {
	Field string             `json:"field"`
	Value whatsAppProbeValue `json:"value"`
}

type whatsAppProbeValue struct {
	MessagingProduct string                  `json:"messaging_product"`
	Metadata         whatsAppProbeMetadata   `json:"metadata"`
	Contacts         []whatsAppProbeContact  `json:"contacts"`
	Messages         []whatsAppProbeTextData `json:"messages"`
}

type whatsAppProbeMetadata struct {
	DisplayPhoneNumber string `json:"display_phone_number"`
	PhoneNumberID      string `json:"phone_number_id"`
}

type whatsAppProbeContact struct {
	Profile whatsAppProbeProfile `json:"profile"`
	WaID    string               `json:"wa_id"`
}

type whatsAppProbeProfile struct {
	Name string `json:"name"`
}

type whatsAppProbeTextData struct {
	From      string            `json:"from"`
	ID        string            `json:"id"`
	Timestamp int64             `json:"timestamp"`
	Type      string            `json:"type"`
	Text      whatsAppProbeText `json:"text"`
}

type whatsAppProbeText struct {
	Body string `json:"body"`
}

func syntheticWhatsAppCloudProbe(options map[string]string) (whatsAppCloudProbe, SyntheticProbeIdentity) {
	identity := SyntheticProbeIdentity{
		Sender: "15550100001", SenderSource: probeIdentitySourceSynthetic,
		Channel: "123456789012345", ChannelSource: probeIdentitySourceSynthetic,
	}
	if allowed := firstCSVOption(options, probeOptionAllowedNumbers); allowed != "" {
		identity.Sender, identity.SenderSource = allowed, probeOptionAllowedNumbers
	}
	if phoneNumberID := strings.TrimSpace(options[probeOptionPhoneNumberID]); phoneNumberID != "" {
		identity.Channel, identity.ChannelSource = phoneNumberID, probeOptionPhoneNumberID
	}
	displayNumber := strings.TrimSpace(options[probeOptionFrom])
	if displayNumber == "" {
		displayNumber = "+15550100002"
	}
	return whatsAppCloudProbe{
		Object: "whatsapp_business_account",
		Entry: []whatsAppProbeEntry{{
			ID: "123456789000000",
			Changes: []whatsAppProbeChange{{
				Field: "messages",
				Value: whatsAppProbeValue{
					MessagingProduct: probeAdapterWhatsApp,
					Metadata:         whatsAppProbeMetadata{DisplayPhoneNumber: displayNumber, PhoneNumberID: identity.Channel},
					Contacts:         []whatsAppProbeContact{{Profile: whatsAppProbeProfile{Name: probeSenderName}, WaID: identity.Sender}},
					Messages: []whatsAppProbeTextData{{
						From:      identity.Sender,
						ID:        "wamid.APS000000000000000000000000000001",
						Timestamp: time.Now().Unix(),
						Type:      probeWhatsAppTextType,
						Text:      whatsAppProbeText{Body: probeText},
					}},
				},
			}},
		}},
	}, identity
}

type emailProbeMessage struct {
	MessageID string `json:"message_id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Date      string `json:"date"`
}

// syntheticEmailProbe impersonates the first literal (non-glob) entry of
// allowed_senders so an address-allowlisted email service accepts the
// probe; glob-only allowlists fall back to the synthetic sender, which a
// `*@domain` pattern cannot match, so the 403 stays honest.
func syntheticEmailProbe(options map[string]string) (emailProbeMessage, SyntheticProbeIdentity) {
	identity := SyntheticProbeIdentity{
		Sender: "service-test@aps.local", SenderSource: probeIdentitySourceSynthetic,
		Channel: "inbox@aps.local", ChannelSource: probeIdentitySourceSynthetic,
	}
	if allowed := firstLiteralCSVOption(options, OptionAllowedSenders); allowed != "" {
		identity.Sender, identity.SenderSource = allowed, OptionAllowedSenders
	}
	if from := strings.TrimSpace(options[probeOptionFrom]); from != "" {
		identity.Channel, identity.ChannelSource = from, probeOptionFrom
	}
	now := time.Now().UTC()
	return emailProbeMessage{
		MessageID: fmt.Sprintf("<aps-service-test-%d@aps.local>", now.UnixNano()),
		From:      "APS Service Test <" + identity.Sender + ">",
		To:        identity.Channel,
		Subject:   probeText,
		Body:      probeText,
		Date:      now.Format(time.RFC3339),
	}, identity
}

// firstLiteralCSVOption is firstCSVOption restricted to entries without
// glob metacharacters, for allowlists that accept patterns.
func firstLiteralCSVOption(options map[string]string, key string) string {
	if options == nil {
		return ""
	}
	for _, part := range strings.Split(options[key], ",") {
		if part = strings.TrimSpace(part); part != "" && !strings.ContainsAny(part, "*?[") {
			return part
		}
	}
	return ""
}

// firstCSVOption returns the first non-empty comma-separated entry of a
// service option, mirroring how the messenger validator reads allowlists.
func firstCSVOption(options map[string]string, key string) string {
	if options == nil {
		return ""
	}
	for _, part := range strings.Split(options[key], ",") {
		if part = strings.TrimSpace(part); part != "" {
			return part
		}
	}
	return ""
}
