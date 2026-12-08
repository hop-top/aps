package skills

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	"hop.top/aps/internal/core"
)

const (
	// DefaultExecutionTimeout is the default execution timeout for skill scripts.
	DefaultExecutionTimeout = 5 * time.Minute
	// DefaultMaxOutputBytes is the default maximum captured output size (10 MiB).
	DefaultMaxOutputBytes int64 = 10 * 1024 * 1024

	redactedPlaceholder = "[REDACTED]"
	wildcardTool        = "*"
)

var (
	// ErrToolNotAllowed is returned when a skill script or interpreter is not permitted by policy.
	ErrToolNotAllowed = errors.New("tool not allowed")
	// ErrIsolationNotEnforceable is returned when a requested isolation level cannot be enforced.
	ErrIsolationNotEnforceable = errors.New("isolation level not enforceable")
	// ErrUnsafeScript is returned when a skill script fails safety validation.
	ErrUnsafeScript = errors.New("unsafe skill script")
)

// ResourceLimits defines execution timeout and output size bounds for skill scripts.
type ResourceLimits struct {
	Timeout        time.Duration
	MaxOutputBytes int64
}

// Effective returns a copy of l with default bounds applied for non-positive fields.
func (l ResourceLimits) Effective() ResourceLimits {
	if l.Timeout <= 0 {
		l.Timeout = DefaultExecutionTimeout
	}
	if l.MaxOutputBytes <= 0 {
		l.MaxOutputBytes = DefaultMaxOutputBytes
	}
	return l
}

// LoadOptionalProfile loads a profile by ID when present, returning (nil, nil)
// when profileID is empty or the profile file does not exist. Any stat or
// parse error fails closed.
func LoadOptionalProfile(profileID string) (*core.Profile, error) {
	if strings.TrimSpace(profileID) == "" {
		return nil, nil
	}

	profilePath, err := core.GetProfilePath(profileID)
	if err != nil {
		return nil, fmt.Errorf("resolve profile path %q: %w", profileID, err)
	}

	if _, err := os.Stat(profilePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat profile %q: %w", profileID, err)
	}

	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return nil, fmt.Errorf("load profile %q: %w", profileID, err)
	}
	return profile, nil
}

// EnforceIsolationGate verifies that both the profile (if provided) and the
// skill (if provided) can be executed under an enforceable isolation level.
func EnforceIsolationGate(profile *core.Profile, skill *Skill) (core.IsolationLevel, error) {
	if profile != nil {
		if err := profile.EnsureRunnable(); err != nil {
			return "", fmt.Errorf("profile not runnable: %w", err)
		}
		if err := profile.EnsureIsolationEnforceable(); err != nil {
			return "", fmt.Errorf("%w: %w", ErrIsolationNotEnforceable, err)
		}
	}

	if skill != nil {
		reqLevel := strings.TrimSpace(skill.Metadata["isolation"])
		if reqLevel != "" && core.IsolationLevel(reqLevel) != core.IsolationProcess {
			return "", fmt.Errorf("%w: skill %q requires %q isolation", ErrIsolationNotEnforceable, skill.Name, reqLevel)
		}
	}

	return core.IsolationProcess, nil
}

// ValidateScriptName checks that scriptName is a safe single path segment
// without traversal, path separators, or absolute prefixes.
func ValidateScriptName(scriptName string) error {
	if strings.TrimSpace(scriptName) == "" {
		return fmt.Errorf("%w: script name is empty", ErrUnsafeScript)
	}
	if filepath.IsAbs(scriptName) ||
		strings.ContainsAny(scriptName, `/\`) ||
		strings.ContainsRune(scriptName, 0) ||
		scriptName == "." ||
		scriptName == ".." ||
		filepath.Clean(scriptName) != scriptName {
		return fmt.Errorf("%w: invalid script name %q", ErrUnsafeScript, scriptName)
	}
	return nil
}

// ValidateScriptFile validates scriptName and inspects the script file under
// the skill's scripts directory, rejecting missing files, directories,
// symlinks, SUID/SGID files, world-writable files (on Unix), and path escapes.
func ValidateScriptFile(skill *Skill, scriptName string) (string, error) {
	if skill == nil {
		return "", fmt.Errorf("%w: skill is nil", ErrUnsafeScript)
	}
	if err := ValidateScriptName(scriptName); err != nil {
		return "", err
	}

	scriptsDir := filepath.Join(skill.BasePath, "scripts")
	absScriptsDir, err := filepath.Abs(scriptsDir)
	if err != nil {
		return "", fmt.Errorf("%w: resolve scripts directory: %w", ErrUnsafeScript, err)
	}

	scriptPath := skill.GetScriptPath(scriptName)
	absPath, err := filepath.Abs(scriptPath)
	if err != nil {
		return "", fmt.Errorf("%w: resolve script path: %w", ErrUnsafeScript, err)
	}
	if filepath.Dir(absPath) != absScriptsDir {
		return "", fmt.Errorf("%w: script %q escapes scripts directory", ErrUnsafeScript, scriptName)
	}

	info, err := os.Lstat(scriptPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("script %q not found: %w", scriptName, err)
		}
		return "", fmt.Errorf("%w: stat script %q: %w", ErrUnsafeScript, scriptName, err)
	}

	if err := validateScriptMode(scriptName, info); err != nil {
		return "", err
	}

	return absPath, nil
}

func validateScriptMode(scriptName string, info os.FileInfo) error {
	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: script %q is a symlink", ErrUnsafeScript, scriptName)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: script %q is a directory", ErrUnsafeScript, scriptName)
	}
	if mode&os.ModeSetuid != 0 {
		return fmt.Errorf("%w: script %q has setuid bit set", ErrUnsafeScript, scriptName)
	}
	if mode&os.ModeSetgid != 0 {
		return fmt.Errorf("%w: script %q has setgid bit set", ErrUnsafeScript, scriptName)
	}
	if !mode.IsRegular() {
		return fmt.Errorf("%w: script %q is not a regular file", ErrUnsafeScript, scriptName)
	}
	if runtime.GOOS != "windows" && mode.Perm()&0o002 != 0 {
		return fmt.Errorf("%w: script %q is world-writable", ErrUnsafeScript, scriptName)
	}
	return nil
}

// ParseAllowedTools parses a comma- and whitespace-delimited allowed-tools
// string, strips optional parenthesized filters, lowercases, and deduplicates
// entries while preserving order. Returns nil when empty.
func ParseAllowedTools(raw string) []string {
	tokens := splitAllowedTokens(raw)
	if len(tokens) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if idx := strings.IndexByte(tok, '('); idx >= 0 {
			tok = tok[:idx]
		}
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok == "" {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

func splitAllowedTokens(raw string) []string {
	var (
		tokens []string
		buf    strings.Builder
		depth  int
	)
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}

	for _, r := range raw {
		switch {
		case r == '(':
			depth++
			buf.WriteRune(r)
		case r == ')':
			if depth > 0 {
				depth--
			}
			buf.WriteRune(r)
		case depth == 0 && (r == ',' || unicode.IsSpace(r)):
			flush()
		default:
			buf.WriteRune(r)
		}
	}
	flush()
	return tokens
}

// CheckAllowedTools enforces skill allowed-tools and profile tool scope rules
// for the resolved interpreter program and script name.
func CheckAllowedTools(skill *Skill, profile *core.Profile, resolvedProgram, scriptName string) error {
	var skillTools []string
	if skill != nil && strings.TrimSpace(skill.AllowedTools) != "" {
		skillTools = ParseAllowedTools(skill.AllowedTools)
		if !isExecutionAllowed(skillTools, resolvedProgram, scriptName) {
			return fmt.Errorf("%w: program %q (script %q) not permitted by skill %q", ErrToolNotAllowed, resolvedProgram, scriptName, skill.Name)
		}
	}

	if profile != nil && profile.Scope != nil && len(profile.Scope.Tools) > 0 {
		if hasWildcardTool(profile.Scope.Tools) {
			return nil
		}
		if !isExecutionAllowed(profile.Scope.Tools, resolvedProgram, scriptName) {
			return fmt.Errorf("%w: program %q (script %q) not permitted by profile %q scope", ErrToolNotAllowed, resolvedProgram, scriptName, profile.ID)
		}
		for _, reqTool := range skillTools {
			if !toolAllowedByList(profile.Scope.Tools, reqTool) {
				return fmt.Errorf("%w: skill tool %q not permitted by profile %q scope", ErrToolNotAllowed, reqTool, profile.ID)
			}
		}
	}

	return nil
}

func hasWildcardTool(tools []string) bool {
	for _, t := range tools {
		if strings.TrimSpace(t) == wildcardTool {
			return true
		}
	}
	return false
}

func isExecutionAllowed(allowed []string, resolvedProgram, scriptName string) bool {
	prog := normalizeProgramName(resolvedProgram)
	scriptLower := strings.ToLower(strings.TrimSpace(scriptName))
	scriptCanon := canonicalToolName(scriptLower)

	for _, entry := range allowed {
		tok := canonicalToolName(entry)
		if tok == "" {
			continue
		}
		if tok == wildcardTool {
			return true
		}
		if prog != "" && tok == prog {
			return true
		}
		if scriptLower != "" && (tok == scriptLower || tok == scriptCanon) {
			return true
		}
	}
	return false
}

func toolAllowedByList(allowed []string, required string) bool {
	reqCanon := canonicalToolName(required)
	if reqCanon == "" {
		return false
	}
	for _, entry := range allowed {
		tok := canonicalToolName(entry)
		if tok == wildcardTool || tok == reqCanon {
			return true
		}
	}
	return false
}

func normalizeProgramName(resolvedProgram string) string {
	trimmed := strings.TrimSpace(resolvedProgram)
	if trimmed == "" {
		return ""
	}
	return canonicalToolName(filepath.Base(trimmed))
}

func canonicalToolName(name string) string {
	s := strings.TrimSpace(name)
	if idx := strings.IndexByte(s, '('); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".exe")
	switch s {
	case "sh", "bash":
		return "bash"
	case "python", "python3", "py":
		return "python"
	case "node":
		return "node"
	default:
		return s
	}
}

// RedactSecrets replaces every occurrence of non-empty secretValues in text
// with "[REDACTED]", processing longer secrets first to avoid partial leaks.
func RedactSecrets(text string, secretValues []string) string {
	if text == "" || len(secretValues) == 0 {
		return text
	}

	sorted := make([]string, 0, len(secretValues))
	for _, v := range secretValues {
		if v != "" {
			sorted = append(sorted, v)
		}
	}
	if len(sorted) == 0 {
		return text
	}

	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i]) > len(sorted[j])
	})

	out := text
	for _, v := range sorted {
		out = strings.ReplaceAll(out, v, redactedPlaceholder)
	}
	return out
}

type sanitizedExitError struct {
	msg string
	err *exec.ExitError
}

func (e *sanitizedExitError) Error() string {
	return e.msg
}

func (e *sanitizedExitError) Unwrap() error {
	return e.err
}

// SanitizeExecError scrubs secretValues from err while preserving
// *exec.ExitError and its exit status.
func SanitizeExecError(err error, secretValues []string) error {
	if err == nil {
		return nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		var stderr []byte
		if len(exitErr.Stderr) > 0 {
			stderr = []byte(RedactSecrets(string(exitErr.Stderr), secretValues))
		}
		sanitizedInner := &exec.ExitError{
			ProcessState: exitErr.ProcessState,
			Stderr:       stderr,
		}
		if err == exitErr {
			return sanitizedInner
		}
		return &sanitizedExitError{
			msg: RedactSecrets(err.Error(), secretValues),
			err: sanitizedInner,
		}
	}

	orig := err.Error()
	sanitized := RedactSecrets(orig, secretValues)
	if sanitized == orig {
		return err
	}
	return errors.New(sanitized)
}
