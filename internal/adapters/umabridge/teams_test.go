package umabridge

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

const (
	teamsAppID    = "11111111-2222-3333-4444-555555555555"
	teamsTenant   = "66666666-7777-8888-9999-000000000000"
	teamsSecret   = "client-secret-value" // #nosec G101 -- fixture value
	teamsKid      = "kid-1"
	teamsConnTok  = "connector-token" // #nosec G101 -- fixture value
	teamsChannel  = "19:abc123@thread.tacv2"
	teamsUser     = "29:user-1"
	teamsRootPost = "1700000000001"
)

// fakeTeamsCloud stands in for everything the Teams adapter reaches: the Bot
// Framework OpenID metadata and keys, the Entra token endpoint, and the Bot
// Connector. It is not a recording: the shapes follow Microsoft's published
// documents, as the adapter's own suite does.
type fakeTeamsCloud struct {
	srv *httptest.Server
	key *rsa.PrivateKey
	// other signs tokens the metadata does not publish.
	other *rsa.PrivateKey
	// endorsed lists the channels the published key is endorsed for.
	endorsed []string

	mu    sync.Mutex
	mints []formValues
	posts []teamsPost
}

type formValues = map[string]string

type teamsPost struct {
	Path string
	Auth string
	Body map[string]any
}

func newFakeTeamsCloud(t *testing.T) *fakeTeamsCloud {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f := &fakeTeamsCloud{key: key, other: other, endorsed: []string{"msteams"}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTeamsCloud) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v1/.well-known/openidconfiguration":
		_, _ = fmt.Fprintf(w, `{"jwks_uri":%q}`, f.srv.URL+"/v1/.well-known/keys")
	case r.URL.Path == "/v1/.well-known/keys":
		pub := f.key.PublicKey
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": teamsKid,
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()), "e": e, "endorsements": f.endorsed,
		}}})
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
		form := map[string]string{"path": r.URL.Path}
		for _, kv := range strings.Split(string(raw), "&") {
			k, v, _ := strings.Cut(kv, "=")
			form[k] = v
		}
		f.mu.Lock()
		f.mints = append(f.mints, form)
		f.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"token_type":"Bearer","expires_in":3600,"access_token":%q}`, teamsConnTok)
	case strings.HasPrefix(r.URL.Path, "/teams/v3/conversations/"):
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.posts = append(f.posts, teamsPost{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
		n := len(f.posts)
		f.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":"%d"}`, 1700000100000+n)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeTeamsCloud) sent() []teamsPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]teamsPost(nil), f.posts...)
}

func (f *fakeTeamsCloud) minted() []formValues {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]formValues(nil), f.mints...)
}

func (f *fakeTeamsCloud) serviceURL() string { return f.srv.URL + "/teams/" }

// token signs a Bot Connector token for the bot, as the Bot Framework does.
func (f *fakeTeamsCloud) token(t *testing.T, mutate func(*jwt.RegisteredClaims, jwt.MapClaims), key *rsa.PrivateKey) string {
	t.Helper()
	now := time.Now()
	reg := jwt.RegisteredClaims{
		Issuer: "https://api.botframework.com", Audience: jwt.ClaimStrings{teamsAppID},
		IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now.Add(-time.Minute)),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	}
	claims := jwt.MapClaims{"serviceurl": f.serviceURL()}
	if mutate != nil {
		mutate(&reg, claims)
	}
	claims["iss"], claims["aud"], claims["iat"], claims["nbf"], claims["exp"] = reg.Issuer, reg.Audience, reg.IssuedAt, reg.NotBefore, reg.ExpiresAt
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = teamsKid
	signed, err := tok.SignedString(key)
	require.NoError(t, err)
	return signed
}

func teamsService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "teams-uma", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvTeamsAppID:       teamsAppID,
			core.EnvTeamsAppPassword: "secret:TEAMS_SECRET",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:    core.UmaAdapterTeams,
			core.OptionTeamsTenantID: teamsTenant,
			"default_action":         "triage",
			"receive":                "webhook",
			"reply":                  "text",
			"allowed_numbers":        teamsUser,
		},
	}
}

// teamsHarness wires a bridge for a Teams service to the stand-in cloud.
func teamsHarness(t *testing.T, cloud *fakeTeamsCloud, svc *core.ServiceConfig, store core.SecretLookup) *harness {
	t.Helper()
	svc.Options[core.OptionTeamsServiceURL] = cloud.serviceURL()
	return newHarnessWith(t, svc, replyWith("hello from aps"), func(c *Config) {
		c.Store = store
		c.HTTP = cloud.srv.Client()
		c.Options = Options{TeamsAuthority: cloud.srv.URL, TeamsMetadataURL: cloud.srv.URL + "/v1/.well-known/openidconfiguration"}
	})
}

func secretStore() core.SecretLookup {
	return func(name string) (string, bool) {
		if name == "TEAMS_SECRET" {
			return teamsSecret, true
		}
		return "", false
	}
}

// teamsActivity is a message activity as Teams sends it to a bot.
func teamsActivity(cloud *fakeTeamsCloud, mutate func(map[string]any)) []byte {
	act := map[string]any{
		"type": "message", "id": teamsRootPost, "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"serviceUrl": cloud.serviceURL(), "channelId": "msteams",
		"from":         map[string]any{"id": teamsUser, "name": "Peer", "aadObjectId": "aad-1"},
		"recipient":    map[string]any{"id": "28:" + teamsAppID, "name": "aps"},
		"conversation": map[string]any{"id": teamsChannel + ";messageid=" + teamsRootPost, "conversationType": "channel", "isGroup": true, "tenantId": teamsTenant},
		"text":         "<at>aps</at> what is on today",
		"entities":     []map[string]any{{"type": "mention", "mentioned": map[string]any{"id": "28:" + teamsAppID, "name": "aps"}, "text": "<at>aps</at>"}},
		"channelData": map[string]any{
			"tenant": map[string]any{"id": teamsTenant}, "team": map[string]any{"id": "19:team@thread.tacv2"},
			"channel": map[string]any{"id": teamsChannel},
		},
	}
	if mutate != nil {
		mutate(act)
	}
	raw, _ := json.Marshal(act)
	return raw
}

func (h *harness) postTeams(t *testing.T, raw []byte, authorization string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.hook.URL, strings.NewReader(string(raw)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestTeamsChannelMessageRunsActionAndRepliesThroughTheConnector(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), secretStore())

	raw := teamsActivity(cloud, nil)
	assert.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))

	waitFor(t, "connector post", func() bool { return len(cloud.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "teams", msg.Platform)
	assert.Equal(t, teamsRootPost, msg.ID, "aps ids a Teams message by its activity id")
	assert.Equal(t, teamsUser, msg.Sender.ID)
	assert.Equal(t, teamsChannel+";messageid="+teamsRootPost, msg.Channel.ID, "the conversation is the channel, as natively")
	assert.Equal(t, "what is on today", msg.Text, "the bot's @mention markup is not text")
	assert.Equal(t, "19:team@thread.tacv2", msg.WorkspaceID)
	assert.Equal(t, true, msg.PlatformMetadata["teams_bot_mentioned"])
	assert.Equal(t, teamsTenant, msg.PlatformMetadata["teams_tenant_id"])

	post := cloud.sent()[0]
	assert.Equal(t, "Bearer "+teamsConnTok, post.Auth)
	assert.True(t, strings.HasPrefix(post.Path, "/teams/v3/conversations/"+teamsChannel), "reply goes to the conversation it came from: %s", post.Path)
	assert.Equal(t, "hello from aps", post.Body["text"])
	assert.Equal(t, teamsRootPost, post.Body["replyToId"])

	mints := cloud.minted()
	require.Len(t, mints, 1)
	assert.Equal(t, "/"+teamsTenant+"/oauth2/v2.0/token", mints[0]["path"], "a single-tenant bot mints from its tenant")
	assert.Equal(t, teamsAppID, mints[0]["client_id"])
	assert.Equal(t, teamsSecret, mints[0]["client_secret"])
}

func TestTeamsPersonalChatIsDirectAndRepliesInTheChat(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), secretStore())

	raw := teamsActivity(cloud, func(a map[string]any) {
		a["conversation"] = map[string]any{"id": "a:1personal", "conversationType": "personal", "tenantId": teamsTenant}
		a["text"] = "hi"
		delete(a, "entities")
		delete(a, "channelData")
		a["channelData"] = map[string]any{"tenant": map[string]any{"id": teamsTenant}}
	})
	assert.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))

	waitFor(t, "connector post", func() bool { return len(cloud.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "direct", msg.Channel.Type)
	assert.Equal(t, "a:1personal", msg.Channel.ID)
	assert.True(t, strings.HasPrefix(cloud.sent()[0].Path, "/teams/v3/conversations/a:1personal"), cloud.sent()[0].Path)
}

// uma checks the Bot Framework token before anything is recorded; mounting it
// in aps must not weaken that. Each request below reaches the webhook as Teams
// would send it, except for one defect, and none may run the action.
func TestTeamsWebhookRefusesRequestsWithoutAValidBotFrameworkToken(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), secretStore())
	raw := teamsActivity(cloud, nil)

	bad := func(mutate func(*jwt.RegisteredClaims, jwt.MapClaims)) string {
		return "Bearer " + cloud.token(t, mutate, cloud.key)
	}
	cases := []struct {
		name string
		auth string
		want int
	}{
		{"no authorization header", "", http.StatusUnauthorized},
		{"not a bearer token", "Basic abc", http.StatusUnauthorized},
		{"garbage token", "Bearer not.a.jwt", http.StatusUnauthorized},
		{"signed by a key the Bot Framework does not publish", "Bearer " + cloud.token(t, nil, cloud.other), http.StatusUnauthorized},
		{"audience is another bot", bad(func(r *jwt.RegisteredClaims, _ jwt.MapClaims) {
			r.Audience = jwt.ClaimStrings{"99999999-2222-3333-4444-555555555555"}
		}), http.StatusUnauthorized},
		{"issuer is not the Bot Framework", bad(func(r *jwt.RegisteredClaims, _ jwt.MapClaims) { r.Issuer = "https://evil.example.com" }), http.StatusUnauthorized},
		{"expired", bad(func(r *jwt.RegisteredClaims, _ jwt.MapClaims) {
			r.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Hour))
		}), http.StatusUnauthorized},
		{"serviceurl claim names another connector", bad(func(_ *jwt.RegisteredClaims, c jwt.MapClaims) {
			c["serviceurl"] = "https://smba.elsewhere.example/teams/"
		}), http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, h.postTeams(t, raw, tc.auth))
		})
	}

	// A valid signature by a key not endorsed for msteams is refused as well.
	cloud.endorsed = []string{"skype"}
	// The key set is cached by the adapter, so a second bridge reads it anew.
	h2 := teamsHarness(t, cloud, teamsService(), secretStore())
	assert.Equal(t, http.StatusForbidden, h2.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))

	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, h.exec.calls(), "an unauthenticated activity never reaches the action")
	assert.Empty(t, h2.exec.calls())
	assert.Empty(t, cloud.sent())

	// The same request with a valid token is accepted, so the refusals above
	// were the token's doing.
	assert.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
}

func TestTeamsActivityOfAnotherTenantIsAcknowledgedAndDropped(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), secretStore())

	raw := teamsActivity(cloud, func(a map[string]any) {
		a["conversation"].(map[string]any)["tenantId"] = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
		a["channelData"].(map[string]any)["tenant"] = map[string]any{"id": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}
	})
	assert.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, h.exec.calls())
}

func TestTeamsSenderOutsideTheAllowlistNeverRunsTheAction(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	svc := teamsService()
	svc.Options["allowed_numbers"] = "29:somebody-else"
	h := teamsHarness(t, cloud, svc, secretStore())

	assert.Equal(t, http.StatusOK, h.postTeams(t, teamsActivity(cloud, nil), "Bearer "+cloud.token(t, nil, cloud.key)))
	waitFor(t, "refusal", func() bool { return len(h.outcomes()) == 1 })
	assert.Empty(t, h.exec.calls())
	assert.Empty(t, cloud.sent())
}

func TestTeamsRotatedSecretIsUsedForTheNextMint(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	var mu sync.Mutex
	secret := "first-secret" // #nosec G101 -- fixture value
	store := func(name string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		return secret, name == "TEAMS_SECRET"
	}
	h := teamsHarness(t, cloud, teamsService(), store)
	auth := "Bearer " + cloud.token(t, nil, cloud.key)

	assert.Equal(t, http.StatusOK, h.postTeams(t, teamsActivity(cloud, nil), auth))
	waitFor(t, "first reply", func() bool { return len(cloud.sent()) == 1 })
	mu.Lock()
	secret = "second-secret" // #nosec G101 -- fixture value
	mu.Unlock()
	assert.Equal(t, http.StatusOK, h.postTeams(t, teamsActivity(cloud, func(a map[string]any) { a["id"] = "1700000000002" }), auth))
	waitFor(t, "second reply", func() bool { return len(cloud.sent()) == 2 })

	mints := cloud.minted()
	require.GreaterOrEqual(t, len(mints), 2)
	assert.Equal(t, "first-secret", mints[0]["client_secret"])
	assert.Equal(t, "second-secret", mints[len(mints)-1]["client_secret"])
}

func TestTeamsCertificateCredentialMintsWithASignedAssertion(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "aps-teams-test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))

	svc := teamsService()
	delete(svc.Env, core.EnvTeamsAppPassword)
	svc.Env[core.EnvTeamsCertificate] = "secret:TEAMS_CERT"
	svc.Env[core.EnvTeamsPrivateKey] = "secret:TEAMS_KEY"
	require.True(t, core.ValidateServiceConfig(withServiceURL(svc, cloud)).Valid)
	h := teamsHarness(t, cloud, svc, func(name string) (string, bool) {
		return map[string]string{"TEAMS_CERT": certPEM, "TEAMS_KEY": keyPEM}[name], name == "TEAMS_CERT" || name == "TEAMS_KEY"
	})

	assert.Equal(t, http.StatusOK, h.postTeams(t, teamsActivity(cloud, nil), "Bearer "+cloud.token(t, nil, cloud.key)))
	waitFor(t, "connector post", func() bool { return len(cloud.sent()) == 1 })
	assert.Equal(t, "Bearer "+teamsConnTok, cloud.sent()[0].Auth)

	mints := cloud.minted()
	require.Len(t, mints, 1)
	assert.NotContains(t, mints[0], "client_secret")
	assert.Equal(t, "urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer", mints[0]["client_assertion_type"])
	var claims jwt.RegisteredClaims
	_, err = jwt.ParseWithClaims(mints[0]["client_assertion"], &claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
		jwt.WithValidMethods([]string{"PS256"}))
	require.NoError(t, err, "the assertion is signed by the registered certificate's key")
	assert.Equal(t, teamsAppID, claims.Issuer)
	assert.Equal(t, teamsAppID, claims.Subject)
}

func withServiceURL(svc *core.ServiceConfig, cloud *fakeTeamsCloud) *core.ServiceConfig {
	svc.Options[core.OptionTeamsServiceURL] = cloud.serviceURL()
	return svc
}

func TestTeamsWithoutCredentialsRefusesToReplyAndNeverLeaksABinding(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), func(string) (string, bool) { return "", false })

	assert.Equal(t, http.StatusOK, h.postTeams(t, teamsActivity(cloud, nil), "Bearer "+cloud.token(t, nil, cloud.key)))
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	time.Sleep(300 * time.Millisecond)
	assert.Empty(t, cloud.sent(), "no connector call without a minted token")
	assert.Empty(t, cloud.minted())
}

// uma reports an attachment of a Teams message by type and name only; it never
// fetches the file. The retired Teams provider listed the attachment's contentUrl,
// so this is a known difference, pinned here so it is not mistaken for parity.
func TestTeamsAttachmentOnlyMessageCarriesNoAttachmentURL(t *testing.T) {
	cloud := newFakeTeamsCloud(t)
	h := teamsHarness(t, cloud, teamsService(), secretStore())

	raw := teamsActivity(cloud, func(a map[string]any) {
		a["text"] = ""
		a["attachments"] = []map[string]any{{"contentType": "application/pdf", "contentUrl": "https://files.example.com/a.pdf", "name": "a.pdf"}}
	})
	assert.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Empty(t, msg.Text)
	assert.Empty(t, msg.Attachments)
}
