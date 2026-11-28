package core

import (
	"strings"
)

// Binding names a migrated email service carries a literal webhook secret
// under when its options named none: the retired ticket service read such a
// secret straight from its options, and uma reads secrets from bindings only.
const (
	EnvMailWebhookToken  = "MAIL_WEBHOOK_TOKEN"  //nolint:gosec // binding name, not a credential
	EnvMailWebhookSecret = "MAIL_WEBHOOK_SECRET" //nolint:gosec // binding name, not a credential
)

func init() {
	RegisterServiceMigration(ServiceTypeTicket, "email", migrateTicketEmail)
}

// emailWebhookAuthOptions are the generic webhook auth options of the retired
// ticket service that http.mail reads under the same names (see
// UmaWebhookAuthFor), carried as they are.
var emailWebhookAuthOptions = []string{
	OptionAuthScheme, OptionAuthTokenEnv, OptionSignatureSecretEnv, OptionAuthHeader,
	OptionTimestampHeader, OptionRequireTimestamp, OptionTimestampTolerance,
	OptionReplayIDHeader, OptionRequireReplayCheck,
}

// migrateTicketEmail rewrites a ticket service of the retired email adapter
// as a message service of uma's http.mail: dispatch (default_action or the
// route table), the sender allowlist and the request authentication are
// carried; the accepted recipient addresses, which the ticket service took
// from the payload, are what the old configuration cannot supply. http.mail
// receives only, so replies are off.
//
// Authentication: the retired service read a secret from the process
// environment variable its *_env option named, or from a literal in its
// options (the literal won). http.mail reads secrets from bindings, which
// resolve against the profile's secrets and then the environment: a named
// variable becomes the binding "secret:NAME", which reads the same variable,
// and a literal is carried into a binding in the same config.
func migrateTicketEmail(svc *ServiceConfig) (*ServiceConfig, []string) {
	out := &ServiceConfig{
		ID: svc.ID, Type: ServiceTypeMessage, Adapter: AdapterUma, Profile: svc.Profile, Description: svc.Description,
		Env: map[string]string{}, Options: map[string]string{OptionUmaAdapter: UmaAdapterHTTPMail},
	}
	if svc.Labels != nil {
		out.Labels = make(map[string]string, len(svc.Labels))
		for k, v := range svc.Labels {
			out.Labels[k] = v
		}
	}
	for k, v := range svc.Env {
		out.Env[k] = v
	}
	if svc.Routing != nil {
		routing := *svc.Routing
		out.Routing = &routing
	}
	opt := func(key string) string { return strings.TrimSpace(svc.Options[key]) }
	for _, key := range []string{OptionDefaultAction, OptionAllowedSenders} {
		if v := opt(key); v != "" {
			out.Options[key] = v
		}
	}
	for _, key := range emailWebhookAuthOptions {
		if v := opt(key); v != "" {
			out.Options[key] = v
		}
	}
	for _, key := range []string{OptionAuthAllowUnsigned, OptionAuthPayload, OptionAuthMinSecretBytes} {
		if v := opt(key); v != "" {
			out.Options[key] = v
		}
	}
	// http.mail takes no reply: say so, as `service add` would be asked to.
	out.Options["reply"] = replyNone

	carryLiteralSecret(svc, out, OptionAuthToken, OptionAuthTokenEnv, EnvMailWebhookToken)
	carryLiteralSecret(svc, out, OptionSignatureSecret, OptionSignatureSecretEnv, EnvMailWebhookSecret)
	// A variable named by an *_env option is the binding of that name.
	for _, key := range []string{OptionAuthTokenEnv, OptionSignatureSecretEnv} {
		if name := strings.TrimSpace(out.Options[key]); name != "" && strings.TrimSpace(out.Env[name]) == "" {
			out.Env[name] = "secret:" + name
		}
	}
	return out, missingEmailMigration(out)
}

// carryLiteralSecret moves a literal secret of the retired service's options
// into the binding its *_env option names, or into the default binding when
// it names none. The literal won over the variable, so it replaces whatever
// the binding held.
func carryLiteralSecret(svc, out *ServiceConfig, literalOpt, envOpt, defaultBinding string) {
	literal := strings.TrimSpace(svc.Options[literalOpt])
	if literal == "" {
		return
	}
	name := strings.TrimSpace(svc.Options[envOpt])
	if name == "" {
		name = defaultBinding
	}
	out.Options[envOpt] = name
	out.Env[name] = literal
}

// missingEmailMigration names what the rewritten service still needs: the
// recipients, and whatever of the webhook authentication http.mail cannot be
// given from the old options.
func missingEmailMigration(out *ServiceConfig) []string {
	var missing []string
	if len(UmaMailRecipients(out.Options)) == 0 {
		missing = append(missing, OptionRecipients+" (the addresses http.mail accepts mail for)")
	}
	auth, issues := UmaWebhookAuthFor(out.Options)
	if auth.Scheme == "" && ApsAuthScheme(out.Options) == "" {
		return append(missing, OptionAuthScheme+" with "+OptionAuthTokenEnv+" or "+OptionSignatureSecretEnv+" (http.mail has no unauthenticated mode)")
	}
	for _, issue := range issues {
		switch {
		case strings.Contains(issue, "reads its webhook secret from a binding only"):
			name := OptionAuthTokenEnv
			if auth.Scheme == UmaSchemeHMAC || auth.Scheme == UmaSchemeEd25519 || ApsAuthScheme(out.Options) == AuthSchemeHMACSHA256 || ApsAuthScheme(out.Options) == AuthSchemeEd25519 {
				name = OptionSignatureSecretEnv
			}
			missing = append(missing, name)
		case strings.Contains(issue, "is not covered by"):
			missing = appendOnce(missing, OptionAuthAllowUnsigned+" or "+OptionAuthPayload+" (the timestamp or replay header is not signed)")
		default:
			missing = appendOnce(missing, "webhook auth options (see `aps service validate`)")
		}
	}
	return missing
}

func appendOnce(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}
