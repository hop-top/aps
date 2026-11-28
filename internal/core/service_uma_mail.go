package core

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// The uma mail adapters that read or serve a mailbox without a webhook of
// the provider's: aps runs a receiver for each under `aps serve`.
const (
	UmaAdapterIMAPMail      = "imap.mail"
	UmaAdapterSMTPMail      = "smtp.mail"
	UmaAdapterGoogleMail    = "google.mail"
	UmaAdapterMicrosoftMail = "microsoft.mail"
)

// Receive modes of the mail adapters. A mailbox receiver reads the mailbox
// (IMAP IDLE or polling, Gmail history, Graph delta); the listener accepts
// inbound SMTP on the address option listen. Neither has a webhook.
const (
	UmaReceiveMailbox  = "mailbox"
	UmaReceiveListener = "listener"
)

// Env bindings of an imap.mail service. One credential serves both IMAP
// retrieval and SMTP submission: a password, a client certificate, or an
// OAuth2 refresh token.
const (
	EnvIMAPUsername          = "IMAP_USERNAME"
	EnvIMAPPassword          = "IMAP_PASSWORD"
	EnvIMAPClientCert        = "IMAP_CLIENT_CERT"
	EnvIMAPClientKey         = "IMAP_CLIENT_KEY"
	EnvIMAPOAuthClientID     = "IMAP_OAUTH_CLIENT_ID"
	EnvIMAPOAuthClientSecret = "IMAP_OAUTH_CLIENT_SECRET" //nolint:gosec // binding name, not a credential
	EnvIMAPOAuthRefreshToken = "IMAP_OAUTH_REFRESH_TOKEN" //nolint:gosec // binding name, not a credential
)

// Env bindings of an smtp.mail service: the credential of the relay it sends
// through. Inbound mail needs none.
const (
	EnvSMTPUsername          = "SMTP_USERNAME"
	EnvSMTPPassword          = "SMTP_PASSWORD"
	EnvSMTPClientCert        = "SMTP_CLIENT_CERT"
	EnvSMTPClientKey         = "SMTP_CLIENT_KEY"
	EnvSMTPOAuthClientID     = "SMTP_OAUTH_CLIENT_ID"
	EnvSMTPOAuthClientSecret = "SMTP_OAUTH_CLIENT_SECRET" //nolint:gosec // binding name, not a credential
	EnvSMTPOAuthRefreshToken = "SMTP_OAUTH_REFRESH_TOKEN" //nolint:gosec // binding name, not a credential
)

// Env bindings of a google.mail service: the OAuth2 client and the refresh
// token of the mailbox's owner. The access token is minted from them at
// Google's token endpoint.
const (
	EnvGoogleClientID     = "GOOGLE_CLIENT_ID"
	EnvGoogleClientSecret = "GOOGLE_CLIENT_SECRET"
	EnvGoogleRefreshToken = "GOOGLE_REFRESH_TOKEN"
)

// Env bindings of a microsoft.mail service, as for google.mail, at the
// Microsoft identity platform's token endpoint of the service's tenant.
const (
	EnvMicrosoftClientID     = "MICROSOFT_CLIENT_ID"
	EnvMicrosoftClientSecret = "MICROSOFT_CLIENT_SECRET"
	EnvMicrosoftRefreshToken = "MICROSOFT_REFRESH_TOKEN"
)

// Options of the mail adapters.
const (
	// OptionMailAddress is the mailbox address: the From of replies.
	OptionMailAddress = "address"
	// OptionIMAPHost and the options after it name the retrieval and
	// submission servers of an imap.mail service.
	OptionIMAPHost     = "imap_host"
	OptionIMAPPort     = "imap_port"
	OptionIMAPSecurity = "imap_security"
	OptionSMTPHost     = "smtp_host"
	OptionSMTPPort     = "smtp_port"
	OptionSMTPSecurity = "smtp_security"
	OptionMailMailbox  = "mailbox"
	// OptionOAuthProvider names the identity provider of the OAuth2 refresh
	// token of an imap.mail or smtp.mail service: google or microsoft. The
	// token endpoint is fixed per provider, never an option.
	OptionOAuthProvider = "oauth_provider"
	// OptionSMTPListen is the address an smtp.mail service accepts mail on;
	// OptionInsecureRemote lets it be one that is not loopback.
	OptionSMTPListen     = "listen"
	OptionInsecureRemote = "insecure_remote"
	// OptionMailHostname is the name an smtp.mail receiver greets with.
	OptionMailHostname = "hostname"
	// OptionRelayHost, OptionRelayPort and OptionRelaySecurity name the relay
	// an smtp.mail service sends through.
	OptionRelayHost     = "relay_host"
	OptionRelayPort     = "relay_port"
	OptionRelaySecurity = "relay_security"
)

// Security modes of a mail server connection.
const (
	MailSecurityTLS      = "tls"
	MailSecurityStartTLS = "starttls"
	MailSecurityPlain    = "plain"
)

// OAuth2 identity providers of imap.mail and smtp.mail.
const (
	MailOAuthGoogle    = "google"
	MailOAuthMicrosoft = "microsoft"
)

// adviceMailRecipients is the advice for option recipients on an adapter that
// does not read it.
const adviceMailRecipients = "only the http.mail and smtp.mail adapters read it"

// mailCredentialForm names the bindings of the credential kinds one mail
// adapter accepts.
type mailCredentialForm struct {
	user, password, cert, key, clientID, clientSecret, refresh string
	// oauthUser reports that the OAuth2 form also needs the user binding.
	oauthUser bool
}

var (
	imapCredentialForm = mailCredentialForm{
		user: EnvIMAPUsername, password: EnvIMAPPassword, cert: EnvIMAPClientCert, key: EnvIMAPClientKey,
		clientID: EnvIMAPOAuthClientID, clientSecret: EnvIMAPOAuthClientSecret, refresh: EnvIMAPOAuthRefreshToken,
		oauthUser: true,
	}
	smtpCredentialForm = mailCredentialForm{
		user: EnvSMTPUsername, password: EnvSMTPPassword, cert: EnvSMTPClientCert, key: EnvSMTPClientKey,
		clientID: EnvSMTPOAuthClientID, clientSecret: EnvSMTPOAuthClientSecret, refresh: EnvSMTPOAuthRefreshToken,
		oauthUser: true,
	}
)

// validate checks that exactly one credential kind is bound, completely.
// oauth reports whether it is the OAuth2 one.
func (f mailCredentialForm) validate(key string, env map[string]string, result *ServiceValidationResult) (oauth bool) {
	bound := func(name string) bool { return strings.TrimSpace(env[name]) != "" }
	password := bound(f.password)
	cert := bound(f.cert) || bound(f.key)
	oauth = bound(f.clientID) || bound(f.clientSecret) || bound(f.refresh)
	kinds := 0
	for _, k := range []bool{password, cert, oauth} {
		if k {
			kinds++
		}
	}
	prefix := "uma " + key + " "
	switch {
	case kinds == 0 && bound(f.user):
		// A user name alone is a password credential missing its secret.
		requireEnv(env, result, f.password)
	case kinds == 0:
		result.Issues = append(result.Issues, "missing env bindings: "+prefix+"needs a password ("+f.user+", "+f.password+"), "+
			"a client certificate ("+f.cert+", "+f.key+") or an OAuth2 refresh token ("+f.clientID+", "+f.refresh+")")
	case kinds > 1:
		result.Issues = append(result.Issues, prefix+"takes one credential kind (password, client certificate or OAuth2), not several")
	case password:
		requireEnv(env, result, f.user, f.password)
	case cert:
		requireEnv(env, result, f.cert, f.key)
	default:
		requireEnv(env, result, f.clientID, f.refresh)
		if f.oauthUser {
			requireEnv(env, result, f.user)
		}
	}
	return oauth
}

// mailOAuthIssues checks oauth_provider, and the tenant a Microsoft one needs.
func mailOAuthIssues(key string, options map[string]string, result *ServiceValidationResult) {
	switch strings.TrimSpace(options[OptionOAuthProvider]) {
	case MailOAuthGoogle:
	case MailOAuthMicrosoft:
		if !microsoftTenantID.MatchString(strings.TrimSpace(options[OptionTeamsTenantID])) {
			result.Issues = append(result.Issues, "uma "+key+" with OAuth2 at Microsoft requires option "+OptionTeamsTenantID+
				" (a tenant ID or domain, or common, organizations, consumers)")
		}
	default:
		result.Issues = append(result.Issues, "uma "+key+" with an OAuth2 refresh token requires option "+OptionOAuthProvider+
			" (google or microsoft)")
	}
}

// validateMailSecurity checks one server security option.
func validateMailSecurity(key, option string, options map[string]string, result *ServiceValidationResult) {
	switch v := strings.TrimSpace(options[option]); v {
	case "", MailSecurityTLS, MailSecurityStartTLS, MailSecurityPlain:
	default:
		result.Issues = append(result.Issues, fmt.Sprintf("uma %s option %s must be %s, %s or %s (plain only reaches a loopback address)",
			key, option, MailSecurityTLS, MailSecurityStartTLS, MailSecurityPlain))
	}
}

// validateMailPort checks one optional port option.
func validateMailPort(key, option string, options map[string]string, result *ServiceValidationResult) {
	v := strings.TrimSpace(options[option])
	if v == "" {
		return
	}
	if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 65535 {
		result.Issues = append(result.Issues, "uma "+key+" option "+option+" must be a port number")
	}
}

// microsoftTenantID is what a Microsoft token endpoint takes as a tenant: an
// ID, a verified domain, or a well-known alias.
var microsoftTenantID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

func requireMailOption(key, option, what string, options map[string]string, result *ServiceValidationResult) {
	if strings.TrimSpace(options[option]) == "" {
		result.Issues = append(result.Issues, "uma "+key+" requires option "+option+" ("+what+")")
	}
}

func validateMailAddress(key string, options map[string]string, result *ServiceValidationResult, required bool) {
	raw := strings.TrimSpace(options[OptionMailAddress])
	switch {
	case raw == "" && required:
		result.Issues = append(result.Issues, "uma "+key+" requires option "+OptionMailAddress+" (the mailbox address replies are sent from)")
	case raw != "":
		if _, ok := bareAddress(raw); !ok {
			result.Issues = append(result.Issues, "uma "+key+" option "+OptionMailAddress+" must be a bare address")
		}
	}
}

func warnNoAllowedSenders(key string, options map[string]string, result *ServiceValidationResult) {
	if strings.TrimSpace(options[OptionAllowedSenders]) == "" {
		result.Warnings = append(result.Warnings, "uma "+key+" service has no allowed senders; any sender can route inbound mail")
	}
}

var umaIMAPMailSpec = UmaAdapterSpec{
	Key:          UmaAdapterIMAPMail,
	Platform:     umaPlatformEmail,
	receiveModes: []UmaReceiveMode{{Name: UmaReceiveMailbox, Receiver: true}},
	validate:     validateUmaIMAPMail,
}

func validateUmaIMAPMail(svc *ServiceConfig, r *ServiceValidationResult) {
	o := svc.Options
	key := UmaAdapterIMAPMail
	validateMailAddress(key, o, r, true)
	requireMailOption(key, OptionIMAPHost, "the IMAP server", o, r)
	requireMailOption(key, OptionSMTPHost, "the SMTP submission server replies go through", o, r)
	for _, sec := range []string{OptionIMAPSecurity, OptionSMTPSecurity} {
		validateMailSecurity(key, sec, o, r)
	}
	for _, port := range []string{OptionIMAPPort, OptionSMTPPort} {
		validateMailPort(key, port, o, r)
	}
	if imapCredentialForm.validate(key, svc.Env, r) {
		mailOAuthIssues(key, o, r)
	}
	warnNoAllowedSenders(key, o, r)
}

var umaSMTPMailSpec = UmaAdapterSpec{
	Key:          UmaAdapterSMTPMail,
	Platform:     umaPlatformEmail,
	receiveModes: []UmaReceiveMode{{Name: UmaReceiveListener, Receiver: true}},
	validate:     validateUmaSMTPMail,
}

// UmaListenAddress judges the listen option of an smtp.mail service: the
// address to bind and whether it is loopback. The host must be a literal IP
// address or localhost; a name that resolves elsewhere, and an empty host
// (every interface), are not loopback.
func UmaListenAddress(options map[string]string) (addr string, loopback bool, err error) {
	addr = strings.TrimSpace(options[OptionSMTPListen])
	if addr == "" {
		return "", false, fmt.Errorf("option %s is required (host:port)", OptionSMTPListen)
	}
	host, port, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return "", false, fmt.Errorf("option %s must be host:port", OptionSMTPListen)
	}
	if n, convErr := strconv.Atoi(port); convErr != nil || n < 1 || n > 65535 {
		return "", false, fmt.Errorf("option %s must end in a port number", OptionSMTPListen)
	}
	return addr, listenHostIsLoopback(host), nil
}

func listenHostIsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.SplitN(host, "%", 2)[0])
	return err == nil && ip.IsLoopback()
}

func validateUmaSMTPMail(svc *ServiceConfig, r *ServiceValidationResult) {
	o := svc.Options
	key := UmaAdapterSMTPMail
	if _, loopback, err := UmaListenAddress(o); err != nil {
		r.Issues = append(r.Issues, "uma "+key+" "+err.Error())
	} else {
		insecure := strings.EqualFold(strings.TrimSpace(o[OptionInsecureRemote]), "true")
		switch {
		case !loopback && !insecure:
			r.Issues = append(r.Issues, "uma "+key+" option "+OptionSMTPListen+" is not a loopback address; the listener "+
				"takes unauthenticated, unencrypted SMTP, so it binds off-host only with --option "+OptionInsecureRemote+"=true")
		case !loopback:
			r.Warnings = append(r.Warnings, "uma "+key+" listens on a non-loopback address ("+OptionInsecureRemote+"=true): "+
				"it accepts unauthenticated, unencrypted SMTP from the network, and any host that can reach it can submit mail")
		}
	}
	if v := strings.TrimSpace(o[OptionInsecureRemote]); v != "" && !strings.EqualFold(v, "true") && !strings.EqualFold(v, "false") {
		r.Issues = append(r.Issues, "uma "+key+" option "+OptionInsecureRemote+" must be true or false")
	}
	recipients := splitServiceList(o[OptionRecipients])
	if len(recipients) == 0 {
		r.Issues = append(r.Issues, "uma "+key+" requires option "+OptionRecipients+" (the addresses it accepts mail for; mail to any other is refused)")
	}
	seen := map[string]bool{}
	for _, rcpt := range recipients {
		norm, ok := bareAddress(rcpt)
		switch {
		case !ok:
			r.Issues = append(r.Issues, fmt.Sprintf("uma %s option recipients: %q is not a bare address", key, rcpt))
		case seen[norm]:
			r.Issues = append(r.Issues, fmt.Sprintf("uma %s option recipients: %q is listed twice", key, rcpt))
		}
		seen[norm] = true
	}
	validateMailAddress(key, o, r, true)
	if h := strings.TrimSpace(o[OptionMailHostname]); h != "" && !mailHostname(h) {
		r.Issues = append(r.Issues, "uma "+key+" option "+OptionMailHostname+" must be a host name")
	}
	requireMailOption(key, OptionRelayHost, "the relay replies are submitted to", o, r)
	validateMailSecurity(key, OptionRelaySecurity, o, r)
	validateMailPort(key, OptionRelayPort, o, r)
	if smtpCredentialForm.validate(key, svc.Env, r) {
		mailOAuthIssues(key, o, r)
	}
	warnNoAllowedSenders(key, o, r)
}

// UmaMailHostname is the name an smtp.mail receiver greets with: the option,
// else the domain of the service's address.
func UmaMailHostname(options map[string]string) string {
	if h := strings.TrimSpace(options[OptionMailHostname]); h != "" {
		return h
	}
	addr := strings.TrimSpace(options[OptionMailAddress])
	if at := strings.LastIndexByte(addr, '@'); at >= 0 {
		return strings.ToLower(addr[at+1:])
	}
	return ""
}

// mailHostname reports whether s is a DNS host name.
func mailHostname(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
			if !letter && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

var umaGoogleMailSpec = UmaAdapterSpec{
	Key:          UmaAdapterGoogleMail,
	Platform:     umaPlatformEmail,
	RequiredEnv:  []string{EnvGoogleClientID, EnvGoogleRefreshToken},
	OptionalEnv:  []string{EnvGoogleClientSecret},
	receiveModes: []UmaReceiveMode{{Name: UmaReceiveMailbox, Receiver: true}},
	pushWebhook:  GmailPushEnabled,
	validate:     validateUmaGoogleMail,
}

func validateUmaGoogleMail(svc *ServiceConfig, r *ServiceValidationResult) {
	validateMailAddress(UmaAdapterGoogleMail, svc.Options, r, false)
	validateMailPoll(UmaAdapterGoogleMail, svc.Options, r)
	validateGmailPush(svc.Options, r)
	warnNoAllowedSenders(UmaAdapterGoogleMail, svc.Options, r)
}

var umaMicrosoftMailSpec = UmaAdapterSpec{
	Key:          UmaAdapterMicrosoftMail,
	Platform:     umaPlatformEmail,
	RequiredEnv:  []string{EnvMicrosoftClientID, EnvMicrosoftRefreshToken},
	OptionalEnv:  []string{EnvMicrosoftClientSecret, EnvMicrosoftNotificationSecret},
	receiveModes: []UmaReceiveMode{{Name: UmaReceiveMailbox, Receiver: true}},
	pushWebhook:  GraphPushEnabled,
	validate:     validateUmaMicrosoftMail,
}

func validateUmaMicrosoftMail(svc *ServiceConfig, r *ServiceValidationResult) {
	o := svc.Options
	key := UmaAdapterMicrosoftMail
	if !microsoftTenantID.MatchString(strings.TrimSpace(o[OptionTeamsTenantID])) {
		r.Issues = append(r.Issues, "uma "+key+" requires option "+OptionTeamsTenantID+
			" (a tenant ID or domain, or common, organizations, consumers)")
	}
	if m := strings.TrimSpace(o[OptionMailMailbox]); m != "" && strings.ContainsAny(m, " \t\r\n/?#") {
		r.Issues = append(r.Issues, "uma "+key+" option "+OptionMailMailbox+" must be a user ID or user principal name")
	}
	validateMailPoll(key, o, r)
	validateGraphPush(svc, r)
	warnNoAllowedSenders(key, o, r)
}
