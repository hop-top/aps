package umabridge

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

// OAuth2 with a refresh token, for the adapters whose host acquires and
// refreshes tokens. The operator supplies a client id, optionally a client
// secret, and a refresh token through bindings; how to obtain a refresh token
// is the provider's own documentation (Google Identity and Microsoft identity
// platform OAuth 2.0 refresh-token flows). The bridge only exchanges it.
//
// The token endpoint is part of the provider, chosen by the catalogue entry,
// and never read from an option or a binding: an operator-controlled URL
// would send the client secret and the refresh token wherever it points.

const (
	// oauthRefreshMargin is how long before expiry an access token is
	// renewed.
	oauthRefreshMargin = time.Minute
	// oauthDefaultLifetime applies when the provider names no lifetime.
	oauthDefaultLifetime = 5 * time.Minute
	oauthHTTPTimeout     = 30 * time.Second
)

// oauthProvider is one identity provider's fixed token endpoint.
type oauthProvider struct {
	name     string
	tokenURL string
}

// googleOAuth is Google's token endpoint.
func googleOAuth() oauthProvider {
	return oauthProvider{name: "google", tokenURL: "https://oauth2.googleapis.com/token"} // #nosec G101 -- public endpoint
}

var microsoftTenant = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// microsoftOAuth is the Microsoft identity platform's token endpoint of a
// tenant: a tenant id, a verified domain, or common, organizations,
// consumers. Anything that could change the URL's shape is refused.
func microsoftOAuth(tenant string) (oauthProvider, error) {
	if !microsoftTenant.MatchString(tenant) {
		return oauthProvider{}, errors.New("microsoft tenant must be a tenant id or domain name")
	}
	return oauthProvider{
		name:     "microsoft",
		tokenURL: "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/token",
	}, nil
}

// oauthSpec names the bindings of one OAuth2 refresh-token credential.
// ClientSecret and User are optional: a public client has no secret, and the
// user is only needed by adapters that present it with the token.
type oauthSpec struct {
	Provider                                   oauthProvider
	ClientID, ClientSecret, RefreshToken, User string
}

// OAuthOptions are host-side settings of the OAuth2 refresh. Like Options,
// they are test seams a service cannot set.
type OAuthOptions struct {
	// TokenURLs replaces a provider's token endpoint, by provider name.
	TokenURLs map[string]string
	// Backoff is how long a failed refresh is not retried, given the number
	// of failures in a row; nil is 5 seconds doubling up to 5 minutes.
	Backoff func(failures int) time.Duration
	// Persist writes a rotated refresh token under its secret name; nil
	// writes to the service's profile secret backend.
	Persist func(name, value string) error
	// Logger receives the warnings; nil is the global logger.
	Logger *logging.Logger
}

func defaultBackoff(failures int) time.Duration {
	d := 5 * time.Second
	for i := 1; i < failures && d < 5*time.Minute; i++ {
		d *= 2
	}
	return min(d, 5*time.Minute)
}

// oauthRuntime holds the in-memory OAuth2 state of one service, per refresh
// token binding.
type oauthRuntime struct {
	clock ports.Clock
	opts  OAuthOptions
	http  *http.Client

	mu     sync.Mutex
	states map[string]*oauthState
}

func newOAuthRuntime(clock ports.Clock, opts OAuthOptions) *oauthRuntime {
	if clock == nil {
		clock = ports.SystemClock{}
	}
	if opts.Backoff == nil {
		opts.Backoff = defaultBackoff
	}
	return &oauthRuntime{
		clock: clock,
		opts:  opts,
		// The refresh token and client secret go to the endpoint and
		// nowhere else.
		http: &http.Client{
			Timeout:       oauthHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		states: map[string]*oauthState{},
	}
}

func (rt *oauthRuntime) state(purpose string) *oauthState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	st := rt.states[purpose]
	if st == nil {
		st = &oauthState{}
		rt.states[purpose] = st
	}
	return st
}

func (rt *oauthRuntime) logger() *logging.Logger {
	if rt.opts.Logger != nil {
		return rt.opts.Logger
	}
	return logging.GetLogger()
}

func (rt *oauthRuntime) tokenURL(p oauthProvider) string {
	if u := rt.opts.TokenURLs[p.name]; u != "" {
		return u
	}
	return p.tokenURL
}

// oauthState is one purpose's token cache. mu is held across a refresh, so
// concurrent callers share one.
type oauthState struct {
	mu  sync.Mutex
	gen atomic.Uint64 // counts refreshes that issued a token

	clientID     string // client id as last resolved
	clientSecret string // client secret as last resolved
	boundRefresh string // refresh token binding as last resolved
	refresh      string // refresh token in use: boundRefresh, or its rotation

	access  string
	expiry  time.Time
	failed  int
	retryAt time.Time
	lastErr error
	warned  bool
}

func (st *oauthState) reset(in tokenInputs) {
	st.clientID, st.clientSecret = in.clientID, in.clientSecret
	st.boundRefresh, st.refresh = in.refresh, in.refresh
	st.access, st.expiry = "", time.Time{}
	st.failed, st.retryAt, st.lastErr = 0, time.Time{}, nil
	st.warned = false
}

// oauthCredential serves KindOAuth2 from the refresh token bindings; nil with
// the binding names when none of them is set.
func (c *credentials) oauthCredential(ctx context.Context, req ports.CredentialRequest, spec *oauthSpec) (ports.Credential, []string, error) {
	if c.oauth == nil {
		return nil, nil, model.NewError(model.Unsupported, c.where(req.Purpose)+": OAuth2 refresh is not configured")
	}
	clientID, hasID := c.value(spec.ClientID)
	refresh, hasRefresh := c.value(spec.RefreshToken)
	var clientSecret string
	hasSecret := false
	if spec.ClientSecret != "" {
		clientSecret, hasSecret = c.value(spec.ClientSecret)
	}
	switch {
	case !hasID && !hasRefresh && !hasSecret:
		return nil, []string{spec.ClientID, spec.RefreshToken}, nil
	case !hasID:
		return nil, nil, c.incomplete(req.Purpose, "OAuth2", spec.ClientID)
	case !hasRefresh:
		return nil, nil, c.incomplete(req.Purpose, "OAuth2", spec.RefreshToken)
	}
	var user string
	if spec.User != "" {
		user, _ = c.value(spec.User)
	}

	tok, expiry, err := c.oauth.token(ctx, c, req, spec, tokenInputs{
		clientID: clientID, clientSecret: clientSecret, refresh: refresh,
	})
	if err != nil {
		return nil, nil, err
	}
	return ports.OAuth2{User: user, AccessToken: tok, ExpiresAt: expiry}, nil, nil
}

type tokenInputs struct {
	clientID, clientSecret, refresh string
}

// token returns a usable access token, refreshing it when the cache is empty,
// near expiry or invalidated, one refresh at a time.
func (rt *oauthRuntime) token(ctx context.Context, c *credentials, req ports.CredentialRequest, spec *oauthSpec, in tokenInputs) (string, time.Time, error) {
	// Purposes that share a refresh token binding (IMAP retrieval and SMTP
	// submission of one account) share its state: one token, refreshed once.
	st := rt.state(spec.RefreshToken)
	seen := st.gen.Load()
	st.mu.Lock()
	defer st.mu.Unlock()

	now := rt.clock.Now()
	if !st.sameClient(in) {
		// A changed client or refresh token binding: what was cached, and any
		// backoff earned by the old one, no longer applies.
		st.reset(in)
	}
	// A caller that saw its token rejected wants a new one, unless a refresh
	// finished while it waited for the lock.
	reuse := !req.Fresh || st.gen.Load() != seen
	if reuse && st.access != "" && now.Before(st.expiry.Add(-oauthRefreshMargin)) {
		return st.access, st.expiry, nil
	}
	if now.Before(st.retryAt) {
		return "", time.Time{}, st.lastErr
	}

	tok, err := rt.exchange(ctx, spec.Provider, in.clientID, in.clientSecret, st.refresh)
	if err != nil {
		if ctx.Err() != nil {
			// The caller gave up; the provider did not refuse anything.
			return "", time.Time{}, model.NewError(model.Transient, c.where(req.Purpose)+": OAuth2 refresh was cancelled")
		}
		merr := c.refreshError(req.Purpose, spec, err)
		st.failed++
		st.retryAt = now.Add(rt.opts.Backoff(st.failed))
		st.lastErr = merr
		return "", time.Time{}, merr
	}

	st.failed, st.retryAt, st.lastErr = 0, time.Time{}, nil
	st.access = tok.AccessToken
	if tok.Expiry.IsZero() {
		st.expiry = now.Add(oauthDefaultLifetime)
	} else {
		st.expiry = now.Add(time.Until(tok.Expiry))
	}
	st.gen.Add(1)
	if tok.RefreshToken != "" && tok.RefreshToken != st.refresh {
		st.refresh = tok.RefreshToken
		rt.rotated(c, req.Purpose, spec, st)
	}
	return st.access, st.expiry, nil
}

// rotated keeps a refresh token the provider replaced: in memory always, in
// the profile's secret backend when the binding names a secret there. A token
// that cannot be stored is a warning, never a failure: the new one works now.
func (rt *oauthRuntime) rotated(c *credentials, purpose string, spec *oauthSpec, st *oauthState) {
	name, isRef := core.SplitSecretRef(c.env[spec.RefreshToken])
	if !isRef {
		rt.warnPersist(c, purpose, spec, st, "the binding is not a secret reference")
		return
	}
	if rt.opts.Persist == nil {
		rt.warnPersist(c, purpose, spec, st, "no secret backend to write to")
		return
	}
	if err := rt.opts.Persist(name, st.refresh); err != nil {
		rt.warnPersist(c, purpose, spec, st, "the secret backend refused the write")
		return
	}
	// The binding now resolves to the new token: that is not a change.
	st.boundRefresh = st.refresh
	st.warned = false
}

func (rt *oauthRuntime) warnPersist(c *credentials, purpose string, spec *oauthSpec, st *oauthState, why string) {
	if st.warned {
		return
	}
	st.warned = true
	rt.logger().Warn("uma bridge: rotated OAuth2 refresh token kept in memory only; it is lost at restart",
		"service", c.service, "purpose", purpose, "binding", spec.RefreshToken, "reason", why)
}

// exchange trades the refresh token for an access token.
func (rt *oauthRuntime) exchange(ctx context.Context, p oauthProvider, clientID, clientSecret, refresh string) (*oauth2.Token, error) {
	cfg := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     oauth2.Endpoint{TokenURL: rt.tokenURL(p), AuthStyle: oauth2.AuthStyleInParams},
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, rt.http)
	tok, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
	if err != nil {
		return nil, fmt.Errorf("token request: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("token response has no access token")
	}
	return tok, nil
}

var oauthErrorCode = regexp.MustCompile(`^[a-z_]{1,40}$`)

// refreshError turns a failed exchange into a model error that names the
// service, the purpose and the binding, never a value and never the
// provider's response text.
func (c *credentials) refreshError(purpose string, spec *oauthSpec, err error) error {
	where := c.where(purpose)
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) {
		return model.NewError(model.Transient, where+": OAuth2 token endpoint is unreachable")
	}
	code := re.ErrorCode
	if !oauthErrorCode.MatchString(code) {
		code = ""
	}
	switch {
	case code == "invalid_grant":
		return model.NewError(model.Unauthorized, where+": OAuth2 refresh was refused (invalid_grant); the refresh token in binding "+
			spec.RefreshToken+" must be replaced")
	case code == "invalid_client" || code == "unauthorized_client":
		return model.NewError(model.Unauthorized, where+": OAuth2 client was refused ("+code+"); check bindings "+
			spec.ClientID+" and "+clientSecretName(spec))
	case re.Response != nil && (re.Response.StatusCode >= 500 || re.Response.StatusCode == http.StatusTooManyRequests):
		return model.NewError(model.Transient, fmt.Sprintf("%s: OAuth2 token endpoint failed (HTTP %d)", where, re.Response.StatusCode))
	}
	if code != "" {
		return model.NewError(model.Unauthorized, where+": OAuth2 refresh was refused ("+code+")")
	}
	return model.NewError(model.Unauthorized, where+": OAuth2 refresh was refused")
}

func clientSecretName(spec *oauthSpec) string {
	if spec.ClientSecret == "" {
		return "(no client secret)"
	}
	return spec.ClientSecret
}

// profileSecretWriter writes a secret to the profile's secret backend and
// drops the memoised copy the lookups read from, so the next resolution sees
// it.
func profileSecretWriter(profile string) func(name, value string) error {
	return func(name, value string) error {
		store, err := core.OpenProfileSecretStore(profile)
		if err != nil {
			return fmt.Errorf("open profile secrets: %w", err)
		}
		if err := store.Set(context.Background(), name, []byte(value)); err != nil {
			return fmt.Errorf("write profile secret: %w", err)
		}
		core.ResetProfileSecretCache()
		return nil
	}
}

// sameClient reports whether the client and refresh token bindings resolve to
// what the cached state was built from. The values are compared in constant
// time and only in memory; nothing is derived from them.
func (st *oauthState) sameClient(in tokenInputs) bool {
	return constantTimeEqual(st.clientID, in.clientID) &&
		constantTimeEqual(st.clientSecret, in.clientSecret) &&
		constantTimeEqual(st.boundRefresh, in.refresh)
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
