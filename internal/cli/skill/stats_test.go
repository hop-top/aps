package skill

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/skills"
)

func execSkillStats(t *testing.T, args ...string) string {
	t.Helper()
	root := &cobra.Command{Use: "aps"}
	root.PersistentFlags().String("format", "table", "Output format")
	root.AddCommand(NewSkillCmd())

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"skill", "stats"}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("execute skill stats %v: %v", args, err)
	}
	return out.String()
}

func seedSkillTelemetry(t *testing.T, dataDir string) {
	t.Helper()
	t.Setenv("APS_DATA_PATH", dataDir)
	cfg := skills.DefaultConfig()
	tel, err := skills.NewTelemetry(&cfg.Telemetry)
	if err != nil {
		t.Fatalf("NewTelemetry: %v", err)
	}
	if err := tel.TrackInvocation("beta-skill", "cos", "", "cli", "process"); err != nil {
		t.Fatalf("TrackInvocation beta: %v", err)
	}
	if err := tel.TrackCompletion("beta-skill", "cos", "", "run.sh", 12, nil); err != nil {
		t.Fatalf("TrackCompletion beta: %v", err)
	}
	if err := tel.TrackInvocation("alpha-skill", "cos", "", "cli", "process"); err != nil {
		t.Fatalf("TrackInvocation alpha 1: %v", err)
	}
	if err := tel.TrackCompletion("alpha-skill", "cos", "", "ok.sh", 20, nil); err != nil {
		t.Fatalf("TrackCompletion alpha: %v", err)
	}
	if err := tel.TrackInvocation("alpha-skill", "cos", "", "cli", "process"); err != nil {
		t.Fatalf("TrackInvocation alpha 2: %v", err)
	}
	if err := tel.TrackFailure("alpha-skill", "cos", "", "bad.sh", 5, errors.New("exit status 1")); err != nil {
		t.Fatalf("TrackFailure alpha: %v", err)
	}
}

func TestSkillStats_JSONPopulated(t *testing.T) {
	seedSkillTelemetry(t, t.TempDir())

	out := execSkillStats(t, "--format", "json")
	if strings.Contains(out, "Total Invocations:") || strings.Contains(out, "By Skill:") {
		t.Fatalf("JSON output contains human framing:\n%s", out)
	}

	var doc struct {
		TotalInvocations int64 `json:"total_invocations"`
		TotalCompletions int64 `json:"total_completions"`
		TotalFailures    int64 `json:"total_failures"`
		BySkill          map[string]struct {
			Invocations       int64   `json:"invocations"`
			Completions       int64   `json:"completions"`
			Failures          int64   `json:"failures"`
			TotalDurationMs   int64   `json:"total_duration_ms"`
			SuccessRate       float64 `json:"success_rate"`
			AverageDurationMs float64 `json:"average_duration_ms"`
		} `json:"by_skill"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n---\n%s", err, out)
	}
	if doc.TotalInvocations != 3 || doc.TotalCompletions != 2 || doc.TotalFailures != 1 {
		t.Fatalf("totals = %+v, want 3/2/1", doc)
	}
	alpha, ok := doc.BySkill["alpha-skill"]
	if !ok {
		t.Fatalf("missing alpha-skill in by_skill: %+v", doc.BySkill)
	}
	if alpha.Invocations != 2 || alpha.Completions != 1 || alpha.Failures != 1 {
		t.Errorf("alpha counts = %+v, want 2/1/1", alpha)
	}
	if alpha.TotalDurationMs != 20 || alpha.SuccessRate != 0.5 || alpha.AverageDurationMs != 20 {
		t.Errorf("alpha metrics = %+v, want duration=20 rate=0.5 avg=20", alpha)
	}
}

func TestSkillStats_JSONEmptyStoreIsParseable(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())

	out := execSkillStats(t, "--format", "json")
	if strings.Contains(out, "No skill usage recorded yet.") {
		t.Fatalf("empty --format json emitted human prose:\n%s", out)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("empty store JSON not parseable: %v\n---\n%s", err, out)
	}
	if got := doc["total_invocations"]; got != float64(0) {
		t.Errorf("total_invocations = %v, want 0", got)
	}
	bySkill, ok := doc["by_skill"].(map[string]any)
	if !ok || len(bySkill) != 0 {
		t.Errorf("by_skill = %#v, want empty object {}", doc["by_skill"])
	}
}

func TestSkillStats_YAMLParseable(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		seedSkillTelemetry(t, t.TempDir())
		out := execSkillStats(t, "--format", "yaml")

		var doc map[string]any
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("stdout is not valid YAML: %v\n---\n%s", err, out)
		}
		if doc["total_invocations"] != 3 {
			t.Errorf("total_invocations = %v, want 3\n---\n%s", doc["total_invocations"], out)
		}
		bySkill, ok := doc["by_skill"].(map[string]any)
		if !ok {
			t.Fatalf("by_skill missing or wrong type: %#v\n---\n%s", doc["by_skill"], out)
		}
		alpha, ok := bySkill["alpha-skill"].(map[string]any)
		if !ok {
			t.Fatalf("alpha-skill missing in yaml by_skill: %#v", bySkill)
		}
		if _, exists := alpha["average_duration_ms"]; !exists {
			t.Errorf("yaml missing snake_case average_duration_ms key: %#v", alpha)
		}
	})

	t.Run("empty", func(t *testing.T) {
		t.Setenv("APS_DATA_PATH", t.TempDir())
		out := execSkillStats(t, "--format", "yaml")

		var doc map[string]any
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("empty yaml not parseable: %v\n---\n%s", err, out)
		}
		if doc["total_invocations"] != 0 {
			t.Errorf("total_invocations = %v, want 0", doc["total_invocations"])
		}
	})
}

func TestSkillStats_HumanPreservesOperatorView(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		t.Setenv("APS_DATA_PATH", t.TempDir())
		out := execSkillStats(t)
		if strings.TrimSpace(out) != "No skill usage recorded yet." {
			t.Fatalf("human empty output = %q, want %q", out, "No skill usage recorded yet.")
		}
	})

	t.Run("populated sorted", func(t *testing.T) {
		seedSkillTelemetry(t, t.TempDir())
		out := execSkillStats(t, "--format", "table")

		if !strings.Contains(out, "Total Invocations: 3") {
			t.Fatalf("human output missing total:\n%s", out)
		}
		alphaIdx := strings.Index(out, "  alpha-skill:")
		betaIdx := strings.Index(out, "  beta-skill:")
		if alphaIdx < 0 || betaIdx < 0 || alphaIdx > betaIdx {
			t.Fatalf("expected deterministic sorted skill order (alpha before beta):\n%s", out)
		}
	})
}
