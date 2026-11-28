package umabridge

import (
	"encoding/json"
	"errors"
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
// Graph change notifications (a subscription with a public notification URL,
// answered by a webhook that checks validationToken and clientState) are not
// configured: the channel carries no notification URL, so the receiver relies
// on delta polling alone and there is no webhook to mount. Replies go through
// createReply and send. The token is Microsoft's, minted at the global
// endpoint of the service's tenant; the national clouds are not hosted.
var microsoftEntry = entry{
	typeKey: model.TypeMicrosoftMail,
	factory: func(d factoryDeps) adapter.Factory {
		return microsoft.NewFactory(microsoft.Options{Endpoint: d.opts.Mail.GraphEndpoint})
	},
	purposes: fixed(nil),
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
	tune:      tuneMailPoll("poll_interval_ms"),
	address:   same,
	normalize: stableMailMessage("graph"),
}

// microsoftChannel configures the mailbox: the option mailbox (a user ID or
// user principal name), else the signed-in user (/me). The inbox destination
// is the mailbox, or "me".
func microsoftChannel(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
	mailbox := strings.TrimSpace(options[core.OptionMailMailbox])
	data, err := json.Marshal(microsoft.Config{Mailbox: mailbox})
	if err != nil {
		return model.Extension{}, "", errors.New("microsoft.mail configuration: " + err.Error())
	}
	destination := "me"
	if mailbox != "" {
		destination = mailbox
	}
	return model.Extension{Name: microsoft.ConfigSchema, Version: microsoft.ConfigVersion, Data: data}, destination, nil
}
