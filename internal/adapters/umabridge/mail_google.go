package umabridge

import (
	"encoding/json"
	"errors"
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
// The adapter's Pub/Sub push (users.watch to a topic, an OIDC-authenticated
// push subscription) is not configured: the channel carries no topic, so the
// receiver relies on history polling alone and there is no webhook to mount.
// Replies are sent through users.messages.send.
var googleEntry = entry{
	typeKey: model.TypeGoogleMail,
	factory: func(d factoryDeps) adapter.Factory {
		return google.NewFactory(google.Options{Endpoint: d.opts.Mail.GmailEndpoint})
	},
	purposes: fixed(nil),
	credentialSpecs: func(map[string]string) (map[string]credSpec, error) {
		return map[string]credSpec{google.PurposeGmail: {OAuth: &oauthSpec{
			Provider: googleOAuth(), ClientID: core.EnvGoogleClientID, ClientSecret: core.EnvGoogleClientSecret,
			RefreshToken: core.EnvGoogleRefreshToken,
		}}}, nil
	},
	channel:   googleChannel,
	tune:      tuneMailPoll("poll_interval_ms"),
	address:   same,
	normalize: stableMailMessage("gmail"),
}

// googleChannel configures the mailbox of the access token's user ("me"). The
// inbox destination is the mailbox address, or "me" when the service names
// none.
func googleChannel(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
	cfg := google.Config{}
	destination := "me"
	if raw := strings.TrimSpace(options[core.OptionMailAddress]); raw != "" {
		address, err := model.NormalizeEmail(raw)
		if err != nil {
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
