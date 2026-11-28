package umabridge

import (
	"errors"
	"strings"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/mail/imap"
	"hop.top/uma/model"
)

// imapEntry hosts a mailbox read over IMAP and answered over SMTP submission.
// `aps serve` runs the receiver (IDLE, or polling on a server without it);
// there is no webhook. Replies go through the same account's submission
// server, with the same credential.
var imapEntry = entry{
	typeKey: model.TypeImapMail,
	factory: func(factoryDeps) adapter.Factory { return imap.NewFactory(imap.Options{}) },
	// The credential of both purposes comes from credentialSpecs.
	purposes:        fixed(nil),
	credentialSpecs: imapCredentialSpecs,
	channel:         imapChannel,
	tune:            tuneMailPoll("poll_interval_ms"),
	address:         same,
	normalize:       stableMailMessage("imap"),
	refuse:          refuseAutomatedMail,
}

// imapCredentialSpecs gives the IMAP and submission purposes the one
// credential of the service: a password, a client certificate or an OAuth2
// refresh token, whichever its bindings hold.
func imapCredentialSpecs(options map[string]string) (map[string]credSpec, error) {
	spec := credSpec{
		Password: &passwordSpec{User: core.EnvIMAPUsername, Secret: core.EnvIMAPPassword},
		Cert:     &certSpec{Cert: core.EnvIMAPClientCert, Key: core.EnvIMAPClientKey},
	}
	provider, err := mailOAuth(options)
	if err != nil {
		return nil, err
	}
	if provider != nil {
		spec.OAuth = &oauthSpec{
			Provider: *provider, ClientID: core.EnvIMAPOAuthClientID, ClientSecret: core.EnvIMAPOAuthClientSecret,
			RefreshToken: core.EnvIMAPOAuthRefreshToken, User: core.EnvIMAPUsername,
		}
	}
	return map[string]credSpec{imap.PurposeIMAP: spec, imap.PurposeSubmission: spec}, nil
}

func imapChannel(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
	address, err := model.NormalizeEmail(strings.TrimSpace(options[core.OptionMailAddress]))
	if err != nil {
		return model.Extension{}, "", errors.New("option " + core.OptionMailAddress + " must be a bare address")
	}
	in, err := mailServer(options, core.OptionIMAPHost, core.OptionIMAPPort, core.OptionIMAPSecurity, core.MailSecurityTLS, imapPorts)
	if err != nil {
		return model.Extension{}, "", err
	}
	out, err := mailServer(options, core.OptionSMTPHost, core.OptionSMTPPort, core.OptionSMTPSecurity, core.MailSecurityStartTLS, submissionPorts)
	if err != nil {
		return model.Extension{}, "", err
	}
	cfg := imap.Config{
		Address: address,
		Mailbox: strings.TrimSpace(options[core.OptionMailMailbox]),
		IMAP: imap.Server{
			Host: in.Host, TLSPort: in.TLSPort, StartTLSPort: in.StartTLSPort, PlainPort: in.PlainPort,
			AllowPlaintextLoopback: in.AllowPlaintextLoopback,
		},
		Submission: imap.Server{
			Host: out.Host, TLSPort: out.TLSPort, StartTLSPort: out.StartTLSPort, PlainPort: out.PlainPort,
			AllowPlaintextLoopback: out.AllowPlaintextLoopback,
		},
	}
	return cfg.Extension(), address, nil
}
