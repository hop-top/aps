package umabridge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/uma/model"
	"hop.top/uma/ports"
)

// testCertPEM returns a self-signed certificate and its EC key as PEM.
func testCertPEM(t *testing.T) (certPEM, keyPEM string, notAfter time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	notAfter = time.Now().Add(24 * time.Hour).Truncate(time.Second)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "mail client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), notAfter
}

// kindsCreds is credentials for a fake adapter asking for every kind.
func kindsCreds(env map[string]string, purposes map[string]string) *credentials {
	c := newCredentials(purposes, env, nil)
	c.environ = func(string) (string, bool) { return "", false }
	c.configure("mail-1", map[string]credSpec{
		"imap": {
			Password: &passwordSpec{User: "MAIL_USER", Secret: "MAIL_PASSWORD"},
			Cert:     &certSpec{Cert: "MAIL_CERT", Key: "MAIL_KEY"},
		},
	}, nil)
	return c
}

func unauthorized(t *testing.T, err error) string {
	t.Helper()
	var merr *model.Error
	require.True(t, errors.As(err, &merr), "got %v", err)
	assert.Equal(t, model.Unauthorized, merr.Code)
	return err.Error()
}

func TestCredentialKindPassword(t *testing.T) {
	c := kindsCreds(map[string]string{"MAIL_USER": "ann@example.test", "MAIL_PASSWORD": "pw-1"}, nil)
	got, err := c.Resolve(context.Background(), req("imap", ports.KindPassword))
	require.NoError(t, err)
	assert.Equal(t, ports.Password{User: "ann@example.test", Secret: []byte("pw-1")}, got)
}

func TestCredentialKindClientCert(t *testing.T) {
	certPEM, keyPEM, notAfter := testCertPEM(t)
	c := kindsCreds(map[string]string{"MAIL_CERT": certPEM, "MAIL_KEY": keyPEM}, nil)
	got, err := c.Resolve(context.Background(), req("imap", ports.KindClientCert))
	require.NoError(t, err)
	cc, ok := got.(ports.ClientCert)
	require.True(t, ok)
	require.Len(t, cc.Certificate.Certificate, 1)
	assert.True(t, cc.Expiry().Equal(notAfter), "expiry is the certificate's")
}

func TestCredentialKindFollowsTheAdaptersPreference(t *testing.T) {
	certPEM, keyPEM, _ := testCertPEM(t)
	c := kindsCreds(map[string]string{
		"MAIL_USER": "ann", "MAIL_PASSWORD": "pw", "MAIL_CERT": certPEM, "MAIL_KEY": keyPEM,
	}, nil)
	got, err := c.Resolve(context.Background(), req("imap", ports.KindClientCert, ports.KindPassword))
	require.NoError(t, err)
	assert.IsType(t, ports.ClientCert{}, got)
	got, err = c.Resolve(context.Background(), req("imap", ports.KindPassword, ports.KindClientCert))
	require.NoError(t, err)
	assert.IsType(t, ports.Password{}, got)
}

func TestCredentialKindSkipsAnUnconfiguredKind(t *testing.T) {
	c := kindsCreds(map[string]string{"MAIL_USER": "ann", "MAIL_PASSWORD": "pw"}, nil)
	got, err := c.Resolve(context.Background(), req("imap", ports.KindClientCert, ports.KindPassword))
	require.NoError(t, err)
	assert.IsType(t, ports.Password{}, got, "no certificate bound: the next kind the adapter accepts")
}

func TestCredentialKindHalfConfiguredIsAClearError(t *testing.T) {
	certPEM, keyPEM, _ := testCertPEM(t)
	cases := []struct {
		name    string
		env     map[string]string
		kind    ports.CredentialKind
		binding string
	}{
		{"password without user", map[string]string{"MAIL_PASSWORD": "pw-secret"}, ports.KindPassword, "MAIL_USER"},
		{"user without password", map[string]string{"MAIL_USER": "ann"}, ports.KindPassword, "MAIL_PASSWORD"},
		{"certificate without key", map[string]string{"MAIL_CERT": certPEM}, ports.KindClientCert, "MAIL_KEY"},
		{"key without certificate", map[string]string{"MAIL_KEY": keyPEM}, ports.KindClientCert, "MAIL_CERT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Even when a later kind is configured, a half pair is not skipped.
			env := map[string]string{"MAIL_USER": "ann", "MAIL_PASSWORD": "pw"}
			if tc.kind == ports.KindPassword {
				env = map[string]string{}
			}
			for k, v := range tc.env {
				env[k] = v
			}
			c := kindsCreds(env, nil)
			_, err := c.Resolve(context.Background(), req("imap", tc.kind, ports.KindPassword))
			msg := unauthorized(t, err)
			assert.Contains(t, msg, tc.binding)
			assert.Contains(t, msg, "mail-1")
			assert.Contains(t, msg, "imap")
			assert.NotContains(t, msg, "pw-secret")
			assert.NotContains(t, msg, "BEGIN")
		})
	}
}

func TestCredentialKindNothingConfiguredNamesTheBindings(t *testing.T) {
	c := kindsCreds(nil, nil)
	_, err := c.Resolve(context.Background(), req("imap", ports.KindPassword, ports.KindClientCert))
	msg := unauthorized(t, err)
	for _, name := range []string{"MAIL_USER", "MAIL_PASSWORD", "MAIL_CERT", "MAIL_KEY", "mail-1", "imap"} {
		assert.Contains(t, msg, name)
	}
}

func TestCredentialKindUnusableCertificateNeverQuotesThePEM(t *testing.T) {
	certPEM, keyPEM, _ := testCertPEM(t)
	other, otherKey, _ := testCertPEM(t)
	_ = other
	c := kindsCreds(map[string]string{"MAIL_CERT": certPEM, "MAIL_KEY": otherKey}, nil)
	_, err := c.Resolve(context.Background(), req("imap", ports.KindClientCert))
	msg := unauthorized(t, err)
	assert.Contains(t, msg, "MAIL_CERT")
	assert.NotContains(t, msg, "BEGIN")
	assert.NotContains(t, msg, keyPEM[40:80])
	assert.NotContains(t, msg, otherKey[40:80])
}

func TestCredentialKindUnacceptedKindIsUnsupported(t *testing.T) {
	c := kindsCreds(map[string]string{"MAIL_USER": "ann", "MAIL_PASSWORD": "pw"}, nil)
	_, err := c.Resolve(context.Background(), req("imap", ports.KindKerberos))
	var merr *model.Error
	require.True(t, errors.As(err, &merr))
	assert.Equal(t, model.Unsupported, merr.Code)
}

func TestCredentialKindStaticSecretStaysServedFromThePurposeBinding(t *testing.T) {
	c := kindsCreds(map[string]string{"RELAY": "relay-token"}, map[string]string{"imap": "RELAY"})
	got, err := c.Resolve(context.Background(), req("imap", ports.KindSecret, ports.KindPassword))
	require.NoError(t, err)
	assert.Equal(t, ports.Secret{Bytes: []byte("relay-token")}, got)
	// A purpose with no spec is the legacy path.
	legacy := newCredentials(map[string]string{"twilio.rest": "TOKEN"}, map[string]string{"TOKEN": "t"}, nil)
	got, err = legacy.Resolve(context.Background(), req("twilio.rest", ports.KindSecret))
	require.NoError(t, err)
	assert.Equal(t, ports.Secret{Bytes: []byte("t")}, got)
}

func TestAttachCredentialKindsFollowsTheCatalogueEntry(t *testing.T) {
	svc := &core.ServiceConfig{ID: "mail-1", Profile: "work", Env: map[string]string{"MAIL_USER": "ann", "MAIL_PASSWORD": "pw"}}
	plain := newCredentials(nil, svc.Env, nil)
	require.NoError(t, attachCredentialKinds(plain, entry{}, svc, Config{}))
	assert.Empty(t, plain.specs, "an entry without kinds leaves the credentials as they were")

	ent := entry{credentialSpecs: func(map[string]string) (map[string]credSpec, error) {
		return map[string]credSpec{"imap": {Password: &passwordSpec{User: "MAIL_USER", Secret: "MAIL_PASSWORD"}}}, nil
	}}
	c := newCredentials(nil, svc.Env, nil)
	require.NoError(t, attachCredentialKinds(c, ent, svc, Config{}))
	got, err := c.Resolve(context.Background(), req("imap", ports.KindPassword))
	require.NoError(t, err)
	assert.Equal(t, ports.Password{User: "ann", Secret: []byte("pw")}, got)
	require.NotNil(t, c.oauth)
	assert.NotNil(t, c.oauth.opts.Persist, "rotation writes to the service's profile secrets by default")

	bad := entry{credentialSpecs: func(map[string]string) (map[string]credSpec, error) { return nil, errors.New("bad tenant") }}
	assert.Error(t, attachCredentialKinds(newCredentials(nil, nil, nil), bad, svc, Config{}))
}
