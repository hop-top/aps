package umabridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/mail/google"
	"hop.top/uma/model"
)

// googleEntry hosts a Gmail mailbox over the Gmail API. `aps serve` runs the
// receiver, which reads users.history from the stored history id every round
// and fills a first synchronization from the inbox of the last hour.
//
// Pub/Sub push is opt-in: with option topic the receiver keeps a users.watch
// on it, and the service webhook takes the push subscription's requests, which
// the adapter authenticates (OIDC token: Google's signature, the audience in
// push_audience, the service account in push_service_account) before it reads
// anything. A push wakes the receiver; history polling stays on as the safety
// net, every poll_interval_ms (five minutes by default). Without a topic there
// is no webhook to mount. Replies are sent through users.messages.send.
var googleEntry = entry{
	typeKey: model.TypeGoogleMail,
	// Auto-replies and bounces never run the action (mail loops).
	refuse: refuseAutomatedMail,
	factory: func(d factoryDeps) adapter.Factory {
		return google.NewFactory(google.Options{Endpoint: d.opts.Mail.GmailEndpoint, CertsURL: d.opts.Mail.GoogleCertsURL})
	},
	purposes: fixed(nil),
	credentialSpecs: func(map[string]string) (map[string]credSpec, error) {
		return map[string]credSpec{google.PurposeGmail: {OAuth: &oauthSpec{
			Provider: googleOAuth(), ClientID: core.EnvGoogleClientID, ClientSecret: core.EnvGoogleClientSecret,
			RefreshToken: core.EnvGoogleRefreshToken,
		}}}, nil
	},
	channel:   googleChannel,
	tune:      tuneMailPoll,
	address:   same,
	normalize: stableMailMessage("gmail"),
}

// googleChannel configures the mailbox of the access token's user ("me"), its
// poll interval and, when the service names a topic, its push. The inbox
// destination is the mailbox address, or "me" when the service names none.
func googleChannel(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
	cfg := google.Config{
		Topic:              strings.TrimSpace(options[core.OptionMailTopic]),
		PushAudience:       strings.TrimSpace(options[core.OptionMailPushAudience]),
		PushServiceAccount: strings.TrimSpace(options[core.OptionMailPushServiceAccount]),
	}
	poll, err := core.MailPollInterval(options)
	if err != nil {
		return model.Extension{}, "", fmt.Errorf("google.mail: %w", err)
	}
	cfg.PollIntervalMS = poll.Milliseconds()
	destination := "me"
	if raw := strings.TrimSpace(options[core.OptionMailAddress]); raw != "" {
		address, normErr := model.NormalizeEmail(raw)
		if normErr != nil {
			return model.Extension{}, "", errors.New("option " + core.OptionMailAddress + " must be a bare address")
		}
		cfg.Address, destination = address, address
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return model.Extension{}, "", errors.New("google.mail configuration: " + err.Error())
	}
	return model.Extension{Name: google.ConfigSchema, Version: google.ConfigVersion, Data: data}, destination, nil
}
