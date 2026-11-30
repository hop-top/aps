package envhygiene

import (
	"slices"
	"testing"
)

var parent = []string{
	"PATH=/bin", "HOME=/h", "LC_ALL=C", "FOO_API_KEY=x", "AWS_REGION=r",
	"AWS_SECRET=s", "APS_X=1", "junk",
}

func keys(env []string) []string { return Keys(Base(env, Config{})) }

func TestBaseDefaultDropsUnlisted(t *testing.T) {
	got := keys(parent)
	if slices.Contains(got, "FOO_API_KEY") || slices.Contains(got, "AWS_SECRET") {
		t.Fatalf("leaked: %v", got)
	}
	for _, k := range []string{"PATH", "HOME", "LC_ALL", "APS_X"} {
		if !slices.Contains(got, k) {
			t.Errorf("missing %s: %v", k, got)
		}
	}
}

func TestBasePassthrough(t *testing.T) {
	got := Keys(Base(parent, Config{Passthrough: []string{"FOO_API_KEY", "AWS_*"}}))
	for _, k := range []string{"FOO_API_KEY", "AWS_REGION", "AWS_SECRET"} {
		if !slices.Contains(got, k) {
			t.Errorf("missing %s", k)
		}
	}
}

func TestBaseInheritAll(t *testing.T) {
	got := Base(parent, Config{Inherit: "ALL"})
	if len(got) != len(parent) {
		t.Fatalf("got %v", got)
	}
}

func TestBaseDefaultXDGProxyNotSSHSock(t *testing.T) {
	env := []string{
		"XDG_CONFIG_HOME=/c", "XDG_DATA_HOME=/d", "HTTP_PROXY=p", "HTTPS_PROXY=p",
		"NO_PROXY=n", "ALL_PROXY=a", "http_proxy=p", "https_proxy=p", "no_proxy=n",
		"all_proxy=a", "SSH_AUTH_SOCK=/s", "XDGX=1",
	}
	got := Keys(Base(env, Config{}))
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		if !slices.Contains(got, k) {
			t.Errorf("default missing %s: %v", k, got)
		}
	}
	for _, k := range []string{"SSH_AUTH_SOCK", "XDGX"} {
		if slices.Contains(got, k) {
			t.Errorf("default leaked %s", k)
		}
	}
	if pass := Keys(Base(env, Config{Passthrough: []string{"SSH_AUTH_SOCK"}})); !slices.Contains(pass, "SSH_AUTH_SOCK") {
		t.Error("SSH_AUTH_SOCK passthrough failed")
	}
}

func TestAllowedWindowsOnly(t *testing.T) {
	for _, k := range []string{"SystemRoot", "COMSPEC", "PATHEXT", "WINDIR", "TEMP", "TMP"} {
		if !allowedFor("windows", k, nil) {
			t.Errorf("windows should allow %s", k)
		}
		if allowedFor("linux", k, nil) {
			t.Errorf("linux should not allow %s", k)
		}
	}
}
