package core

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mattn/go-isatty"
	"hop.top/aps/internal/core/bundle"
	"hop.top/aps/internal/core/envhygiene"
	"hop.top/aps/internal/logging"
)

// stdioWriter returns the writer to attach to a child process's
// stdout/stderr. A nil writer becomes io.Discard. When the writer is
// a *os.File pointing at a TTY, returns it unwrapped so Go's exec
// package uses fd-passing (dup2) and the child inherits a real
// terminal — interactive subcommands like `ollama launch claude` need
// this to avoid falling into --print mode. All other non-nil writers
// (pipes, files, redirected streams, buffers) are wrapped in a fresh
// per-call logging.NewStreamWriter so secrets the child echoes are
// redacted without sharing mutable state across concurrent calls.
//
// The wrapper is a transparent pass-through when redaction is
// disabled at write-time, so the --no-redact bypass costs nothing
// extra on the child path.
//
// The returned closer flushes any held partial line and MUST be called
// after the child exits. Redaction is boundary-safe (secrets split
// across writes are caught) and passes binary data through untouched.
func stdioWriter(w io.Writer) (io.Writer, func()) {
	if w == nil {
		return io.Discard, func() {}
	}
	if f, ok := w.(*os.File); ok {
		if f == nil {
			return io.Discard, func() {}
		}
		if isatty.IsTerminal(f.Fd()) {
			return f, func() {}
		}
	}
	sw := logging.NewStreamWriter(w)
	return sw, func() { _ = sw.Close() }
}

// buildEnvVars assembles the full environment slice (KEY=VALUE) for a profile.
// It is the canonical source of env injection; both InjectEnvironment and
// ProcessHandler.BuildEnv delegate here.
func buildEnvVars(profile *Profile) ([]string, error) {
	profileDir, err := GetProfileDir(profile.ID)
	if err != nil {
		return nil, err
	}
	profileYaml, err := GetProfilePath(profile.ID)
	if err != nil {
		return nil, err
	}
	secretsPath := filepath.Join(profileDir, "secrets.env")
	agentsDir, err := GetAgentsDir()
	if err != nil {
		return nil, err
	}
	docsDir := filepath.Join(agentsDir, "docs")

	// 1. Start with the allowlisted parent environment (env.inherit: all
	// restores the full caller env).
	env := envhygiene.Base(os.Environ(), profile.Env)

	// 2. Inject APS specific variables
	config, _ := LoadConfig()
	prefix := config.Prefix

	apsEnv := map[string]string{
		fmt.Sprintf("%s_PROFILE_ID", prefix):       profile.ID,
		fmt.Sprintf("%s_PROFILE_DIR", prefix):      profileDir,
		fmt.Sprintf("%s_PROFILE_YAML", prefix):     profileYaml,
		fmt.Sprintf("%s_PROFILE_SECRETS", prefix):  secretsPath,
		fmt.Sprintf("%s_PROFILE_DOCS_DIR", prefix): docsDir,
	}

	if profile.Knowledge != nil && profile.Knowledge.Subscriptions != "" {
		apsEnv[fmt.Sprintf("%s_KNOWLEDGE_SUBSCRIPTIONS", prefix)] = profile.Knowledge.Subscriptions
	}

	for k, v := range apsEnv {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}

	// 3. Inject Secrets
	// Values that are vault references (op://..., secret:NAME) are resolved
	// here, for the child only; failure aborts the run (fail closed).
	secrets, err := LoadResolvedSecrets(profile.ID, secretsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load secrets: %w", err)
	}
	for k, v := range secrets {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}

	// 4. Inject Git Config (Module)
	if profile.Git.Enabled {
		gitConfigPath := filepath.Join(profileDir, "gitconfig")
		if _, err := os.Stat(gitConfigPath); err == nil {
			env = append(env, fmt.Sprintf("GIT_CONFIG_GLOBAL=%s", gitConfigPath))
		}
	}

	// 5. Inject SSH Config (Module)
	if profile.SSH.Enabled && profile.SSH.KeyPath != "" {
		internalKeyPath := filepath.Join(profileDir, "ssh.key")
		if _, err := os.Stat(internalKeyPath); err == nil {
			env = append(env, fmt.Sprintf("GIT_SSH_COMMAND=ssh -i %s -F /dev/null", internalKeyPath))
		}
	}

	// 6. Inject capability env vars (only for this profile's capabilities)
	builtinCaps := map[string]bool{
		"a2a": true, "agent-protocol": true, "webhooks": true,
	}
	capRoots := []string{}
	if dataDir, e := GetDataDir(); e == nil {
		capRoots = append(capRoots, filepath.Join(dataDir, "capabilities"))
	}
	for _, src := range config.CapabilitySources {
		if src != "" {
			capRoots = append(capRoots, src)
		}
	}
	for _, capName := range profile.Capabilities {
		if builtinCaps[capName] {
			continue
		}
		for _, root := range capRoots {
			p := filepath.Join(root, capName)
			if info, e := os.Stat(p); e == nil && info.IsDir() {
				safeName := strings.ToUpper(strings.ReplaceAll(capName, "-", "_"))
				env = append(env, fmt.Sprintf("APS_%s_PATH=%s", safeName, p))
				break
			}
		}
	}

	// 7. Resolve bundles and inject bundle env vars (T-0052)
	resolved, err := ResolveBundlesForProfile(profile)
	if err != nil {
		return nil, fmt.Errorf("bundle resolution failed: %w", err)
	}
	for _, rb := range resolved {
		for k, v := range rb.Env {
			env = append(env, fmt.Sprintf("%s=%s", k, v))
		}
	}

	return env, nil
}

// InjectEnvironment prepares environment variables for a command.
// Kept for backward compatibility; delegates to buildEnvVars.
func InjectEnvironment(cmd *exec.Cmd, profile *Profile) error {
	env, err := buildEnvVars(profile)
	if err != nil {
		return err
	}
	cmd.Env = env
	return nil
}

// ResolveBundlesForProfile resolves all bundles declared in the profile's capabilities list.
// It returns the resolved bundles, logs warnings, and returns an error if any bundle has resolution errors.
func ResolveBundlesForProfile(profile *Profile) ([]*bundle.ResolvedBundle, error) {
	bundleNames, _ := ExtractBundleNames(profile.Capabilities)
	if len(bundleNames) == 0 {
		return nil, nil
	}

	reg, err := bundle.NewRegistry()
	if err != nil {
		return nil, fmt.Errorf("failed to load bundle registry: %w", err)
	}

	profileDir, _ := GetProfileDir(profile.ID)
	configDir, _ := os.UserConfigDir()
	if configDir == "" {
		configDir = profileDir
	}

	ctx := bundle.ProfileContext{
		ID:          profile.ID,
		DisplayName: profile.DisplayName,
		Email:       profile.Email,
		ConfigDir:   configDir,
		DataDir:     profileDir,
		Runtime:     "",                   // auto-detected by resolver
		Scope:       bundle.BundleScope{}, // populated below if profile has scope
	}

	// Seed ctx.Scope from the profile's own ScopeConfig (T-0053 bridge).
	if profile.Scope != nil {
		ctx.Scope = bundle.BundleScope{
			Operations:   profile.Scope.Operations,
			FilePatterns: profile.Scope.FilePatterns,
			Networks:     profile.Scope.Networks,
		}
	}

	var resolved []*bundle.ResolvedBundle
	for _, name := range bundleNames {
		b, err := reg.Get(name)
		if err != nil {
			return nil, fmt.Errorf("bundle %q not found: %w", name, err)
		}
		rb, err := bundle.Resolve(*b, reg, ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve bundle %q: %w", name, err)
		}
		// Surface errors collected during resolution.
		if len(rb.Errors) > 0 {
			var msgs []string
			for _, e := range rb.Errors {
				msgs = append(msgs, e.Error())
			}
			return nil, fmt.Errorf("bundle %q: %s", name, strings.Join(msgs, "; "))
		}
		// Log warnings.
		for _, w := range rb.Warnings {
			logging.GetLogger().Warn("bundle warning", "bundle", name, "warning", w)
		}
		// Log always-services (actual startup is out of scope for now).
		for _, svc := range rb.AlwaysServices {
			logging.GetLogger().Info("bundle would start always-service",
				"bundle", name, "service", svc.Name, "adapter", svc.Adapter)
		}
		resolved = append(resolved, rb)
	}
	return resolved, nil
}

// actionBinaryArgs resolves the interpreter binary and argv for an action type.
func actionBinaryArgs(action *Action) (binary string, argv []string) {
	switch action.Type {
	case "sh":
		return "sh", []string{action.Path}
	case "py":
		return "python3", []string{action.Path}
	case "js":
		return "node", []string{action.Path}
	default:
		return action.Path, nil
	}
}

// RunCommand executes a command within a profile's context using configured isolation.
// overrides is appended after the profile-injected env (so it wins on duplicate keys)
// and is expected to already be in precedence order: --env-file entries first, --env
// entries last (see BuildOverrideEnv).
func RunCommand(profileID string, command string, args []string, overrides []string) error {
	return RunCommandWithIO(context.Background(), profileID, command, args, overrides, os.Stdin, os.Stdout, os.Stderr)
}

// RunCommandWithIO executes a command within a profile's context using explicit
// context and stdio streams. A nil stdin reads from /dev/null (never os.Stdin),
// and nil stdout or stderr discards output. Non-TTY writers are wrapped in fresh
// per-call redacting stream writers so concurrent calls do not share state.
func RunCommandWithIO(ctx context.Context, profileID, command string, args, overrides []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}

	profile, err := LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to load profile %s: %w", profileID, err)
	}

	// Human profiles are directory entries, not runnable agents.
	if err := profile.EnsureRunnable(); err != nil {
		return err
	}

	if err := profile.EnsureIsolationEnforceable(); err != nil {
		return err
	}
	return runCommandWithProcessIsolation(ctx, profile, command, args, overrides, stdin, stdout, stderr)
}

// EnsureIsolationEnforceable reports whether the profile's isolation level is
// one this binary can enforce. It is the single gate every path that starts a
// profile's action or command must pass before starting anything. Only the
// process level is enforced today; an unset level means process. Any other
// level is refused, never downgraded to a plain host process.
func (p *Profile) EnsureIsolationEnforceable() error {
	level := p.Isolation.Level
	if level == "" {
		level = IsolationProcess
	}

	switch level {
	case IsolationProcess:
		return nil
	case IsolationPlatform:
		return fmt.Errorf("platform isolation not yet implemented")
	case IsolationContainer:
		return fmt.Errorf("container isolation not yet implemented")
	default:
		return fmt.Errorf("unsupported isolation level: %s", level)
	}
}

// runCommandWithProcessIsolation executes a command using process-level isolation.
// Builds env via buildEnvVars (fails fast on error) and binds the provided stdio.
func runCommandWithProcessIsolation(ctx context.Context, profile *Profile, command string, args, overrides []string, stdin io.Reader, stdout, stderr io.Writer) error {
	env, err := buildRunEnv(profile, overrides)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, command, args...) //nolint:gosec // command from profile config
	cmd.Stdin = stdin
	outW, closeOut := stdioWriter(stdout)
	errW, closeErr := stdioWriter(stderr)
	defer closeOut()
	defer closeErr()
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.Env = env

	return cmd.Run() //nolint:wrapcheck // preserve raw *exec.ExitError for callers checking exit status
}

func buildRunEnv(profile *Profile, overrides []string) ([]string, error) {
	env, err := buildEnvVars(profile)
	if err != nil {
		return nil, fmt.Errorf("failed to setup environment: %w", err)
	}
	env = append(env, overrides...)
	return dedupEnvLastWins(env), nil
}

// ResolveRunEnvKeys returns the variable names (no values) the child of
// `aps run` would receive for the profile and overrides.
func ResolveRunEnvKeys(profileID string, overrides []string) ([]string, error) {
	profile, err := LoadProfile(profileID)
	if err != nil {
		return nil, fmt.Errorf("failed to load profile %s: %w", profileID, err)
	}
	if err := profile.EnsureRunnable(); err != nil {
		return nil, err
	}
	env, err := buildRunEnv(profile, overrides)
	if err != nil {
		return nil, err
	}
	keys := envhygiene.Keys(env)
	sort.Strings(keys)
	return keys, nil
}

// dedupEnvLastWins collapses duplicate KEY entries in a KEY=VALUE slice,
// preserving the last occurrence per key and maintaining the relative order
// of those last occurrences. Entries lacking '=' or with an empty key are
// passed through untouched.
func dedupEnvLastWins(env []string) []string {
	lastIdx := make(map[string]int, len(env))
	for i, e := range env {
		k, ok := envKey(e)
		if !ok {
			continue
		}
		lastIdx[k] = i
	}
	out := make([]string, 0, len(lastIdx))
	for i, e := range env {
		k, ok := envKey(e)
		if !ok {
			out = append(out, e)
			continue
		}
		if lastIdx[k] == i {
			out = append(out, e)
		}
	}
	return out
}

func envKey(e string) (string, bool) {
	idx := strings.IndexByte(e, '=')
	if idx <= 0 {
		return "", false
	}
	return e[:idx], true
}

// RunAction executes a defined action using configured isolation
func RunAction(profileID string, actionID string, payload []byte) error {
	profile, err := LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to load profile %s: %w", profileID, err)
	}

	action, err := GetAction(profileID, actionID)
	if err != nil {
		return fmt.Errorf("failed to get action %s: %w", actionID, err)
	}

	if err := profile.EnsureIsolationEnforceable(); err != nil {
		return err
	}
	return runActionWithProcessIsolation(profile, action, payload)
}

// runActionWithProcessIsolation executes an action using process-level isolation.
// Builds env via buildEnvVars (fails fast on error); uses exec.Command for interactive stdio.
func runActionWithProcessIsolation(profile *Profile, action *Action, payload []byte) error {
	env, err := buildEnvVars(profile)
	if err != nil {
		return fmt.Errorf("failed to setup environment: %w", err)
	}

	binary, argv := actionBinaryArgs(action)

	cmd := exec.CommandContext(context.Background(), binary, argv...) //nolint:gosec // binary from action config
	cmd.Env = env

	// Stdin handling
	if len(payload) > 0 {
		pipe, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("failed to create stdin pipe: %w", err)
		}
		go func() {
			defer pipe.Close()
			_, _ = pipe.Write(payload)
		}()
	} else {
		cmd.Stdin = os.Stdin
	}

	stdout, closeOut := stdioWriter(os.Stdout)
	stderr, closeErr := stdioWriter(os.Stderr)
	defer closeOut()
	defer closeErr()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	return cmd.Run() //nolint:wrapcheck // preserve raw *exec.ExitError for callers checking exit status
}
