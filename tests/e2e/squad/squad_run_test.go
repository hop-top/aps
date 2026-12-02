package squad_e2e

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runAPSWithStdin(t *testing.T, home string, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(apsBinary, args...)

	override := map[string]bool{
		"HOME":            true,
		"USERPROFILE":     true,
		"XDG_DATA_HOME":   true,
		"XDG_CONFIG_HOME": true,
		"XDG_STATE_HOME":  true,
		"XDG_CACHE_HOME":  true,
		"APS_DATA_PATH":   true,
	}
	env := []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
	}
	for _, e := range os.Environ() {
		key := strings.SplitN(e, "=", 2)[0]
		if override[key] {
			continue
		}
		env = append(env, e)
	}
	cmd.Env = env
	cmd.Stdin = stdin

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func appendProfileYAML(t *testing.T, home, id, snippet string) {
	t.Helper()
	p := filepath.Join(home, ".local", "share", "aps", "profiles", id, "profile.yaml")
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open profile.yaml for %s: %v", id, err)
	}
	if _, err := f.WriteString("\n" + snippet + "\n"); err != nil {
		_ = f.Close()
		t.Fatalf("append profile.yaml for %s: %v", id, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close profile.yaml for %s: %v", id, err)
	}
}

type e2eSeatResult struct {
	ProfileID  string   `json:"profile_id"`
	Command    []string `json:"command"`
	ExitCode   int      `json:"exit_code"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	Error      string   `json:"error"`
	DurationMS int64    `json:"duration_ms"`
}

type e2eRunReport struct {
	Squad   string          `json:"squad"`
	DryRun  bool            `json:"dry_run"`
	Results []e2eSeatResult `json:"results"`
}

func TestSquadRun_FanoutRunnersDryRunPromptStdinAndGuards(t *testing.T) {
	t.Parallel()
	home := t.TempDir()

	for _, id := range []string{"alice", "bob", "carol"} {
		mustAPS(t, home, "profile", "create", id)
	}
	appendProfileYAML(t, home, "alice", `runner:
  command:
    - sh
    - -c
    - 'printf "ALICE:%s:%s" "$APS_PROFILE_ID" "$1"'
    - _
  prompt_mode: arg`)
	appendProfileYAML(t, home, "bob", `runner:
  command:
    - sh
    - -c
    - 'in=$(cat); printf "BOB:%s:%s" "$APS_PROFILE_ID" "$in"'
    - _
  prompt_mode: stdin`)
	appendProfileYAML(t, home, "carol", `runner:
  command:
    - sh
    - -c
    - 'printf "carol-out"; printf "carol-err" >&2; exit 3'
    - _`)

	mustAPS(t, home, "squad", "create", "Council",
		"--type", "platform",
		"--domain", "architecture",
		"--members", "alice,bob,carol,../../escape",
	)

	// Usage validation errors exit 2.
	_, _, err := runAPS(t, home, "squad", "run", "council")
	assertExitCode(t, err, 2, "missing prompt and command")

	_, _, err = runAPS(t, home, "squad", "run", "council", "--members", "alice,ghost", "--prompt", "hi")
	assertExitCode(t, err, 2, "unknown --members")

	_, _, err = runAPS(t, home, "squad", "run", "council", "--concurrency", "-2", "--prompt", "hi")
	assertExitCode(t, err, 2, "negative --concurrency")

	// Inherited kit --dry-run plans commands without creating --out.
	dryOutDir := filepath.Join(t.TempDir(), "dry-out")
	dryOut := mustAPS(t, home, "squad", "run", "council",
		"--members", "alice,bob",
		"--prompt", "plan check",
		"--out", dryOutDir,
		"--dry-run",
		"--format", "json",
	)
	var dryReport e2eRunReport
	mustJSON(t, dryOut, &dryReport)
	if !dryReport.DryRun || dryReport.Squad != "council" || len(dryReport.Results) != 2 {
		t.Fatalf("unexpected dry-run report: %+v", dryReport)
	}
	if _, statErr := os.Stat(dryOutDir); !os.IsNotExist(statErr) {
		t.Errorf("dry-run should not create --out dir: %v", statErr)
	}

	// --prompt - reads stdin once and delivers to both arg and stdin runners.
	outDir := filepath.Join(t.TempDir(), "out")
	stdinOut, stdinErr, err := runAPSWithStdin(t, home, strings.NewReader("shared stdin prompt"),
		"squad", "run", "council",
		"--members", "bob,alice",
		"--prompt", "-",
		"--out", outDir,
		"--format", "json",
	)
	if err != nil {
		t.Fatalf("squad run --prompt -: %v\nstderr: %s", err, stdinErr)
	}
	var stdinReport e2eRunReport
	mustJSON(t, stdinOut, &stdinReport)
	if len(stdinReport.Results) != 2 {
		t.Fatalf("stdin results len = %d, want 2", len(stdinReport.Results))
	}
	if stdinReport.Results[0].ProfileID != "alice" || stdinReport.Results[0].Stdout != "ALICE:alice:shared stdin prompt" {
		t.Errorf("alice result = %+v", stdinReport.Results[0])
	}
	if stdinReport.Results[1].ProfileID != "bob" || stdinReport.Results[1].Stdout != "BOB:bob:shared stdin prompt" {
		t.Errorf("bob result = %+v", stdinReport.Results[1])
	}
	if data, rerr := os.ReadFile(filepath.Join(outDir, "alice.md")); rerr != nil || string(data) != "ALICE:alice:shared stdin prompt" {
		t.Errorf("alice.md = %q, err=%v", string(data), rerr)
	}
	if data, rerr := os.ReadFile(filepath.Join(outDir, "bob.md")); rerr != nil || string(data) != "BOB:bob:shared stdin prompt" {
		t.Errorf("bob.md = %q, err=%v", string(data), rerr)
	}

	// Partial failure across full squad emits valid JSON, writes valid seats,
	// blocks path traversal, and exits non-zero.
	guardBase := t.TempDir()
	guardOut := filepath.Join(guardBase, "nested", "reports")
	partialOut, _, err := runAPS(t, home, "squad", "run", "council",
		"--prompt", "full check",
		"--out", guardOut,
		"--format", "json",
	)
	assertExitCode(t, err, 1, "partial squad failure")

	var partialReport e2eRunReport
	mustJSON(t, partialOut, &partialReport)
	if len(partialReport.Results) != 4 {
		t.Fatalf("partial results len = %d, want 4", len(partialReport.Results))
	}
	if partialReport.Results[2].ProfileID != "carol" || partialReport.Results[2].ExitCode != 3 {
		t.Errorf("carol result = %+v", partialReport.Results[2])
	}
	if partialReport.Results[3].ProfileID != "../../escape" || partialReport.Results[3].ExitCode == 0 {
		t.Errorf("traversal result = %+v", partialReport.Results[3])
	}
	if data, rerr := os.ReadFile(filepath.Join(guardOut, "carol.err")); rerr != nil || string(data) != "carol-err" {
		t.Errorf("carol.err = %q, err=%v", string(data), rerr)
	}
	if _, statErr := os.Stat(filepath.Join(guardBase, "escape.md")); !os.IsNotExist(statErr) {
		t.Errorf("path traversal wrote escape.md outside out dir: %v", statErr)
	}

	// Explicit -- <cmd> with --env runs under each targeted member's env.
	cmdOut := mustAPS(t, home, "squad", "run", "council",
		"--members", "alice,bob",
		"--env", "TAG=e2e",
		"--format", "json",
		"--",
		"sh", "-c", `printf "%s:%s" "$APS_PROFILE_ID" "$TAG"`,
	)
	var cmdReport e2eRunReport
	mustJSON(t, cmdOut, &cmdReport)
	if len(cmdReport.Results) != 2 ||
		cmdReport.Results[0].Stdout != "alice:e2e" ||
		cmdReport.Results[1].Stdout != "bob:e2e" {
		t.Errorf("explicit command results = %+v", cmdReport.Results)
	}
}
