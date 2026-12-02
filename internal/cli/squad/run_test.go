package squad

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

func useRunTestEnv(t *testing.T) {
	t.Helper()
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))

	prev := defaultManager
	t.Cleanup(func() { defaultManager = prev })
	defaultManager = newManager()
}

func runSquadWithIn(t *testing.T, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()
	root := squadRoot()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	if stdin != nil {
		root.SetIn(stdin)
	}
	root.SetArgs(append([]string{"squad"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func createRunnerProfile(t *testing.T, id string, runner *core.RunnerConfig) {
	t.Helper()
	p := core.Profile{
		ID:          id,
		DisplayName: id,
		Runner:      runner,
	}
	if err := core.CreateProfile(id, p); err != nil {
		t.Fatalf("create profile %q: %v", id, err)
	}
}

func enableDryRun(t *testing.T) {
	t.Helper()
	v := viper.New()
	v.Set("kit.dry_run", true)
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })
}

func TestRunFlags_NoGlobalCollisions(t *testing.T) {
	cmd := newRunCmd()

	for _, forbidden := range []string{"dry-run", "format", "output", "profile"} {
		if f := cmd.LocalFlags().Lookup(forbidden); f != nil {
			t.Errorf("local flag --%s must not be registered (collides with root global)", forbidden)
		}
	}
	for _, short := range []string{"o", "p"} {
		if f := cmd.LocalFlags().ShorthandLookup(short); f != nil {
			t.Errorf("shorthand -%s must not be registered (collides with root global)", short)
		}
	}
	for _, want := range []string{"prompt", "members", "out", "concurrency", "env", "env-file"} {
		f := cmd.LocalFlags().Lookup(want)
		if f == nil {
			t.Errorf("expected local flag --%s to be registered", want)
			continue
		}
		if f.Shorthand != "" {
			t.Errorf("flag --%s should not have a shorthand, got -%s", want, f.Shorthand)
		}
	}
}

func TestSquadRun_ParallelThreeSeatsViaRunner(t *testing.T) {
	useRunTestEnv(t)

	createRunnerProfile(t, "alpha", &core.RunnerConfig{
		Command: []string{"sh", "-c", `in=$(cat); printf "SEAT=%s MODE=default ARG=%s IN=%s" "$APS_PROFILE_ID" "$1" "$in"`, "_"},
	})
	createRunnerProfile(t, "beta", &core.RunnerConfig{
		Command:    []string{"sh", "-c", `in=$(cat); printf "SEAT=%s MODE=arg ARG=%s IN=%s" "$APS_PROFILE_ID" "$1" "$in"`, "_"},
		PromptMode: core.RunnerPromptModeArg,
	})
	createRunnerProfile(t, "gamma", &core.RunnerConfig{
		Command:    []string{"sh", "-c", `in=$(cat); printf "SEAT=%s MODE=stdin ARGC=%d IN=%s" "$APS_PROFILE_ID" "$#" "$in"`, "_"},
		PromptMode: core.RunnerPromptModeStdin,
	})

	mustRun(t, "create", "Triad", "--type", "platform", "--domain", "review", "--members", "alpha,beta,gamma")

	out := mustRun(t, "run", "triad", "--prompt", "audit design", "--concurrency", "2", "--format", "json")
	var report squadRunReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	if report.Squad != "triad" || report.DryRun {
		t.Fatalf("unexpected report header: %+v", report)
	}
	if len(report.Results) != 3 {
		t.Fatalf("results len = %d, want 3", len(report.Results))
	}

	wantOrder := []string{"alpha", "beta", "gamma"}
	wantOut := []string{
		"SEAT=alpha MODE=default ARG=audit design IN=",
		"SEAT=beta MODE=arg ARG=audit design IN=",
		"SEAT=gamma MODE=stdin ARGC=0 IN=audit design",
	}
	for i, id := range wantOrder {
		res := report.Results[i]
		if res.ProfileID != id {
			t.Errorf("results[%d].profile_id = %q, want %q", i, res.ProfileID, id)
		}
		if res.ExitCode != 0 || res.Error != "" {
			t.Errorf("seat %s failed: exit=%d err=%q stderr=%q", id, res.ExitCode, res.Error, res.Stderr)
		}
		if res.Stdout != wantOut[i] {
			t.Errorf("seat %s stdout = %q, want %q", id, res.Stdout, wantOut[i])
		}
		if len(res.Command) == 0 {
			t.Errorf("seat %s missing command", id)
		}
	}
}

func TestSquadRun_ExplicitCommandAndCombinedPromptAndEnv(t *testing.T) {
	useRunTestEnv(t)

	createRunnerProfile(t, "alice", nil)
	createRunnerProfile(t, "bob", nil)
	mustRun(t, "create", "Pair", "--type", "stream-aligned", "--domain", "ops", "--members", "alice,bob")

	envFile := filepath.Join(t.TempDir(), "run.env")
	if err := os.WriteFile(envFile, []byte("FROM_FILE=fileval\nOVERRIDE_ME=fromfile\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := mustRun(
		t,
		"run", "pair",
		"--env-file", envFile,
		"--env", "OVERRIDE_ME=fromflag",
		"--prompt", "final-prompt",
		"--format", "json",
		"--",
		"sh", "-c", `printf "ID=%s FILE=%s OVR=%s A1=%s A2=%s" "$APS_PROFILE_ID" "$FROM_FILE" "$OVERRIDE_ME" "$1" "$2"`, "_", "first-arg",
	)

	var report squadRunReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	if len(report.Results) != 2 {
		t.Fatalf("results len = %d, want 2", len(report.Results))
	}
	for _, res := range report.Results {
		want := "ID=" + res.ProfileID + " FILE=fileval OVR=fromflag A1=first-arg A2=final-prompt"
		if res.Stdout != want {
			t.Errorf("seat %s stdout = %q, want %q", res.ProfileID, res.Stdout, want)
		}
	}
}

func TestSquadRun_PromptDashReadsStdinOnceForAllSeats(t *testing.T) {
	useRunTestEnv(t)

	createRunnerProfile(t, "s1", &core.RunnerConfig{
		Command:    []string{"sh", "-c", `printf "S1=%s:%s" "$APS_PROFILE_ID" "$1"`, "_"},
		PromptMode: core.RunnerPromptModeArg,
	})
	createRunnerProfile(t, "s2", &core.RunnerConfig{
		Command:    []string{"sh", "-c", `in=$(cat); printf "S2=%s:%s" "$APS_PROFILE_ID" "$in"`, "_"},
		PromptMode: core.RunnerPromptModeStdin,
	})
	createRunnerProfile(t, "s3", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "S3=%s:%s" "$APS_PROFILE_ID" "$1"`, "_"},
	})
	mustRun(t, "create", "Trio", "--type", "enabling", "--domain", "qa", "--members", "s1,s2,s3")

	out, errb, err := runSquadWithIn(t, strings.NewReader("shared stdin prompt"), "run", "trio", "--prompt", "-", "--format", "json")
	if err != nil {
		t.Fatalf("run --prompt -: %v\nstderr: %s", err, errb)
	}

	var report squadRunReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	want := []string{"S1=s1:shared stdin prompt", "S2=s2:shared stdin prompt", "S3=s3:shared stdin prompt"}
	for i, w := range want {
		if report.Results[i].Stdout != w {
			t.Errorf("results[%d].stdout = %q, want %q", i, report.Results[i].Stdout, w)
		}
	}
}

func TestSquadRun_MembersSubsetAndUsageErrors(t *testing.T) {
	useRunTestEnv(t)

	for _, id := range []string{"alice", "bob", "carol"} {
		createRunnerProfile(t, id, &core.RunnerConfig{
			Command: []string{"sh", "-c", `printf "%s:%s" "$APS_PROFILE_ID" "$1"`, "_"},
		})
	}
	mustRun(t, "create", "Team", "--type", "stream-aligned", "--domain", "core", "--members", "alice,bob,carol")

	// --members carol,alice should emit in squad order [alice, carol].
	out := mustRun(t, "run", "team", "--members", "carol,alice", "--prompt", "hi", "--format", "json")
	var report squadRunReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	if len(report.Results) != 2 || report.Results[0].ProfileID != "alice" || report.Results[1].ProfileID != "carol" {
		t.Fatalf("unexpected subset results: %+v", report.Results)
	}

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "unknown member",
			args: []string{"run", "team", "--members", "alice,nobody", "--prompt", "hi"},
		},
		{
			name: "negative concurrency",
			args: []string{"run", "team", "--concurrency", "-1", "--prompt", "hi"},
		},
		{
			name: "missing prompt and command",
			args: []string{"run", "team"},
		},
		{
			name: "empty prompt",
			args: []string{"run", "team", "--prompt", ""},
		},
		{
			name: "extra positional arg without dash",
			args: []string{"run", "team", "extra", "--prompt", "hi"},
		},
		{
			name: "extra positional arg before dash",
			args: []string{"run", "team", "extra", "--", "echo", "hi"},
		},
		{
			name: "missing squad before dash",
			args: []string{"run", "--", "echo", "hi"},
		},
		{
			name: "empty command after dash",
			args: []string{"run", "team", "--"},
		},
		{
			name: "invalid env override",
			args: []string{"run", "team", "--env", "NO_EQUALS", "--prompt", "hi"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runSquad(t, tc.args...)
			assertUsageExit2(t, err, tc.name)
		})
	}
}

func TestSquadRun_OutDirAndPathTraversalGuard(t *testing.T) {
	useRunTestEnv(t)

	createRunnerProfile(t, "alice", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "alice out\n"; printf "alice err\n" >&2`, "_"},
	})
	createRunnerProfile(t, "bob", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "bob out\n"`, "_"},
	})
	mustRun(t, "create", "Mixed", "--type", "platform", "--domain", "sec", "--members", "alice,../../escape,bob")

	base := t.TempDir()
	outDir := filepath.Join(base, "sub", "reports")

	out, _, err := runSquad(t, "run", "mixed", "--prompt", "go", "--out", outDir, "--format", "json")
	if err == nil {
		t.Fatal("expected non-zero error when squad contains invalid path-traversal member ID")
	}

	var report squadRunReport
	if uerr := json.Unmarshal([]byte(out), &report); uerr != nil {
		t.Fatalf("unmarshal json: %v\n%s", uerr, out)
	}
	if len(report.Results) != 3 {
		t.Fatalf("results len = %d, want 3", len(report.Results))
	}
	if report.Results[0].ProfileID != "alice" || report.Results[0].ExitCode != 0 {
		t.Errorf("alice result = %+v", report.Results[0])
	}
	if report.Results[1].ProfileID != "../../escape" || report.Results[1].ExitCode == 0 || report.Results[1].Error == "" {
		t.Errorf("traversal seat should fail cleanly: %+v", report.Results[1])
	}
	if report.Results[2].ProfileID != "bob" || report.Results[2].ExitCode != 0 {
		t.Errorf("bob result = %+v", report.Results[2])
	}

	aliceMD, err := os.ReadFile(filepath.Join(outDir, "alice.md"))
	if err != nil || string(aliceMD) != "alice out\n" {
		t.Errorf("alice.md = %q, err=%v", string(aliceMD), err)
	}
	aliceErr, err := os.ReadFile(filepath.Join(outDir, "alice.err"))
	if err != nil || string(aliceErr) != "alice err\n" {
		t.Errorf("alice.err = %q, err=%v", string(aliceErr), err)
	}
	bobMD, err := os.ReadFile(filepath.Join(outDir, "bob.md"))
	if err != nil || string(bobMD) != "bob out\n" {
		t.Errorf("bob.md = %q, err=%v", string(bobMD), err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "bob.err")); !os.IsNotExist(err) {
		t.Errorf("bob.err should not be created when stderr is empty: %v", err)
	}

	for _, escaped := range []string{
		filepath.Join(base, "escape.md"),
		filepath.Join(base, "escape.err"),
	} {
		if _, err := os.Stat(escaped); !os.IsNotExist(err) {
			t.Errorf("path-traversal member wrote outside outDir: %s", escaped)
		}
	}
}

func TestSquadRun_DryRunExecutesZeroSubprocesses(t *testing.T) {
	useRunTestEnv(t)

	marker := filepath.Join(t.TempDir(), "should-not-exist")
	outDir := filepath.Join(t.TempDir(), "never-created")

	createRunnerProfile(t, "canary", &core.RunnerConfig{
		Command: []string{"sh", "-c", `touch "$1"`, "_", marker},
	})
	mustRun(t, "create", "Dry", "--type", "platform", "--domain", "ops", "--members", "canary")

	enableDryRun(t)

	jsonOut := mustRun(t, "run", "dry", "--prompt", "preview", "--out", outDir, "--format", "json")
	var report squadRunReport
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("dry-run json: %v\n%s", err, jsonOut)
	}
	if !report.DryRun || report.Squad != "dry" || len(report.Results) != 1 {
		t.Fatalf("unexpected dry-run report: %+v", report)
	}
	if report.Results[0].ProfileID != "canary" || report.Results[0].ExitCode != 0 {
		t.Errorf("unexpected canary plan: %+v", report.Results[0])
	}
	if got := strings.Join(report.Results[0].Command, " "); !strings.Contains(got, "preview") {
		t.Errorf("planned command missing prompt: %q", got)
	}

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("dry-run executed subprocess (marker exists): %v", err)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Errorf("dry-run created --out directory: %v", err)
	}

	yamlOut := mustRun(t, "run", "dry", "--prompt", "preview", "--format", "yaml")
	var yReport squadRunReport
	if err := yaml.Unmarshal([]byte(yamlOut), &yReport); err != nil {
		t.Fatalf("dry-run yaml: %v\n%s", err, yamlOut)
	}
	if !yReport.DryRun || len(yReport.Results) != 1 || yReport.Results[0].ProfileID != "canary" {
		t.Errorf("unexpected dry-run yaml report: %+v", yReport)
	}

	textOut := mustRun(t, "run", "dry", "--prompt", "preview")
	for _, want := range []string{"# Squad Run (dry-run): dry", "## canary", "Command:", "preview"} {
		if !strings.Contains(textOut, want) {
			t.Errorf("dry-run text missing %q:\n%s", want, textOut)
		}
	}
}

func TestSquadRun_PartialFailuresAndFormats(t *testing.T) {
	useRunTestEnv(t)

	createRunnerProfile(t, "ok-one", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "ok-one output"`, "_"},
	})
	if err := core.CreateProfile("human-seat", core.Profile{
		ID:          "human-seat",
		DisplayName: "Human Seat",
		Type:        core.ProfileTypeHuman,
	}); err != nil {
		t.Fatalf("create human profile: %v", err)
	}
	createRunnerProfile(t, "no-runner", nil)
	createRunnerProfile(t, "fail-exit", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "partial-stdout"; printf "boom-stderr" >&2; exit 7`, "_"},
	})
	createRunnerProfile(t, "ok-two", &core.RunnerConfig{
		Command: []string{"sh", "-c", `printf "ok-two output"`, "_"},
	})

	members := "ok-one,missing-seat,human-seat,no-runner,fail-exit,ok-two"
	mustRun(t, "create", "Partial", "--type", "platform", "--domain", "ops", "--members", members)

	jsonOut, _, err := runSquad(t, "run", "partial", "--prompt", "check", "--format", "json")
	if err == nil {
		t.Fatal("expected non-zero error when seats fail")
	}

	var report squadRunReport
	if uerr := json.Unmarshal([]byte(jsonOut), &report); uerr != nil {
		t.Fatalf("unmarshal json: %v\n%s", uerr, jsonOut)
	}
	wantIDs := []string{"ok-one", "missing-seat", "human-seat", "no-runner", "fail-exit", "ok-two"}
	if len(report.Results) != len(wantIDs) {
		t.Fatalf("results len = %d, want %d", len(report.Results), len(wantIDs))
	}
	for i, id := range wantIDs {
		if report.Results[i].ProfileID != id {
			t.Errorf("results[%d].profile_id = %q, want %q", i, report.Results[i].ProfileID, id)
		}
	}

	if report.Results[0].ExitCode != 0 || report.Results[0].Stdout != "ok-one output" {
		t.Errorf("ok-one = %+v", report.Results[0])
	}
	if report.Results[1].ExitCode != 1 || report.Results[1].Error == "" {
		t.Errorf("missing-seat = %+v", report.Results[1])
	}
	if report.Results[2].ExitCode != 1 || !strings.Contains(report.Results[2].Error, "human") {
		t.Errorf("human-seat = %+v", report.Results[2])
	}
	if report.Results[3].ExitCode != 1 || !strings.Contains(report.Results[3].Error, "runner") {
		t.Errorf("no-runner = %+v", report.Results[3])
	}
	if report.Results[4].ExitCode != 7 || report.Results[4].Stdout != "partial-stdout" || report.Results[4].Stderr != "boom-stderr" {
		t.Errorf("fail-exit = %+v", report.Results[4])
	}
	if report.Results[5].ExitCode != 0 || report.Results[5].Stdout != "ok-two output" {
		t.Errorf("ok-two = %+v", report.Results[5])
	}

	// Verify YAML output round-trips with the same structure.
	yamlOut, _, yerr := runSquad(t, "run", "partial", "--prompt", "check", "--format", "yaml")
	if yerr == nil {
		t.Fatal("expected non-zero error for yaml partial failure")
	}
	var yReport squadRunReport
	if uerr := yaml.Unmarshal([]byte(yamlOut), &yReport); uerr != nil {
		t.Fatalf("unmarshal yaml: %v\n%s", uerr, yamlOut)
	}
	if len(yReport.Results) != len(wantIDs) || yReport.Results[4].ExitCode != 7 {
		t.Errorf("yaml report mismatch: %+v", yReport)
	}

	// Verify markdown text report includes all seats and failure formatting.
	textOut, _, terr := runSquad(t, "run", "partial", "--prompt", "check")
	if terr == nil {
		t.Fatal("expected non-zero error for text partial failure")
	}
	for _, want := range []string{
		"# Squad Run: partial",
		"## ok-one",
		"ok-one output",
		"## missing-seat",
		"## human-seat",
		"## no-runner",
		"## fail-exit",
		"_Seat failed (exit 7):_",
		"boom-stderr",
		"## ok-two",
		"ok-two output",
	} {
		if !strings.Contains(textOut, want) {
			t.Errorf("text report missing %q:\n%s", want, textOut)
		}
	}
}
