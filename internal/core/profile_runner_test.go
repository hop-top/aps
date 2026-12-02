package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestValidateRunner(t *testing.T) {
	cases := []struct {
		name    string
		runner  *RunnerConfig
		wantErr bool
	}{
		{
			name:    "nil runner is valid",
			runner:  nil,
			wantErr: false,
		},
		{
			name: "default empty prompt mode is valid",
			runner: &RunnerConfig{
				Command: []string{"claude", "-p"},
			},
			wantErr: false,
		},
		{
			name: "explicit arg prompt mode is valid",
			runner: &RunnerConfig{
				Command:    []string{"claude", "-p"},
				PromptMode: RunnerPromptModeArg,
			},
			wantErr: false,
		},
		{
			name: "stdin prompt mode is valid",
			runner: &RunnerConfig{
				Command:    []string{"codex", "exec"},
				PromptMode: RunnerPromptModeStdin,
			},
			wantErr: false,
		},
		{
			name: "empty command slice is rejected",
			runner: &RunnerConfig{
				Command: []string{},
			},
			wantErr: true,
		},
		{
			name: "nil command slice is rejected",
			runner: &RunnerConfig{
				PromptMode: RunnerPromptModeArg,
			},
			wantErr: true,
		},
		{
			name: "blank executable is rejected",
			runner: &RunnerConfig{
				Command: []string{"   ", "-p"},
			},
			wantErr: true,
		},
		{
			name: "unknown prompt mode is rejected",
			runner: &RunnerConfig{
				Command:    []string{"claude", "-p"},
				PromptMode: "file",
			},
			wantErr: true,
		},
		{
			name: "prompt mode is case sensitive",
			runner: &RunnerConfig{
				Command:    []string{"claude", "-p"},
				PromptMode: "STDIN",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &Profile{ID: "worker", Runner: tc.runner}
			err := p.ValidateRunner()
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestRunnerEffectivePromptMode(t *testing.T) {
	var nilRunner *RunnerConfig
	assert.Equal(t, RunnerPromptModeArg, nilRunner.EffectivePromptMode())
	assert.Equal(t, RunnerPromptModeArg, (&RunnerConfig{}).EffectivePromptMode())
	assert.Equal(t, RunnerPromptModeArg, (&RunnerConfig{PromptMode: RunnerPromptModeArg}).EffectivePromptMode())
	assert.Equal(t, RunnerPromptModeStdin, (&RunnerConfig{PromptMode: RunnerPromptModeStdin}).EffectivePromptMode())
}

func TestProfileRunner_YAMLAndJSONRoundTrip(t *testing.T) {
	in := &Profile{
		ID:          "coder",
		DisplayName: "Coder",
		Runner: &RunnerConfig{
			Command:    []string{"codex", "exec"},
			PromptMode: RunnerPromptModeStdin,
		},
	}

	yamlBytes, err := yaml.Marshal(in)
	require.NoError(t, err)
	assert.Contains(t, string(yamlBytes), "runner:")
	assert.Contains(t, string(yamlBytes), "prompt_mode: stdin")

	var fromYAML Profile
	require.NoError(t, yaml.Unmarshal(yamlBytes, &fromYAML))
	require.NotNil(t, fromYAML.Runner)
	assert.Equal(t, []string{"codex", "exec"}, fromYAML.Runner.Command)
	assert.Equal(t, RunnerPromptModeStdin, fromYAML.Runner.PromptMode)

	jsonBytes, err := json.Marshal(in)
	require.NoError(t, err)
	assert.Contains(t, string(jsonBytes), `"runner"`)
	assert.Contains(t, string(jsonBytes), `"prompt_mode":"stdin"`)

	var fromJSON Profile
	require.NoError(t, json.Unmarshal(jsonBytes, &fromJSON))
	require.NotNil(t, fromJSON.Runner)
	assert.Equal(t, []string{"codex", "exec"}, fromJSON.Runner.Command)
	assert.Equal(t, RunnerPromptModeStdin, fromJSON.Runner.PromptMode)
}

func TestProfileRunner_OmittedWhenNil(t *testing.T) {
	in := &Profile{ID: "plain", DisplayName: "Plain"}

	yamlBytes, err := yaml.Marshal(in)
	require.NoError(t, err)
	assert.NotContains(t, string(yamlBytes), "runner:")

	jsonBytes, err := json.Marshal(in)
	require.NoError(t, err)
	assert.NotContains(t, string(jsonBytes), `"runner"`)
}

func TestRunnerConfigJSONMatchesYAMLTags(t *testing.T) {
	typ := reflect.TypeOf(RunnerConfig{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.PkgPath != "" {
			continue
		}
		yamlName, yamlOmit, hasYAML := tagName(f, "yaml")
		require.True(t, hasYAML, "field %s missing yaml tag", f.Name)
		jsonName, jsonOmit, hasJSON := tagName(f, "json")
		require.True(t, hasJSON, "field %s missing json tag", f.Name)
		assert.Equal(t, yamlName, jsonName, "field %s json/yaml tag name mismatch", f.Name)
		assert.Equal(t, yamlOmit, jsonOmit, "field %s json/yaml omitempty mismatch", f.Name)
	}
}

func TestSaveAndCreateProfile_ValidateRunner(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)

	invalid := Profile{
		ID:          "bad-runner",
		DisplayName: "Bad Runner",
		Runner: &RunnerConfig{
			Command:    []string{"claude"},
			PromptMode: "bogus",
		},
	}

	err := SaveProfile(&invalid)
	require.Error(t, err)
	profilePath, pathErr := GetProfilePath("bad-runner")
	require.NoError(t, pathErr)
	_, statErr := os.Stat(profilePath)
	assert.True(t, os.IsNotExist(statErr), "SaveProfile must not write invalid runner to disk")

	err = CreateProfile("bad-create", Profile{
		DisplayName: "Bad Create",
		Runner: &RunnerConfig{
			Command: []string{},
		},
	})
	require.Error(t, err)
	createDir, dirErr := GetProfileDir("bad-create")
	require.NoError(t, dirErr)
	_, statErr = os.Stat(createDir)
	assert.True(t, os.IsNotExist(statErr), "CreateProfile must not create directory when runner is invalid")

	valid := Profile{
		DisplayName: "Good Runner",
		Runner: &RunnerConfig{
			Command:    []string{"claude", "-p"},
			PromptMode: RunnerPromptModeArg,
		},
	}
	require.NoError(t, CreateProfile("good-runner", valid))
	loaded, err := LoadProfile("good-runner")
	require.NoError(t, err)
	require.NotNil(t, loaded.Runner)
	assert.Equal(t, []string{"claude", "-p"}, loaded.Runner.Command)
	assert.Equal(t, RunnerPromptModeArg, loaded.Runner.PromptMode)
}

func TestLoadProfileFromPath_ToleratesInvalidRunner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	content := strings.Join([]string{
		"id: typo-runner",
		"display_name: Typo Runner",
		"runner:",
		"  command: []",
		"  prompt_mode: bogus",
		"",
	}, "\n")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	p, err := LoadProfileFromPath("typo-runner", path)
	require.NoError(t, err, "LoadProfileFromPath must remain read-tolerant for invalid runner")
	require.NotNil(t, p.Runner)
	assert.Equal(t, "bogus", p.Runner.PromptMode)
	require.Error(t, p.ValidateRunner())
}
