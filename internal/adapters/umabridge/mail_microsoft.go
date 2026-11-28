package umabridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/mail/microsoft"
	"hop.top/uma/model"
)

// microsoftEntry hosts a Microsoft 365 or Outlook.com mailbox over Microsoft
// Graph. `aps serve` runs the receiver, which resumes a delta query on the
// inbox every round.
//
// Graph change notifications are opt-in: with option notification_url (the
// public https URL of the service webhook) the receiver keeps a subscription
// on the inbox, and the webhook answers Graph's validationToken handshake and
// takes the notifications, which the adapter accepts only with the clientState
// it derived from the secret bound to MICROSOFT_NOTIFICATION_SECRET. A
// notification wakes the receiver; delta polling stays on as the safety net,
// every poll_interval_ms (five minutes by default). Without a notification URL
// there is no webhook to mount. Replies go through createReply and send. The token is Microsoft's, minted at the global
// endpoint of the service's tenant; the national clouds are not hosted.
var microsoftEntry = entry{
	typeKey: model.TypeMicrosoftMail,
	// Auto-replies and bounces never run the action (mail loops).
	refuse: refuseAutomatedMail,
	factory: func(d factoryDeps) adapter.Factory {
		return microsoft.NewFactory(microsoft.Options{Endpoint: d.opts.Mail.GraphEndpoint})
	},
	purposes: microsoftPurposes,
	credentialSpecs: func(options map[string]string) (map[string]credSpec, error) {
		provider, err := microsoftOAuth(strings.TrimSpace(options[core.OptionTeamsTenantID]))
		if err != nil {
			return nil, err
		}
		return map[string]credSpec{microsoft.PurposeGraph: {OAuth: &oauthSpec{
			Provider: provider, ClientID: core.EnvMicrosoftClientID, ClientSecret: core.EnvMicrosoftClientSecret,
			RefreshToken: core.EnvMicrosoftRefreshToken,
		}}}, nil
	},
	channel:   microsoftChannel,
	tune:      tuneMailPoll,
	address:   same,
	normalize: stableMailMessage("graph"),
}

// microsoftPurposes binds the secret the notification client state is derived
// from, for a service that takes change notifications.
func microsoftPurposes(options map[string]string) map[string]string {
	if !core.GraphPushEnabled(options) {
		return nil
	}
	return map[string]string{microsoft.PurposeNotifications: core.EnvMicrosoftNotificationSecret}
}

// microsoftChannel configures the mailbox: the option mailbox (a user ID or
// user principal name), else the signed-in user (/me), with its poll interval
// and, when the service names a notification URL, its change notifications.
// The inbox destination is the mailbox, or "me".
func microsoftChannel(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
	mailbox := strings.TrimSpace(options[core.OptionMailMailbox])
	poll, err := core.MailPollInterval(options)
	if err != nil {
		return model.Extension{}, "", fmt.Errorf("microsoft.mail: %w", err)
	}
	cfg := microsoft.Config{
		Mailbox:         mailbox,
		NotificationURL: strings.TrimSpace(options[core.OptionMailNotificationURL]),
		PollIntervalMS:  poll.Milliseconds(),
	}
	if cfg.NotificationURL != "" {
		// The client state is an HMAC under this secret: refuse to start
		// without one rather than subscribe with a state anyone can compute.
		secret, ok := binding(core.EnvMicrosoftNotificationSecret)
		switch {
		case !ok || secret == "":
			return model.Extension{}, "", errors.New("env binding " + core.EnvMicrosoftNotificationSecret + " resolves to nothing")
		case len(secret) < core.MinNotificationSecretBytes:
			return model.Extension{}, "", fmt.Errorf("env binding %s is %d bytes; at least %d are required",
				core.EnvMicrosoftNotificationSecret, len(secret), core.MinNotificationSecretBytes)
		}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return model.Extension{}, "", errors.New("microsoft.mail configuration: " + err.Error())
	}
	destination := "me"
	if mailbox != "" {
		destination = mailbox
	}
	return model.Extension{Name: microsoft.ConfigSchema, Version: microsoft.ConfigVersion, Data: data}, destination, nil
}
