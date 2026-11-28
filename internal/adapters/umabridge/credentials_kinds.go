package umabridge

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"strings"

	"hop.top/aps/internal/core"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

// credSpec says how one credential purpose may be served beyond a static
// secret. Which kind is returned is decided by what the adapter accepts
// (preferred first) and what the service binds: a kind none of whose bindings
// is set is skipped, a kind with only some of them set is an error.
//
// A purpose also listed in credentials.purposes keeps serving the static
// secret kinds from that binding, in the adapter's order of preference.
type credSpec struct {
	Password *passwordSpec
	Cert     *certSpec
	OAuth    *oauthSpec
}

// passwordSpec names the bindings of a user name and its password.
type passwordSpec struct{ User, Secret string }

// certSpec names the bindings of a PEM client certificate chain and its PEM
// private key.
type certSpec struct{ Cert, Key string }

// configure gives the credentials the kinds beyond a static secret. service
// names the service in errors; rt holds the OAuth2 state.
func (c *credentials) configure(service string, specs map[string]credSpec, rt *oauthRuntime) {
	c.service = service
	c.specs = specs
	c.oauth = rt
}

// resolveSpec serves a purpose that has a credSpec.
func (c *credentials) resolveSpec(ctx context.Context, req ports.CredentialRequest, spec credSpec) (ports.Credential, error) {
	var absent []string
	for _, kind := range req.Accept {
		var (
			cred  ports.Credential
			names []string
			err   error
		)
		switch kind {
		case ports.KindSecret:
			cred, names = c.staticCredential(req.Purpose, kind)
		case ports.KindPassword:
			cred, names, err = c.passwordCredential(req.Purpose, spec.Password)
		case ports.KindClientCert:
			cred, names, err = c.certCredential(req.Purpose, spec.Cert)
		case ports.KindKerberos:
			// Not a kind the bridge can hold; the next accepted kind is tried.
		case ports.KindOAuth2:
			if spec.OAuth != nil {
				cred, names, err = c.oauthCredential(ctx, req, spec.OAuth)
			} else {
				cred, names = c.staticCredential(req.Purpose, kind)
			}
		}
		if err != nil {
			return nil, err
		}
		if cred != nil {
			return cred, nil
		}
		absent = append(absent, names...)
	}
	if len(absent) == 0 {
		return nil, model.NewError(model.Unsupported, c.where(req.Purpose)+": credential kind not available for purpose")
	}
	return nil, model.NewError(model.Unauthorized, c.where(req.Purpose)+": no credential configured; set "+joinNames(absent))
}

// staticCredential serves the legacy single-binding kinds of a purpose; nil
// when the purpose has no such binding or it resolves to nothing, with the
// binding name to report.
func (c *credentials) staticCredential(purpose string, kind ports.CredentialKind) (ports.Credential, []string) {
	binding, ok := c.purposes[purpose]
	if !ok {
		return nil, nil
	}
	secret, found := c.value(binding)
	if !found {
		return nil, []string{binding}
	}
	if kind == ports.KindOAuth2 {
		return ports.OAuth2{AccessToken: secret}, nil
	}
	return ports.Secret{Bytes: []byte(secret)}, nil
}

func (c *credentials) passwordCredential(purpose string, spec *passwordSpec) (ports.Credential, []string, error) {
	if spec == nil {
		return nil, nil, nil
	}
	user, hasUser := c.value(spec.User)
	secret, hasSecret := c.value(spec.Secret)
	switch {
	case !hasUser && !hasSecret:
		return nil, []string{spec.User, spec.Secret}, nil
	case !hasUser:
		return nil, nil, c.incomplete(purpose, "password", spec.User)
	case !hasSecret:
		return nil, nil, c.incomplete(purpose, "password", spec.Secret)
	}
	return ports.Password{User: user, Secret: []byte(secret)}, nil, nil
}

func (c *credentials) certCredential(purpose string, spec *certSpec) (ports.Credential, []string, error) {
	if spec == nil {
		return nil, nil, nil
	}
	certPEM, hasCert := c.value(spec.Cert)
	keyPEM, hasKey := c.value(spec.Key)
	switch {
	case !hasCert && !hasKey:
		return nil, []string{spec.Cert, spec.Key}, nil
	case !hasCert:
		return nil, nil, c.incomplete(purpose, "client certificate", spec.Cert)
	case !hasKey:
		return nil, nil, c.incomplete(purpose, "client certificate", spec.Key)
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, nil, model.NewError(model.Unauthorized, c.where(purpose)+": client certificate in "+spec.Cert+
			" and key in "+spec.Key+" are unusable: "+sanitizeTLSError(err))
	}
	if leaf, err := x509.ParseCertificate(pair.Certificate[0]); err == nil {
		pair.Leaf = leaf
	}
	return ports.ClientCert{Certificate: pair}, nil, nil
}

// sanitizeTLSError keeps crypto/tls's reason, which names what is wrong and
// never quotes the PEM, and refuses to pass on anything unexpectedly long.
func sanitizeTLSError(err error) string {
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return msg
}

// where names the service and purpose in an error.
func (c *credentials) where(purpose string) string {
	if c.service == "" {
		return "purpose " + purpose
	}
	return "service " + c.service + ", purpose " + purpose
}

// incomplete is the error of a credential with only some of its bindings set.
func (c *credentials) incomplete(purpose, kind, missing string) error {
	return model.NewError(model.Unauthorized, c.where(purpose)+": "+kind+" credential is half configured; binding "+
		missing+" is not available")
}

func joinNames(names []string) string {
	return strings.Join(names, ", ")
}

// attachCredentialKinds gives the credentials of a service the kinds its
// catalogue entry declares; an entry that declares none changes nothing.
func attachCredentialKinds(creds *credentials, ent entry, svc *core.ServiceConfig, cfg Config) error {
	if ent.credentialSpecs == nil {
		return nil
	}
	specs, err := ent.credentialSpecs(svc.Options)
	if err != nil {
		return err
	}
	oauth := cfg.Options.OAuth
	if oauth.Persist == nil {
		oauth.Persist = profileSecretWriter(svc.Profile)
	}
	creds.configure(svc.ID, specs, newOAuthRuntime(cfg.Clock, oauth))
	return nil
}
