package umabridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/messaging/meta/whatsapp"
	"hop.top/uma/adapter/messaging/twilio/sms"
	twhatsapp "hop.top/uma/adapter/messaging/twilio/whatsapp"
	"hop.top/uma/adapter/web/webhookauth"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

// Options are host-side settings of the provider factories. They are test
// seams: an operator cannot set them from a service, so a channel cannot
// redirect credentials to another origin.
type Options struct {
	// TwilioBaseURL overrides the Twilio REST origin.
	TwilioBaseURL string
	// GraphBaseURL overrides the Graph API origin.
	GraphBaseURL string
	// TeamsAuthority overrides the Microsoft Entra origin the Bot Connector
	// token is requested from, and TeamsMetadataURL the Bot Framework OpenID
	// metadata that names the keys inbound tokens are checked against.
	TeamsAuthority   string
	TeamsMetadataURL string
	// DiscordAPIURL and DiscordGatewayURL override the Discord REST and
	// Gateway origins (https and wss).
	DiscordAPIURL     string
	DiscordGatewayURL string
	// RESTTimeout bounds one provider REST call (one relay callback); zero
	// takes the adapter's.
	RESTTimeout time.Duration
	// OAuth are the settings of the OAuth2 refresh of the credentials.
	OAuth OAuthOptions
	// Mail are the settings of the mail adapters.
	Mail MailOptions
}

// factoryDeps is what a factory is built from: the test seams, the uma host
// settings from the global aps configuration, and the replay store of the
// adapters that verify generic webhooks.
type factoryDeps struct {
	opts   Options
	host   core.UmaHostConfig
	replay webhookauth.ReplayStore
	// creds and http are the engine's credentials and HTTP client, for an
	// adapter whose host mints its own tokens.
	creds *credentials
	http  ports.HTTPClient
	// service are the options of the service the factory is built for, for
	// an adapter that takes a host setting from them (the address an smtp.mail
	// listener binds).
	service map[string]string
}

// entry is one uma adapter the bridge can host: how to build its factory,
// its channel configuration and destination from a service, and which env
// binding backs each credential purpose.
type entry struct {
	typeKey model.TypeKey
	// factory builds the adapter factory.
	factory func(factoryDeps) adapter.Factory
	// purposes maps a uma credential purpose to an env binding name, for a
	// service with these options.
	purposes func(options map[string]string) map[string]string
	// credentialSpecs, when set, gives purposes the credential kinds beyond a
	// static secret: a password, a client certificate, OAuth2 with refresh.
	credentialSpecs func(options map[string]string) (map[string]credSpec, error)
	// channel builds the channel configuration and the inbox destination
	// (the address inbound messages arrive at) from the service options and
	// resolved bindings.
	channel func(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error)
	// tune, when set, adjusts the channel configuration with the host's
	// settings (a poll interval), after channel built it.
	tune func(model.Extension, Options) (model.Extension, error)
	// ingress is how the events of a receiving service arrive; empty is
	// polling.
	ingress msgtypes.IngressMode
	// address renders a provider address as aps carries it in sender and
	// channel ids.
	address func(string) string
	// thread is the thread a received message belongs to, when the provider
	// scopes replies to the message they quote; nil for a provider that does
	// not, or a message that quotes nothing.
	thread func(*model.Message) *msgtypes.Thread
	// normalize, when set, completes the normalized message from what the
	// adapter carries beyond sender and text: its own id, channel, thread,
	// metadata and the attachments it describes without staging bytes. It
	// does no I/O.
	normalize func(*model.Message, *msgtypes.NormalizedMessage)
	// interaction, when set, maps an interaction uma recorded (a command, a
	// button press) onto the normalized message the action runs for: it fills
	// the text, the channel, the thread, the id and the metadata, and reports
	// false for an interaction that is not run. It does no I/O. Nil leaves
	// the adapter's interactions recorded by uma and not run.
	interaction func(*model.Interaction, *msgtypes.NormalizedMessage) bool
	// refuse, when set, names the reason a received message is not handled
	// at all (an automated sender); it runs before the service policy.
	refuse func(*model.Message) string
	// noRedirect marks an adapter that sends a credential to a URL the
	// operator configured: its HTTP client must never follow a redirect.
	noRedirect bool
	// socket marks an adapter that opens a WebSocket through the HTTP
	// client: the client must set no overall timeout, which would cap the
	// connection and hide its upgraded body from the dial.
	socket bool
	// bind, when set, returns the entry for one service, for hooks that need
	// its options (the bot user whose mention addresses it).
	bind func(e entry, options map[string]string) entry
	// selection is the conversation selection mode of the inbox, which also
	// decides where a reply goes; empty is per contact.
	selection string
	// webhookPurpose is the credential purpose of the generic webhook
	// authentication the adapter verifies; empty for a provider signature.
	webhookPurpose string
}

// fixed returns a purposes function for a static map.
func fixed(purposes map[string]string) func(map[string]string) map[string]string {
	return func(map[string]string) map[string]string { return purposes }
}

func same(s string) string { return s }

var catalogue = map[string]entry{
	"twilio.sms": {
		typeKey: model.TypeTwilioSms,
		factory: func(d factoryDeps) adapter.Factory {
			return sms.NewFactory(sms.Options{BaseURL: d.opts.TwilioBaseURL, Timeout: d.opts.RESTTimeout})
		},
		purposes: fixed(map[string]string{
			sms.PurposeREST:    core.EnvTwilioAuthToken,
			sms.PurposeWebhook: core.EnvTwilioAuthToken,
		}),
		channel: func(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
			sid, err := requireBinding(binding, core.EnvTwilioAccountSID)
			if err != nil {
				return model.Extension{}, "", err
			}
			cfg := sms.Config{
				AccountSID:          sid,
				From:                options["from"],
				MessagingServiceSID: options["messaging_service_sid"],
				WebhookURL:          options["webhook_url"],
			}
			return cfg.Extension(), cfg.From, nil
		},
		address: same,
	},
	"twilio.whatsapp": {
		typeKey: model.TypeTwilioWhatsapp,
		factory: func(d factoryDeps) adapter.Factory {
			return twhatsapp.NewFactory(twhatsapp.Options{BaseURL: d.opts.TwilioBaseURL, Timeout: d.opts.RESTTimeout})
		},
		purposes: fixed(map[string]string{
			twhatsapp.PurposeREST:    core.EnvTwilioAuthToken,
			twhatsapp.PurposeWebhook: core.EnvTwilioAuthToken,
		}),
		channel: func(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
			sid, err := requireBinding(binding, core.EnvTwilioAccountSID)
			if err != nil {
				return model.Extension{}, "", err
			}
			cfg := twhatsapp.Config{
				AccountSID:          sid,
				From:                options["from"],
				MessagingServiceSID: options["messaging_service_sid"],
				WebhookURL:          options["webhook_url"],
			}
			return cfg.Extension(), cfg.From, nil
		},
		// aps carries Twilio WhatsApp addresses with their whatsapp: prefix
		// in sender and channel ids; uma strips it.
		address: func(s string) string {
			if s == "" || strings.HasPrefix(s, "whatsapp:") {
				return s
			}
			return "whatsapp:" + s
		},
	},
	"meta.whatsapp": {
		typeKey: model.TypeMetaWhatsapp,
		factory: func(d factoryDeps) adapter.Factory {
			return whatsapp.NewFactory(whatsapp.Options{BaseURL: d.opts.GraphBaseURL})
		},
		purposes: fixed(map[string]string{
			whatsapp.PurposeGraph:       core.EnvWhatsAppToken,
			whatsapp.PurposeAppSecret:   core.EnvWhatsAppSecret,
			whatsapp.PurposeVerifyToken: core.EnvWhatsAppVerify,
		}),
		channel: func(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
			cfg := whatsapp.Config{PhoneNumberID: options["phone_number_id"]}
			return cfg.Extension(), cfg.PhoneNumberID, nil
		},
		address: same,
		// The native Cloud provider scopes a reply to the message it quotes
		// (context.id); uma keeps that context in the inbound payload
		// extension of the message.
		thread: func(m *model.Message) *msgtypes.Thread {
			for _, ext := range m.Metadata {
				if ext.Name != whatsapp.InboundSchema {
					continue
				}
				var inbound struct {
					Context struct {
						ID string `json:"id"`
					} `json:"context"`
				}
				if json.Unmarshal(ext.Data, &inbound) == nil && inbound.Context.ID != "" {
					return &msgtypes.Thread{ID: inbound.Context.ID, Type: msgtypes.ThreadTypeReply}
				}
			}
			return nil
		},
	},
	core.UmaAdapterRelay:         relayEntry,
	core.UmaAdapterHTTPMail:      httpMailEntry,
	core.UmaAdapterTeams:         teamsEntry,
	core.UmaAdapterTelegram:      telegramEntry,
	"slack.chat":                 slackEntry,
	core.UmaAdapterDiscord:       discordEntry,
	core.UmaAdapterIMAPMail:      imapEntry,
	core.UmaAdapterSMTPMail:      smtpEntry,
	core.UmaAdapterGoogleMail:    googleEntry,
	core.UmaAdapterMicrosoftMail: microsoftEntry,
}

func requireBinding(binding func(string) (string, bool), name string) (string, error) {
	v, ok := binding(name)
	if !ok {
		return "", fmt.Errorf("env binding %s is not available", name)
	}
	return v, nil
}

func lookupEntry(key string) (entry, error) {
	e, ok := catalogue[strings.TrimSpace(key)]
	if !ok {
		return entry{}, fmt.Errorf("unsupported uma adapter %q (one of %s)", key, strings.Join(core.UmaAdapterCatalogue(), ", "))
	}
	return e, nil
}

// selectionRule is the entry's inbox selection: per contact, the default,
// with its lifecycle rules, or the entry's own mode, which takes none.
func (e entry) selectionRule() model.Selection {
	if e.selection != "" {
		return model.Selection{Mode: e.selection}
	}
	lock := true
	return model.Selection{Mode: model.ModePerContact, LockToSingle: &lock, LifecycleRules: model.RuleSetContactLifecycleV1}
}
