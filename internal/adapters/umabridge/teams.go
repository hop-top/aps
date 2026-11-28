package umabridge

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/chat/teams"
	"hop.top/uma/adapter/chat/teams/botauth"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

// teamsEntry hosts the microsoft.teams adapter. One service is one bot
// registration in one tenant. uma checks the Bot Framework token of every
// inbound activity before anything is recorded, and mints the Bot Connector
// token for replies through uma's own token source (package botauth) from the
// service's credential bindings; aps keeps no token code of its own.
var teamsEntry = entry{
	typeKey: model.TypeMicrosoftTeams,
	factory: func(d factoryDeps) adapter.Factory {
		return teams.NewFactory(teams.Options{
			OpenIDMetadataURL: d.opts.TeamsMetadataURL,
			Tokens: func(ch model.Channel) teams.TokenSource {
				var cfg teams.Config
				if json.Unmarshal(ch.Configuration.Data, &cfg) != nil {
					return nil
				}
				return &teamsTokens{
					appID: cfg.AppID, tenant: cfg.TenantID, authority: d.opts.TeamsAuthority,
					creds: d.creds, http: d.http,
				}
			},
		})
	},
	// The connector token comes from the token source, which resolves the
	// bindings itself on every mint, so no purpose is served through the
	// credential port.
	purposes: fixed(map[string]string{}),
	channel: func(options map[string]string, binding func(string) (string, bool)) (model.Extension, string, error) {
		appID, err := requireBinding(binding, core.EnvTeamsAppID)
		if err != nil {
			return model.Extension{}, "", err
		}
		cfg := teams.Config{
			AppID:      strings.TrimSpace(appID),
			TenantID:   strings.TrimSpace(options[core.OptionTeamsTenantID]),
			ServiceURL: strings.TrimSpace(options[core.OptionTeamsServiceURL]),
		}
		// The inbox is bound to the tenant: every envelope names it.
		return cfg.Extension(), cfg.TenantID, nil
	},
	address: same,
	// A reply goes to the conversation the message came from, as the native
	// provider's did, not to the sender's personal chat.
	selection: model.ModePerRoom,
	normalize: teamsNormalize,
}

// teamsTokens is the Bot Connector token source of one service. It wraps
// uma's botauth.Source and resolves the credential bindings whenever it is
// asked for a token, so a rotated secret is picked up without a restart: the
// source underneath is rebuilt when what it signs with changed, and caches
// the token between mints.
type teamsTokens struct {
	appID, tenant, authority string
	creds                    *credentials
	http                     ports.HTTPClient

	mu    sync.Mutex
	signs [4]string
	src   *botauth.Source
}

var _ teams.TokenSource = (*teamsTokens)(nil)

func (t *teamsTokens) Token(ctx context.Context, fresh bool) (botauth.Token, error) {
	src, err := t.source()
	if err != nil {
		return botauth.Token{}, err
	}
	tok, err := src.Token(ctx, fresh)
	if err != nil {
		return botauth.Token{}, fmt.Errorf("teams connector token: %w", err)
	}
	return tok, nil
}

// source returns the botauth source for the credentials as they resolve now.
// An unresolved credential is an unauthorized error naming the binding, never
// its value.
func (t *teamsTokens) source() (*botauth.Source, error) {
	secret, hasSecret := t.creds.value(core.EnvTeamsAppPassword)
	certPEM, hasCert := t.creds.value(core.EnvTeamsCertificate)
	keyPEM, hasKey := t.creds.value(core.EnvTeamsPrivateKey)
	cfg := botauth.Config{AppID: t.appID, Tenant: t.tenant, Authority: t.authority, HTTP: t.http}
	switch {
	case hasSecret && secret != "":
		cfg.Secret = secret
	case hasCert && hasKey && certPEM != "" && keyPEM != "":
		cert, key, err := parseTeamsCertificate(certPEM, keyPEM)
		if err != nil {
			return nil, model.NewError(model.Unauthorized, "Teams certificate credential is unusable: "+err.Error())
		}
		cfg.Certificate, cfg.Key = cert, key
	default:
		return nil, model.NewError(model.Unauthorized, "credential bindings "+core.EnvTeamsAppPassword+
			" or "+core.EnvTeamsCertificate+" with "+core.EnvTeamsPrivateKey+" are not available")
	}
	// What the source signs with, kept to notice a rotation; compared, never
	// derived from or written anywhere.
	signs := [4]string{cfg.Secret, certPEM, keyPEM, t.authority}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.src != nil && sameSigning(t.signs, signs) {
		return t.src, nil
	}
	src, err := botauth.New(cfg)
	if err != nil {
		return nil, model.NewError(model.Unauthorized, "Teams credentials are unusable: "+err.Error())
	}
	t.src, t.signs = src, signs
	return src, nil
}

// parseTeamsCertificate reads the PEM leaf certificate and RSA private key of
// a bot registered with a certificate.
func parseTeamsCertificate(certPEM, keyPEM string) (*x509.Certificate, *rsa.PrivateKey, error) {
	var cert *x509.Certificate
	rest := []byte(certPEM)
	for cert == nil {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, nil, errors.New("no PEM certificate")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, nil, errors.New("certificate is not valid X.509")
		}
		cert = c
	}
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, nil, errors.New("no PEM private key")
	}
	var key any
	var err error
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	default:
		return nil, nil, errors.New("private key is not PKCS#1 or PKCS#8")
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, nil, errors.New("private key is not a valid RSA key")
	}
	return cert, rsaKey, nil
}

// teamsNormalize completes the normalized message the way the native Teams
// provider shaped it: the conversation is the channel, a channel's team is
// the workspace, the bot's @mention markup is not part of the text, and a
// reply to a message is a thread. Everything comes from the verified payload
// uma recorded with the message.
func teamsNormalize(m *model.Message, msg *msgtypes.NormalizedMessage) {
	var payload struct {
		Conversation     string `json:"conversation"`
		ActivityID       string `json:"activity_id"`
		ConversationType string `json:"conversation_type"`
		Mentioned        bool   `json:"mentioned"`
		ReplyToID        string `json:"reply_to_id"`
		TeamID           string `json:"team_id"`
		TeamsChannelID   string `json:"teams_channel_id"`
		TenantID         string `json:"tenant_id"`
	}
	for _, ext := range m.Metadata {
		if ext.Name == teams.PayloadSchema && json.Unmarshal(ext.Data, &payload) == nil {
			break
		}
	}
	if payload.ActivityID != "" {
		msg.ID = payload.ActivityID
	}
	if payload.Conversation != "" {
		msg.Channel = msgtypes.Channel{
			ID: payload.Conversation, Name: payload.Conversation, Type: msgtypes.ChannelTypeGroup,
			PlatformID: payload.Conversation,
		}
		if payload.TeamsChannelID != "" {
			msg.Channel.PlatformID = payload.TeamsChannelID
		}
		if payload.ConversationType == "personal" {
			msg.Channel.Type = msgtypes.ChannelTypeDirect
		}
	}
	msg.WorkspaceID = payload.TeamID
	msg.Text = stripTeamsMentions(msg.Text)
	if payload.ReplyToID != "" {
		msg.Thread = &msgtypes.Thread{ID: payload.ReplyToID, Type: msgtypes.ThreadTypeReply}
	}
	msg.PlatformMetadata["teams_conversation_id"] = payload.Conversation
	msg.PlatformMetadata["teams_activity_id"] = payload.ActivityID
	msg.PlatformMetadata["teams_tenant_id"] = payload.TenantID
	msg.PlatformMetadata["teams_bot_mentioned"] = payload.Mentioned
}

// stripTeamsMentions removes every <at>...</at> mention span and collapses
// the whitespace left behind.
func stripTeamsMentions(text string) string {
	const openTag, closeTag = "<at>", "</at>"
	for {
		start := strings.Index(text, openTag)
		if start < 0 {
			break
		}
		end := strings.Index(text[start:], closeTag)
		if end < 0 {
			break
		}
		text = text[:start] + text[start+end+len(closeTag):]
	}
	return strings.Join(strings.Fields(text), " ")
}

// sameSigning compares what two token sources sign with, in constant time.
func sameSigning(a, b [4]string) bool {
	same := true
	for i := range a {
		same = constantTimeEqual(a[i], b[i]) && same
	}
	return same
}
