package core

import (
	"net/url"
	"regexp"
	"strings"
)

// UmaAdapterTeams is the uma adapter key of Microsoft Teams bots.
const UmaAdapterTeams = "microsoft.teams"

// Env bindings of a microsoft.teams service. The app id and password keep the
// names the aps-native Teams provider reads; the certificate pair is the
// alternative to the password that uma's Bot Connector token source accepts.
const (
	EnvTeamsAppID       = "TEAMS_APP_ID"
	EnvTeamsAppPassword = "TEAMS_APP_PASSWORD" //nolint:gosec // binding name, not a credential
	// EnvTeamsCertificate holds the PEM certificate registered for the bot's
	// app, and EnvTeamsPrivateKey the PEM RSA key it signs with.
	EnvTeamsCertificate = "TEAMS_APP_CERTIFICATE"
	EnvTeamsPrivateKey  = "TEAMS_APP_PRIVATE_KEY"
)

// Options of a microsoft.teams service.
const (
	OptionTeamsTenantID   = "tenant_id"
	OptionTeamsServiceURL = "service_url"
)

var teamsGUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// umaTeamsSpec is the contract of the uma microsoft.teams adapter. uma
// authenticates every inbound activity against the Bot Framework's keys and
// the bot's app id, so the webhook needs no secret of its own; the only
// credentials are the ones that mint the Bot Connector token for replies.
var umaTeamsSpec = UmaAdapterSpec{
	Key:         UmaAdapterTeams,
	Platform:    probeAdapterTeams,
	RequiredEnv: []string{EnvTeamsAppID},
	OptionalEnv: []string{EnvTeamsAppPassword, EnvTeamsCertificate, EnvTeamsPrivateKey},
	Verifies:    "the Bot Framework token",
	validate:    validateUmaTeams,
}

// validateUmaTeams checks the options and the credential form of a
// microsoft.teams service: a tenant and a Bot Connector service URL, and
// exactly one of a client secret or a certificate with its key.
func validateUmaTeams(svc *ServiceConfig, r *ServiceValidationResult) {
	tenant := strings.TrimSpace(svc.Options[OptionTeamsTenantID])
	if !teamsGUID.MatchString(tenant) {
		r.Issues = append(r.Issues, "uma microsoft.teams requires option "+OptionTeamsTenantID+" (the Microsoft Entra tenant ID, a GUID)")
	}
	if !validTeamsServiceURL(svc.Options[OptionTeamsServiceURL]) {
		r.Issues = append(r.Issues, "uma microsoft.teams requires option "+OptionTeamsServiceURL+
			" (the Bot Connector URL Teams puts on activities, such as https://smba.trafficmanager.net/teams/; https, no credentials, query or fragment)")
	}
	bound := func(name string) bool { return strings.TrimSpace(svc.Env[name]) != "" }
	secret, cert, key := bound(EnvTeamsAppPassword), bound(EnvTeamsCertificate), bound(EnvTeamsPrivateKey)
	switch {
	case secret && (cert || key):
		r.Issues = append(r.Issues, "uma microsoft.teams takes a client secret ("+EnvTeamsAppPassword+") or a certificate ("+
			EnvTeamsCertificate+" with "+EnvTeamsPrivateKey+"), not both")
	case !secret && !cert && !key:
		r.Issues = append(r.Issues, "missing env binding "+EnvTeamsAppPassword+" (or "+EnvTeamsCertificate+" with "+EnvTeamsPrivateKey+")")
	case !secret && cert != key:
		r.Issues = append(r.Issues, "uma microsoft.teams certificate credentials need both "+EnvTeamsCertificate+" and "+EnvTeamsPrivateKey)
	}
}

// validTeamsServiceURL reports whether raw is a Bot Connector URL uma accepts:
// https, with no credentials, query or fragment.
func validTeamsServiceURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	return raw != "" && err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}
