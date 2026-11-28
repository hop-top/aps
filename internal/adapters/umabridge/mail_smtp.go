package umabridge

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/logging"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/mail/smtp"
	"hop.top/uma/model"
)

// smtpEntry hosts an inbound MX listener. The listener binds only to the
// address of the service's listen option, and a non-loopback one only with
// insecure_remote=true: it takes unauthenticated, unencrypted SMTP. It is
// owned by the receiver `aps serve` runs for the service and has no webhook.
// Mail is accepted only for the listed recipients; replies leave through the
// relay of the service.
var smtpEntry = entry{
	typeKey: model.TypeSmtpMail,
	factory: func(d factoryDeps) adapter.Factory {
		return smtp.NewFactory(smtp.Options{Listen: smtpListen(d.service, d.opts.Mail.logger()), Resolver: d.opts.Mail.Resolver})
	},
	purposes:        fixed(nil),
	credentialSpecs: smtpCredentialSpecs,
	channel:         smtpChannel,
	address:         same,
	normalize:       mailboxMessage,
	refuse:          refuseAutomatedMail,
	ingress:         msgtypes.IngressModeStream,
}

func smtpCredentialSpecs(options map[string]string) (map[string]credSpec, error) {
	spec := credSpec{
		Password: &passwordSpec{User: core.EnvSMTPUsername, Secret: core.EnvSMTPPassword},
		Cert:     &certSpec{Cert: core.EnvSMTPClientCert, Key: core.EnvSMTPClientKey},
	}
	provider, err := mailOAuth(options)
	if err != nil {
		return nil, err
	}
	if provider != nil {
		spec.OAuth = &oauthSpec{
			Provider: *provider, ClientID: core.EnvSMTPOAuthClientID, ClientSecret: core.EnvSMTPOAuthClientSecret,
			RefreshToken: core.EnvSMTPOAuthRefreshToken, User: core.EnvSMTPUsername,
		}
	}
	return map[string]credSpec{smtp.PurposeRelay: spec}, nil
}

func smtpChannel(options map[string]string, _ func(string) (string, bool)) (model.Extension, string, error) {
	if _, _, err := smtpListenAddress(options); err != nil {
		return model.Extension{}, "", err
	}
	address, err := model.NormalizeEmail(strings.TrimSpace(options[core.OptionMailAddress]))
	if err != nil {
		return model.Extension{}, "", errors.New("option " + core.OptionMailAddress + " must be a bare address")
	}
	relay, err := mailServer(options, core.OptionRelayHost, core.OptionRelayPort, core.OptionRelaySecurity, core.MailSecurityStartTLS, submissionPorts)
	if err != nil {
		return model.Extension{}, "", err
	}
	cfg := smtp.Config{
		Hostname: core.UmaMailHostname(options),
		From:     address,
		Relay: smtp.Relay{
			Host: relay.Host, TLSPort: relay.TLSPort, StartTLSPort: relay.StartTLSPort, PlainPort: relay.PlainPort,
			AllowPlaintextLoopback: relay.AllowPlaintextLoopback,
		},
	}
	for _, r := range core.UmaMailRecipients(options) {
		norm, nerr := model.NormalizeEmail(r)
		if nerr != nil {
			return model.Extension{}, "", fmt.Errorf("option %s: not a bare address", core.OptionRecipients)
		}
		cfg.Recipients = append(cfg.Recipients, smtp.Recipient{Address: norm, Destination: mailDestination})
	}
	return cfg.Extension(), mailDestination, nil
}

// smtpListenAddress is the address of the listen option once judged: the
// bridge refuses a service whose listener would be reachable off-host unless
// the operator said so, whatever validation did before.
func smtpListenAddress(options map[string]string) (addr string, insecure bool, err error) {
	addr, loopback, err := core.UmaListenAddress(options)
	if err != nil {
		return "", false, fmt.Errorf("uma smtp.mail: %w", err)
	}
	insecure = strings.EqualFold(strings.TrimSpace(options[core.OptionInsecureRemote]), "true")
	if !loopback && !insecure {
		return "", false, fmt.Errorf("option %s is not a loopback address; set %s=true to bind it anyway", core.OptionSMTPListen, core.OptionInsecureRemote)
	}
	return addr, insecure && !loopback, nil
}

// smtpListen is the adapter's listener: the one address the service named.
func smtpListen(options map[string]string, log *logging.Logger) func(context.Context, model.Channel) (net.Listener, error) {
	return func(ctx context.Context, _ model.Channel) (net.Listener, error) {
		addr, remote, err := smtpListenAddress(options)
		if err != nil {
			return nil, err
		}
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("listen: %w", err)
		}
		if remote {
			log.Warn("uma smtp.mail listens on a non-loopback address: it takes unauthenticated, "+
				"unencrypted SMTP from the network", "address", ln.Addr().String())
		}
		return ln, nil
	}
}
