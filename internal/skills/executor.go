package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/envhygiene"
	"hop.top/aps/internal/core/interp"
	"hop.top/aps/internal/logging"
)

const (
	defaultExecutionTimeout         = 5 * time.Minute
	defaultMaxOutputBytes     int64 = 10 * 1024 * 1024
	defaultProtocol                 = "cli"
	defaultWaitDelay                = 200 * time.Millisecond
	redactedSecretPlaceholder       = "[REDACTED]"
)

// ExecuteRequest describes a single skill script invocation.
type ExecuteRequest struct {
	ProfileID      string
	SessionID      string
	Protocol       string
	Skill          *Skill
	ScriptName     string
	Args           []string
	Params         map[string]interface{}
	ExtraEnv       map[string]string
	Timeout        time.Duration
	MaxOutputBytes int64
	Stdin          io.Reader
	Stdout         io.Writer
	Stderr         io.Writer
}

// ExecuteResult captures the outcome of a skill script execution.
type ExecuteResult struct {
	ExitCode       int
	Stdout         string
	Stderr         string
	Duration       time.Duration
	IsolationLevel core.IsolationLevel
}

// PreFlightFunc validates an execution request before process spawn and returns
// the effective isolation level.
type PreFlightFunc func(ctx context.Context, req ExecuteRequest, profile *core.Profile, scriptPath, program string) (core.IsolationLevel, error)

// AuditFunc records the outcome (or pre-flight denial) of a skill execution.
type AuditFunc func(req ExecuteRequest, level core.IsolationLevel, res *ExecuteResult, runErr error, denied bool)

// Executor runs skill scripts with profile hygiene, secret injection, output
// redaction, bounded capture, and telemetry tracking.
type Executor struct {
	config    *Config
	preFlight PreFlightFunc
	auditor   AuditFunc
}

// NewExecutor constructs an Executor using cfg, or DefaultConfig when cfg is nil.
func NewExecutor(cfg *Config) *Executor {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	cfgCopy := *cfg
	return &Executor{config: &cfgCopy}
}

// WithPreFlight attaches a pre-flight validation hook executed prior to process spawn.
func (e *Executor) WithPreFlight(fn PreFlightFunc) *Executor {
	e.preFlight = fn
	return e
}

// WithAuditor attaches an audit callback invoked on pre-flight denials and executions.
func (e *Executor) WithAuditor(fn AuditFunc) *Executor {
	e.auditor = fn
	return e
}

// Execute runs the requested skill script and returns captured, redacted output.
func (e *Executor) Execute(ctx context.Context, req ExecuteRequest) (*ExecuteResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.Skill == nil {
		return nil, fmt.Errorf("skill is required")
	}
	if strings.TrimSpace(req.Skill.BasePath) == "" {
		return nil, fmt.Errorf("skill %q base path is required", req.Skill.Name)
	}

	scriptPath, err := e.resolveScriptPath(req.Skill, req.ScriptName)
	if err != nil {
		return nil, err
	}

	profile, profileDir, profilePath, err := loadRunnableProfile(req.ProfileID)
	if err != nil {
		return nil, err
	}

	ext := strings.ToLower(filepath.Ext(req.ScriptName))
	program, leadArgs, err := interp.Resolve(ext, scriptPath)
	if err != nil {
		return nil, fmt.Errorf("resolve interpreter for skill %q script %q: %w", req.Skill.Name, req.ScriptName, err)
	}

	level := core.IsolationProcess
	if e.preFlight != nil {
		pfLevel, pfErr := e.preFlight(ctx, req, profile, scriptPath, program)
		if pfLevel != "" {
			level = pfLevel
		}
		if pfErr != nil {
			if e.auditor != nil {
				e.auditor(req, level, nil, pfErr, true)
			}
			return nil, fmt.Errorf("pre-flight denied skill %q script %q: %w", req.Skill.Name, req.ScriptName, pfErr)
		}
	}

	secrets, err := loadProfileSecrets(profile, profileDir)
	if err != nil {
		return nil, err
	}
	defer clear(secrets)

	args, params, err := e.resolveSecretPlaceholders(ctx, req.ScriptName, req.Args, req.Params, secrets)
	if err != nil {
		return nil, err
	}

	env, err := buildSkillEnv(req, profile, profileDir, profilePath, params, secrets)
	if err != nil {
		return nil, err
	}

	return e.runProcess(ctx, req, level, program, leadArgs, args, env, secrets)
}

func (e *Executor) resolveScriptPath(skill *Skill, scriptName string) (string, error) {
	if e.preFlight == nil {
		return resolveSafeScriptPath(skill, scriptName)
	}
	rawPath := skill.GetScriptPath(scriptName)
	absPath, err := filepath.Abs(rawPath)
	if err != nil {
		return rawPath, nil //nolint:nilerr // fall back to raw path so preFlight can inspect and deny
	}
	return absPath, nil
}

func (e *Executor) resolveSecretPlaceholders(
	ctx context.Context,
	scriptName string,
	origArgs []string,
	origParams map[string]interface{},
	secrets map[string]string,
) ([]string, map[string]interface{}, error) {
	args := append([]string(nil), origArgs...)
	params := origParams

	if !e.config.SecretReplacement.Enabled || len(secrets) == 0 {
		return args, params, nil
	}

	srCfg := e.config.SecretReplacement
	srCfg.LocalModels = nil

	replacer, err := NewSecretReplacer(&srCfg, mapSecretStore(secrets))
	if err != nil {
		return nil, nil, fmt.Errorf("create secret replacer: %w", err)
	}

	for i, arg := range args {
		replaced, replaceErr := replacer.replaceInString(ctx, arg)
		if replaceErr != nil {
			return nil, nil, fmt.Errorf("replace secrets in arg %d: %w", i, replaceErr)
		}
		args[i] = replaced
	}

	if params != nil {
		replaced, replaceErr := replacer.InterceptToolCall(ctx, scriptName, params)
		if replaceErr != nil {
			return nil, nil, fmt.Errorf("replace secrets in params: %w", replaceErr)
		}
		params = replaced
	}

	return args, params, nil
}

func (e *Executor) runProcess(
	ctx context.Context,
	req ExecuteRequest,
	level core.IsolationLevel,
	program string,
	leadArgs, args, env []string,
	secrets map[string]string,
) (*ExecuteResult, error) {
	protocol := req.Protocol
	if protocol == "" {
		protocol = defaultProtocol
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultExecutionTimeout
	}
	maxOutputBytes := req.MaxOutputBytes
	if maxOutputBytes <= 0 {
		maxOutputBytes = defaultMaxOutputBytes
	}

	var tel *Telemetry
	if e.config.Telemetry.Enabled {
		if t, telErr := NewTelemetry(&e.config.Telemetry); telErr == nil {
			tel = t
		}
	}
	if tel != nil {
		_ = tel.TrackInvocation(req.Skill.Name, req.ProfileID, req.SessionID, protocol, string(level))
	}

	scrubber := newSecretScrubber(secrets)
	outBuf := newBoundedBuffer(maxOutputBytes)
	errBuf := newBoundedBuffer(maxOutputBytes)

	outStream := logging.NewStreamWriter(buildOutputSink(outBuf, req.Stdout, scrubber))
	errStream := logging.NewStreamWriter(buildOutputSink(errBuf, req.Stderr, scrubber))

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdArgs := make([]string, 0, len(leadArgs)+len(args))
	cmdArgs = append(cmdArgs, leadArgs...)
	cmdArgs = append(cmdArgs, args...)

	cmd := exec.CommandContext(runCtx, program, cmdArgs...) //nolint:gosec // program resolved via interp.Resolve for validated skill script
	cmd.Dir = req.Skill.BasePath
	cmd.Env = env
	cmd.WaitDelay = defaultWaitDelay

	stdin := req.Stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	cmd.Stdin = stdin
	cmd.Stdout = outStream
	cmd.Stderr = errStream

	start := time.Now()
	runErr := cmd.Run()
	duration := time.Since(start)

	_ = outStream.Close()
	_ = errStream.Close()

	res := &ExecuteResult{
		ExitCode:       0,
		Stdout:         scrubString(outBuf.String(), scrubber),
		Stderr:         scrubString(errBuf.String(), scrubber),
		Duration:       duration,
		IsolationLevel: level,
	}

	if runErr != nil {
		retErr := classifyRunError(runCtx, req.Skill.Name, req.ScriptName, timeout, runErr, res, scrubber)
		if tel != nil {
			_ = tel.TrackFailure(
				req.Skill.Name,
				req.ProfileID,
				req.SessionID,
				req.ScriptName,
				duration.Milliseconds(),
				sanitizeErrorForTelemetry(retErr, scrubber),
			)
		}
		if e.auditor != nil {
			e.auditor(req, level, res, retErr, false)
		}
		return res, retErr
	}

	if tel != nil {
		_ = tel.TrackCompletion(req.Skill.Name, req.ProfileID, req.SessionID, req.ScriptName, duration.Milliseconds(), nil)
	}
	if e.auditor != nil {
		e.auditor(req, level, res, nil, false)
	}
	return res, nil
}

func resolveSafeScriptPath(skill *Skill, scriptName string) (string, error) {
	if err := validateScriptName(scriptName); err != nil {
		return "", err
	}

	scriptsDir := filepath.Join(skill.BasePath, "scripts")
	absScriptsDir, err := filepath.Abs(scriptsDir)
	if err != nil {
		return "", fmt.Errorf("resolve scripts directory: %w", err)
	}

	absPath, err := filepath.Abs(filepath.Join(absScriptsDir, scriptName))
	if err != nil {
		return "", fmt.Errorf("resolve script path: %w", err)
	}
	if filepath.Dir(absPath) != absScriptsDir {
		return "", fmt.Errorf("script %q must resolve under scripts/", scriptName)
	}

	info, err := os.Lstat(absPath)
	if err != nil {
		return "", fmt.Errorf("script %q not found in skill %q: %w", scriptName, skill.Name, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("script %q in skill %q must not be a symlink", scriptName, skill.Name)
	}
	if info.IsDir() {
		return "", fmt.Errorf("script %q in skill %q is a directory", scriptName, skill.Name)
	}

	return absPath, nil
}

func validateScriptName(scriptName string) error {
	switch {
	case strings.TrimSpace(scriptName) == "":
		return fmt.Errorf("script name is required")
	case filepath.IsAbs(scriptName):
		return fmt.Errorf("script %q must be a relative filename under scripts/", scriptName)
	case strings.Contains(scriptName, "..") || scriptName == ".":
		return fmt.Errorf("script %q must not contain path traversal", scriptName)
	case strings.ContainsAny(scriptName, `/\`):
		return fmt.Errorf("script %q must not contain path separators", scriptName)
	case filepath.Clean(scriptName) != scriptName:
		return fmt.Errorf("script %q must be a clean filename under scripts/", scriptName)
	}
	return nil
}

func loadRunnableProfile(profileID string) (*core.Profile, string, string, error) {
	if profileID == "" {
		return nil, "", "", nil
	}

	profilePath, err := core.GetProfilePath(profileID)
	if err != nil {
		return nil, "", "", fmt.Errorf("resolve profile %q path: %w", profileID, err)
	}

	if _, statErr := os.Stat(profilePath); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, "", "", nil
		}
		return nil, "", "", fmt.Errorf("stat profile %q: %w", profileID, statErr)
	}

	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return nil, "", "", fmt.Errorf("load profile %q: %w", profileID, err)
	}
	if err := profile.EnsureRunnable(); err != nil {
		return nil, "", "", fmt.Errorf("profile %q not runnable: %w", profileID, err)
	}
	if err := profile.EnsureIsolationEnforceable(); err != nil {
		return nil, "", "", fmt.Errorf("profile %q isolation unsupported: %w", profileID, err)
	}

	profileDir, err := core.GetProfileDir(profileID)
	if err != nil {
		return nil, "", "", fmt.Errorf("resolve profile %q directory: %w", profileID, err)
	}

	return profile, profileDir, profilePath, nil
}

func loadProfileSecrets(profile *core.Profile, profileDir string) (map[string]string, error) {
	if profile == nil || profileDir == "" {
		return nil, nil
	}

	secretsPath := filepath.Join(profileDir, "secrets.env")
	if _, statErr := os.Stat(secretsPath); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat secrets for profile %q: %w", profile.ID, statErr)
	}

	secrets, err := core.LoadResolvedSecrets(profile.ID, secretsPath)
	if err != nil {
		return nil, fmt.Errorf("load resolved secrets for profile %q: %w", profile.ID, err)
	}
	return secrets, nil
}

func buildSkillEnv(
	req ExecuteRequest,
	profile *core.Profile,
	profileDir, profilePath string,
	params map[string]interface{},
	secrets map[string]string,
) ([]string, error) {
	var envCfg envhygiene.Config
	if profile != nil {
		envCfg = profile.Env
	}

	env := envhygiene.Base(os.Environ(), envCfg)
	env = append(env, "APS_PROFILE_ID="+req.ProfileID)
	if profile != nil {
		env = append(env,
			"APS_PROFILE_DIR="+profileDir,
			"APS_PROFILE_YAML="+profilePath,
		)
	}

	env = append(env,
		"APS_SKILL_NAME="+req.Skill.Name,
		"APS_SKILL_ID="+req.Skill.Name,
		"APS_SKILL_DIR="+req.Skill.BasePath,
		"APS_SKILL_SCRIPT="+req.ScriptName,
	)

	if req.SessionID != "" {
		env = append(env, "APS_SESSION_ID="+req.SessionID)
	}

	if params != nil {
		argsJSON, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("marshal skill params: %w", err)
		}
		env = append(env, "APS_SKILL_ARGS_JSON="+string(argsJSON))
	}

	for _, k := range sortedMapKeys(secrets) {
		env = append(env, k+"="+secrets[k])
	}
	for _, k := range sortedMapKeys(req.ExtraEnv) {
		env = append(env, k+"="+req.ExtraEnv[k])
	}

	return dedupEnvLastWins(env), nil
}

func sortedMapKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func dedupEnvLastWins(env []string) []string {
	lastIdx := make(map[string]int, len(env))
	for i, entry := range env {
		k, ok := envKey(entry)
		if !ok {
			continue
		}
		lastIdx[k] = i
	}
	out := make([]string, 0, len(lastIdx))
	for i, entry := range env {
		k, ok := envKey(entry)
		if !ok {
			out = append(out, entry)
			continue
		}
		if lastIdx[k] == i {
			out = append(out, entry)
		}
	}
	return out
}

func envKey(entry string) (string, bool) {
	idx := strings.IndexByte(entry, '=')
	if idx <= 0 {
		return "", false
	}
	return entry[:idx], true
}

func classifyRunError(
	runCtx context.Context,
	skillName, scriptName string,
	timeout time.Duration,
	runErr error,
	res *ExecuteResult,
	scrubber *strings.Replacer,
) error {
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
	} else {
		res.ExitCode = -1
	}

	if ctxErr := runCtx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return fmt.Errorf("skill %q script %q timed out after %s: %w", skillName, scriptName, timeout, context.DeadlineExceeded)
		}
		return fmt.Errorf("skill %q script %q canceled: %w", skillName, scriptName, ctxErr)
	}

	if exitErr != nil {
		return fmt.Errorf("skill %q script %q failed: %w", skillName, scriptName, runErr)
	}

	scrubbedMsg := logging.Apply(scrubString(runErr.Error(), scrubber))
	if scrubbedMsg != runErr.Error() {
		return fmt.Errorf("skill %q script %q failed: %s", skillName, scriptName, scrubbedMsg)
	}
	return fmt.Errorf("skill %q script %q failed: %w", skillName, scriptName, runErr)
}

func sanitizeErrorForTelemetry(err error, scrubber *strings.Replacer) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Errorf("script exited with code %d", exitErr.ExitCode())
	}
	return errors.New(logging.Apply(scrubString(err.Error(), scrubber)))
}

type mapSecretStore map[string]string

func (m mapSecretStore) Get(key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", fmt.Errorf("secret %q not found", key)
	}
	return v, nil
}

func (m mapSecretStore) List() ([]string, error) {
	return sortedMapKeys(m), nil
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int64
	truncated bool
}

func newBoundedBuffer(limit int64) *boundedBuffer {
	return &boundedBuffer{limit: limit}
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - int64(b.buf.Len())
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if int64(len(p)) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	return b.buf.String()
}

type secretScrubWriter struct {
	inner    io.Writer
	replacer *strings.Replacer
}

func (w *secretScrubWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	scrubbed := w.replacer.Replace(string(p))
	if _, err := w.inner.Write([]byte(scrubbed)); err != nil {
		return 0, fmt.Errorf("write scrubbed output: %w", err)
	}
	return len(p), nil
}

func buildOutputSink(buf *boundedBuffer, tee io.Writer, scrubber *strings.Replacer) io.Writer {
	var sink io.Writer = buf
	if tee != nil {
		sink = io.MultiWriter(buf, tee)
	}
	if scrubber != nil {
		sink = &secretScrubWriter{inner: sink, replacer: scrubber}
	}
	return sink
}

func newSecretScrubber(secrets map[string]string) *strings.Replacer {
	if len(secrets) == 0 {
		return nil
	}
	vals := make([]string, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, v := range secrets {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		vals = append(vals, v)
	}
	if len(vals) == 0 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool {
		if len(vals[i]) != len(vals[j]) {
			return len(vals[i]) > len(vals[j])
		}
		return vals[i] < vals[j]
	})
	pairs := make([]string, 0, len(vals)*2)
	for _, v := range vals {
		pairs = append(pairs, v, redactedSecretPlaceholder)
	}
	return strings.NewReplacer(pairs...)
}

func scrubString(s string, scrubber *strings.Replacer) string {
	if scrubber == nil || s == "" {
		return s
	}
	return scrubber.Replace(s)
}
