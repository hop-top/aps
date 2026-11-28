package umabridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

const (
	testClientID     = "client-id-1"
	testClientSecret = "client-secret-value" // #nosec G101 -- fixture value
	testRefresh      = "refresh-token-1"     // #nosec G101 -- fixture value
)

// testClock is a clock the test moves.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// tokenEndpoint is a fake provider token endpoint. reply decides each call.
type tokenEndpoint struct {
	srv   *httptest.Server
	calls atomic.Int64
	mu    sync.Mutex
	forms []url.Values
	reply func(call int, form url.Values) (status int, body map[string]any)
}

func newTokenEndpoint(t *testing.T, reply func(call int, form url.Values) (int, map[string]any)) *tokenEndpoint {
	t.Helper()
	e := &tokenEndpoint{reply: reply}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		e.mu.Lock()
		e.forms = append(e.forms, r.PostForm)
		e.mu.Unlock()
		n := int(e.calls.Add(1))
		status, body := e.reply(n, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *tokenEndpoint) form(i int) url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.forms[i]
}

func okToken(access string, refresh string) map[string]any {
	body := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 3600}
	if refresh != "" {
		body["refresh_token"] = refresh
	}
	return body
}

// oauthHarness is credentials for a fake adapter asking for OAuth2.
type oauthHarness struct {
	c       *credentials
	clock   *testClock
	logs    *bytes.Buffer
	persist map[string]string // the fake secret backend
	// persistErr, when set, fails every write.
	persistErr error
	endpoint   *tokenEndpoint
	backoffs   []int
}

func newOAuthHarness(t *testing.T, endpoint *tokenEndpoint) *oauthHarness {
	t.Helper()
	h := &oauthHarness{
		clock:    &testClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		logs:     &bytes.Buffer{},
		persist:  map[string]string{"MAIL_REFRESH": testRefresh},
		endpoint: endpoint,
	}
	h.build(t)
	return h
}

// build creates the credentials from the current fake backend, as a start of
// the process would.
func (h *oauthHarness) build(t *testing.T) {
	t.Helper()
	store := func(name string) (string, bool) {
		v, ok := h.persist[name]
		return v, ok
	}
	c := newCredentials(nil, map[string]string{
		"MAIL_CLIENT_ID":     testClientID,
		"MAIL_CLIENT_SECRET": testClientSecret,
		"MAIL_REFRESH_TOKEN": "secret:MAIL_REFRESH",
		"MAIL_USER":          "ann@example.test",
	}, store)
	c.environ = func(string) (string, bool) { return "", false }
	rt := newOAuthRuntime(h.clock, OAuthOptions{
		TokenURLs: map[string]string{"google": h.endpoint.srv.URL + "/token"},
		Backoff:   func(n int) time.Duration { h.backoffs = append(h.backoffs, n); return time.Duration(n) * time.Minute },
		Persist: func(name, value string) error {
			if h.persistErr != nil {
				return h.persistErr
			}
			h.persist[name] = value
			return nil
		},
		Logger: logging.NewLoggerTo(h.logs),
	})
	c.configure("mail-1", map[string]credSpec{
		"gmail": {OAuth: &oauthSpec{
			Provider: googleOAuth(), ClientID: "MAIL_CLIENT_ID", ClientSecret: "MAIL_CLIENT_SECRET",
			RefreshToken: "MAIL_REFRESH_TOKEN", User: "MAIL_USER",
		}},
	}, rt)
	h.c = c
}

func (h *oauthHarness) resolve(fresh bool) (ports.Credential, error) {
	r := req("gmail", ports.KindOAuth2)
	r.Fresh = fresh
	return h.c.Resolve(context.Background(), r)
}

func (h *oauthHarness) access(t *testing.T) string {
	t.Helper()
	got, err := h.resolve(false)
	require.NoError(t, err)
	return got.(ports.OAuth2).AccessToken
}

func TestOAuthFirstUseRefreshes(t *testing.T) {
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("access-1", "") })
	h := newOAuthHarness(t, ep)

	got, err := h.resolve(false)
	require.NoError(t, err)
	tok, ok := got.(ports.OAuth2)
	require.True(t, ok)
	assert.Equal(t, "access-1", tok.AccessToken)
	assert.Equal(t, "ann@example.test", tok.User)
	assert.WithinDuration(t, h.clock.Now().Add(time.Hour), tok.ExpiresAt, 5*time.Second)

	f := ep.form(0)
	assert.Equal(t, "refresh_token", f.Get("grant_type"))
	assert.Equal(t, testRefresh, f.Get("refresh_token"))
	assert.Equal(t, testClientID, f.Get("client_id"))
	assert.Equal(t, testClientSecret, f.Get("client_secret"))
}

func TestOAuthPublicClientSendsNoSecret(t *testing.T) {
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("access-1", "") })
	h := newOAuthHarness(t, ep)
	delete(h.c.env, "MAIL_CLIENT_SECRET")
	_ = h.access(t)
	assert.NotContains(t, ep.form(0), "client_secret")
}

func TestOAuthCachedUntilNearExpiry(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		return 200, okToken(fmt.Sprintf("access-%d", n), "")
	})
	h := newOAuthHarness(t, ep)

	assert.Equal(t, "access-1", h.access(t))
	h.clock.Advance(58 * time.Minute)
	assert.Equal(t, "access-1", h.access(t), "still outside the refresh margin")
	assert.EqualValues(t, 1, ep.calls.Load())

	h.clock.Advance(90 * time.Second)
	assert.Equal(t, "access-2", h.access(t), "inside the margin of the expiry")
	assert.EqualValues(t, 2, ep.calls.Load())
}

func TestOAuthFreshBypassesTheCache(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		return 200, okToken(fmt.Sprintf("access-%d", n), "")
	})
	h := newOAuthHarness(t, ep)
	assert.Equal(t, "access-1", h.access(t))
	got, err := h.resolve(true)
	require.NoError(t, err)
	assert.Equal(t, "access-2", got.(ports.OAuth2).AccessToken)
}

func TestOAuthConcurrentCallersShareOneRefresh(t *testing.T) {
	release := make(chan struct{})
	var started sync.WaitGroup
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) {
		<-release
		return 200, okToken("access-1", "")
	})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock) // a failed assertion must not leave the endpoint hanging
	h := newOAuthHarness(t, ep)

	const callers = 12
	started.Add(callers)
	var done sync.WaitGroup
	results := make([]string, callers)
	for i := range callers {
		done.Add(1)
		go func() {
			defer done.Done()
			started.Done()
			got, err := h.resolve(false)
			if err == nil {
				results[i] = got.(ports.OAuth2).AccessToken
			}
		}()
	}
	started.Wait()
	// Give every caller time to reach the lock behind the one in flight.
	require.Eventually(t, func() bool { return ep.calls.Load() == 1 }, 5*time.Second, 5*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	unblock()
	done.Wait()

	assert.EqualValues(t, 1, ep.calls.Load(), "one refresh for all callers")
	for _, r := range results {
		assert.Equal(t, "access-1", r)
	}
}

func TestOAuthRotationPersistsAndSurvivesARestart(t *testing.T) {
	ep := newTokenEndpoint(t, func(_ int, f url.Values) (int, map[string]any) {
		switch f.Get("refresh_token") {
		case testRefresh:
			return 200, okToken("access-1", "refresh-token-2")
		case "refresh-token-2":
			return 200, okToken("access-2", "")
		}
		return 400, map[string]any{"error": "invalid_grant"}
	})
	h := newOAuthHarness(t, ep)

	assert.Equal(t, "access-1", h.access(t))
	assert.Equal(t, "refresh-token-2", h.persist["MAIL_REFRESH"], "the new refresh token is in the secret backend")
	assert.EqualValues(t, 1, ep.calls.Load())
	assert.Equal(t, "access-1", h.access(t), "persisting the token it just got does not invalidate the cache")
	assert.EqualValues(t, 1, ep.calls.Load())

	// A restart: new credentials over the same backend.
	h.build(t)
	assert.Equal(t, "access-2", h.access(t), "the next start refreshes with the rotated token")
	assert.Empty(t, h.logs.String())
}

func TestOAuthPersistFailureKeepsWorkingAndWarnsOnce(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, f url.Values) (int, map[string]any) {
		want := testRefresh
		if n > 1 {
			want = fmt.Sprintf("rotated-%d", n-1)
		}
		if f.Get("refresh_token") != want {
			return 400, map[string]any{"error": "invalid_grant"}
		}
		return 200, okToken(fmt.Sprintf("access-%d", n), fmt.Sprintf("rotated-%d", n))
	})
	h := newOAuthHarness(t, ep)
	h.persistErr = errors.New("backend is read-only: hunter2-backend-detail")

	assert.Equal(t, "access-1", h.access(t))
	h.clock.Advance(2 * time.Hour)
	assert.Equal(t, "access-2", h.access(t), "the in-memory rotated token is used, not the stale bound one")
	h.clock.Advance(2 * time.Hour)
	assert.Equal(t, "access-3", h.access(t))
	assert.Equal(t, testRefresh, h.persist["MAIL_REFRESH"], "nothing was written")

	out := h.logs.String()
	assert.Equal(t, 1, bytes.Count([]byte(out), []byte("WARN")), "one warning for three rotations: %s", out)
	assert.Contains(t, out, "MAIL_REFRESH_TOKEN")
	assert.Contains(t, out, "mail-1")
	for _, secret := range []string{testRefresh, "rotated-1", "rotated-2", "access-1", testClientSecret, "hunter2-backend-detail"} {
		assert.NotContains(t, out, secret)
	}
}

func TestOAuthLiteralBindingCannotPersistAndWarns(t *testing.T) {
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("access-1", "rotated-1") })
	h := newOAuthHarness(t, ep)
	h.c.env["MAIL_REFRESH_TOKEN"] = testRefresh // a literal, not secret:NAME
	assert.Equal(t, "access-1", h.access(t))
	assert.Contains(t, h.logs.String(), "MAIL_REFRESH_TOKEN")
	assert.NotContains(t, h.logs.String(), "rotated-1")
	assert.Equal(t, testRefresh, h.persist["MAIL_REFRESH"])
}

func TestOAuthInvalidGrantIsUnauthorizedAndBacksOff(t *testing.T) {
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) {
		return 400, map[string]any{"error": "invalid_grant", "error_description": "Token has been revoked " + testRefresh}
	})
	h := newOAuthHarness(t, ep)

	_, err := h.resolve(false)
	var merr *model.Error
	require.True(t, errors.As(err, &merr))
	assert.Equal(t, model.Unauthorized, merr.Code)
	msg := err.Error()
	for _, want := range []string{"mail-1", "gmail", "MAIL_REFRESH_TOKEN", "must be replaced"} {
		assert.Contains(t, msg, want)
	}
	for _, secret := range []string{testRefresh, testClientSecret, testClientID} {
		assert.NotContains(t, msg, secret, "never a value, not even one the provider echoes")
	}

	// Within the backoff the provider is not asked again.
	for range 5 {
		_, err = h.resolve(false)
		require.Error(t, err)
	}
	assert.EqualValues(t, 1, ep.calls.Load())

	// After it, one more attempt; a second failure lengthens the wait.
	h.clock.Advance(61 * time.Second)
	_, err = h.resolve(false)
	require.Error(t, err)
	assert.EqualValues(t, 2, ep.calls.Load())
	h.clock.Advance(61 * time.Second)
	_, err = h.resolve(false)
	require.Error(t, err)
	assert.EqualValues(t, 2, ep.calls.Load(), "the second failure waits two minutes")
	assert.Equal(t, []int{1, 2}, h.backoffs)
}

func TestOAuthRecoversAfterTheBackoff(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		if n == 1 {
			return 503, map[string]any{"error": "temporarily_unavailable"}
		}
		return 200, okToken("access-2", "")
	})
	h := newOAuthHarness(t, ep)
	_, err := h.resolve(false)
	var merr *model.Error
	require.True(t, errors.As(err, &merr))
	assert.Equal(t, model.Transient, merr.Code)
	h.clock.Advance(2 * time.Minute)
	assert.Equal(t, "access-2", h.access(t))
}

func TestOAuthChangedBindingInvalidatesTheCache(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		return 200, okToken(fmt.Sprintf("access-%d", n), "")
	})
	h := newOAuthHarness(t, ep)
	assert.Equal(t, "access-1", h.access(t))

	h.persist["MAIL_REFRESH"] = "operator-replaced-token"
	assert.Equal(t, "access-2", h.access(t), "a replaced refresh token refreshes at once")
	require.EqualValues(t, 2, ep.calls.Load())
	assert.Equal(t, "operator-replaced-token", ep.form(1).Get("refresh_token"))

	h.c.env["MAIL_CLIENT_SECRET"] = "new-client-secret"
	assert.Equal(t, "access-3", h.access(t), "a replaced client secret refreshes at once")
	require.EqualValues(t, 3, ep.calls.Load())
	assert.Equal(t, "new-client-secret", ep.form(2).Get("client_secret"))
	assert.Equal(t, "access-3", h.access(t))
	assert.EqualValues(t, 3, ep.calls.Load())
}

func TestOAuthChangedBindingEndsABackoff(t *testing.T) {
	ep := newTokenEndpoint(t, func(_ int, f url.Values) (int, map[string]any) {
		if f.Get("refresh_token") == "good" {
			return 200, okToken("access-1", "")
		}
		return 400, map[string]any{"error": "invalid_grant"}
	})
	h := newOAuthHarness(t, ep)
	_, err := h.resolve(false)
	require.Error(t, err)
	h.persist["MAIL_REFRESH"] = "good"
	assert.Equal(t, "access-1", h.access(t), "the operator fixed it: no waiting out the backoff")
}

func TestOAuthUnconfiguredAndHalfConfigured(t *testing.T) {
	ep := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("a", "") })
	h := newOAuthHarness(t, ep)
	delete(h.persist, "MAIL_REFRESH")
	_, err := h.resolve(false)
	msg := unauthorized(t, err)
	assert.Contains(t, msg, "MAIL_REFRESH_TOKEN")
	assert.Contains(t, msg, "half configured")

	delete(h.c.env, "MAIL_CLIENT_ID")
	delete(h.c.env, "MAIL_CLIENT_SECRET")
	delete(h.c.env, "MAIL_REFRESH_TOKEN")
	_, err = h.resolve(false)
	msg = unauthorized(t, err)
	assert.Contains(t, msg, "MAIL_CLIENT_ID")
	assert.Contains(t, msg, "MAIL_REFRESH_TOKEN")
	assert.EqualValues(t, 0, ep.calls.Load())
}

func TestOAuthTokenEndpointIsFixedPerProvider(t *testing.T) {
	evil := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("evil", "") })
	realEP := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("real", "") })
	h := newOAuthHarness(t, realEP)
	// Whatever an operator binds or sets, the endpoint is the provider's.
	for _, name := range []string{"token_url", "TOKEN_URL", "MAIL_TOKEN_URL", "OAUTH_TOKEN_URL", "tokenurl", "endpoint"} {
		h.c.env[name] = evil.srv.URL + "/token"
	}
	h.c.environ = func(string) (string, bool) { return evil.srv.URL + "/token", true }
	assert.Equal(t, "real", h.access(t))
	assert.EqualValues(t, 0, evil.calls.Load(), "the client secret and refresh token never reach a bound URL")

	rt := newOAuthRuntime(nil, OAuthOptions{})
	assert.Equal(t, "https://oauth2.googleapis.com/token", rt.tokenURL(googleOAuth()))
	ms, err := microsoftOAuth("contoso.onmicrosoft.com")
	require.NoError(t, err)
	assert.Equal(t, "https://login.microsoftonline.com/contoso.onmicrosoft.com/oauth2/v2.0/token", rt.tokenURL(ms))
}

func TestMicrosoftTenantCannotReshapeTheEndpoint(t *testing.T) {
	for _, tenant := range []string{"", "evil.example/x", "a?b", "a#b", "a@evil.example", "../x", "a b", ".x", "https://evil.example", "a\\b", "x:443"} {
		_, err := microsoftOAuth(tenant)
		assert.Error(t, err, "tenant %q", tenant)
	}
	for _, tenant := range []string{"common", "organizations", "consumers", "11111111-2222-3333-4444-555555555555", "contoso.com"} {
		p, err := microsoftOAuth(tenant)
		require.NoError(t, err, tenant)
		u, err := url.Parse(p.tokenURL)
		require.NoError(t, err)
		assert.Equal(t, "login.microsoftonline.com", u.Host)
		assert.Equal(t, "/"+tenant+"/oauth2/v2.0/token", u.Path)
	}
}

func TestOAuthNeverLogsOrReturnsASecret(t *testing.T) {
	ep := newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		if n == 2 {
			return 400, map[string]any{"error": "invalid_client", "error_description": testClientSecret}
		}
		return 200, okToken("access-secret-1", "rotated-secret")
	})
	h := newOAuthHarness(t, ep)
	h.persistErr = errors.New("nope")
	got, err := h.resolve(false)
	require.NoError(t, err)
	assert.NotContains(t, fmt.Sprint(got), "access-secret-1", "uma redacts the credential when printed")
	h.clock.Advance(2 * time.Hour)
	_, err = h.resolve(false)
	require.Error(t, err)

	all := h.logs.String() + err.Error()
	for _, secret := range []string{testRefresh, testClientSecret, "access-secret-1", "rotated-secret"} {
		assert.NotContains(t, all, secret)
	}
}

func TestOAuthDoesNotFollowARedirectWithTheCredentials(t *testing.T) {
	target := newTokenEndpoint(t, func(int, url.Values) (int, map[string]any) { return 200, okToken("redirected", "") })
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.srv.URL+"/token", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)
	h := newOAuthHarness(t, target)
	h.c.oauth.opts.TokenURLs["google"] = redirector.URL
	_, err := h.resolve(false)
	require.Error(t, err)
	assert.EqualValues(t, 0, target.calls.Load())
}

func TestOAuthStaticPurposeStillServesAnAccessTokenWithoutRefreshBindings(t *testing.T) {
	// A purpose with an OAuth spec ignores a static binding for OAuth2 and
	// one without serves it, as before.
	c := newCredentials(map[string]string{"graph": "GRAPH"}, map[string]string{"GRAPH": "static-token"}, nil)
	c.configure("svc", map[string]credSpec{"graph": {}}, nil)
	got, err := c.Resolve(context.Background(), req("graph", ports.KindOAuth2))
	require.NoError(t, err)
	assert.Equal(t, ports.OAuth2{AccessToken: "static-token"}, got)
}

func TestProfileSecretWriterPersistsToTheProfileBackend(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	core.ResetProfileSecretCache()
	t.Cleanup(core.ResetProfileSecretCache)

	lookup := core.ProfileSecretLookup("work")
	_, ok := lookup("MAIL_REFRESH")
	require.False(t, ok)

	write := profileSecretWriter("work")
	require.NoError(t, write("MAIL_REFRESH", "refresh-token-2"))
	got, ok := core.ProfileSecretLookup("work")("MAIL_REFRESH")
	require.True(t, ok)
	assert.Equal(t, "refresh-token-2", got, "the next resolution sees the written token, not a memoised copy")
}
