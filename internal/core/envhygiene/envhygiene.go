// Package envhygiene builds a child-process base environment from an
// allowlist instead of the caller's full environment, so unlisted
// variables (provider API keys, tokens) never leak into spawned agents.
package envhygiene

import (
	"path"
	"runtime"
	"strings"
)

// InheritAll is the Inherit value that restores full caller-env
// inheritance (the pre-allowlist behaviour).
const InheritAll = "all"

// Config is the profile-level `env:` block.
type Config struct {
	// Passthrough lists extra caller variables to forward. Entries are
	// exact names or shell globs (e.g. "AWS_*").
	Passthrough []string `yaml:"passthrough,omitempty" json:"passthrough,omitempty"`
	// Inherit "all" forwards the caller's whole environment.
	Inherit string `yaml:"inherit,omitempty" json:"inherit,omitempty"`
}

// InheritsAll reports whether the opt-out is set.
func (c Config) InheritsAll() bool {
	return strings.EqualFold(strings.TrimSpace(c.Inherit), InheritAll)
}

// defaultAllow holds exact names always forwarded.
var defaultAllow = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
	"SHELL": true, "TERM": true, "LANG": true, "TMPDIR": true, "TZ": true,
}

// defaultPrefixes are always forwarded by prefix.
var defaultPrefixes = []string{"LC_", "APS_", "XDG_"}

// proxyAllow holds proxy variables (both cases) so proxied networks keep working.
var proxyAllow = map[string]bool{
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true, "all_proxy": true,
}

// windowsAllow holds the names a basic Windows child needs; matched
// case-insensitively and only when GOOS is windows.
var windowsAllow = map[string]bool{
	"SYSTEMROOT": true, "COMSPEC": true, "PATHEXT": true,
	"WINDIR": true, "TEMP": true, "TMP": true,
}

func allowed(key string, extra []string) bool {
	return allowedFor(runtime.GOOS, key, extra)
}

func allowedFor(goos, key string, extra []string) bool {
	if defaultAllow[key] || proxyAllow[key] {
		return true
	}
	if goos == "windows" && windowsAllow[strings.ToUpper(key)] {
		return true
	}
	for _, p := range defaultPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	for _, pat := range extra {
		if pat == key {
			return true
		}
		if ok, err := path.Match(pat, key); err == nil && ok {
			return true
		}
	}
	return false
}

// Base returns the KEY=VALUE entries of parent that the child may see.
func Base(parent []string, cfg Config) []string {
	if cfg.InheritsAll() {
		return append([]string(nil), parent...)
	}
	out := make([]string, 0, len(parent))
	for _, e := range parent {
		i := strings.IndexByte(e, '=')
		if i <= 0 {
			continue
		}
		if allowed(e[:i], cfg.Passthrough) {
			out = append(out, e)
		}
	}
	return out
}

// Keys returns the variable names of env in order, values omitted.
func Keys(env []string) []string {
	keys := make([]string, 0, len(env))
	for _, e := range env {
		if i := strings.IndexByte(e, '='); i > 0 {
			keys = append(keys, e[:i])
		}
	}
	return keys
}
