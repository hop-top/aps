package chat

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"hop.top/aps/internal/core"
	coresquad "hop.top/aps/internal/core/squad"
	"hop.top/kit/go/console/output"
)

func TestNewCommandRegistersSamplingFlags(t *testing.T) {
	cmd := NewCommand()
	for _, name := range []string{"temperature", "max-tokens", "effort", "verbosity"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("flag --%s not registered", name)
		}
	}
}

func TestNewCommandRegistersSquadAndParallelFlags(t *testing.T) {
	cmd := NewCommand()
	for _, name := range []string{"squad", "parallel"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("flag --%s not registered", name)
		}
	}
	if cmd.Use != "chat [profile-id]" {
		t.Fatalf("Use = %q, want %q", cmd.Use, "chat [profile-id]")
	}
	if err := cmd.Args(cmd, nil); err != nil {
		t.Fatalf("expected 0 args to be accepted by Args validator, got %v", err)
	}
	if err := cmd.Args(cmd, []string{"alice"}); err != nil {
		t.Fatalf("expected 1 arg to be accepted by Args validator, got %v", err)
	}
	if err := cmd.Args(cmd, []string{"alice", "bob"}); err == nil {
		t.Fatal("expected 2 args to be rejected by Args validator")
	}
}

func TestValidateUsageErrorsExitCode2(t *testing.T) {
	useIsolatedChatEnv(t)
	createTestSquad(t, "empty-squad", "Empty Squad", nil)
	createTestSquad(t, "council", "Council", []string{"alpha", "beta"})

	tests := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{
			name:    "neither profile nor squad",
			args:    []string{"chat"},
			wantSub: "profile ID or --squad",
		},
		{
			name:    "empty squad with no other profiles",
			args:    []string{"chat", "--squad", "empty-squad", "--once", "hello"},
			wantSub: "has no members",
		},
		{
			name:    "parallel without once",
			args:    []string{"chat", "--squad", "council", "--parallel"},
			wantSub: "--parallel requires --once",
		},
		{
			name:    "parallel combined with attach",
			args:    []string{"chat", "--squad", "council", "--parallel", "--once", "hello", "--attach", "chat-123"},
			wantSub: "--parallel cannot be combined with --attach",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newTestChatRoot()
			var out, errBuf bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&errBuf)
			root.SetArgs(tt.args)

			err := root.Execute()
			if err == nil {
				t.Fatalf("expected usage error for %v, got nil", tt.args)
			}
			var outErr *output.Error
			if !errors.As(err, &outErr) {
				t.Fatalf("expected *output.Error, got %T: %v", err, err)
			}
			if outErr.Code != output.CodeUsage {
				t.Errorf("Code = %q, want %q", outErr.Code, output.CodeUsage)
			}
			if outErr.ExitCode != 2 {
				t.Errorf("ExitCode = %d, want 2", outErr.ExitCode)
			}
			if !strings.Contains(outErr.Message, tt.wantSub) {
				t.Errorf("Message = %q, want substring %q", outErr.Message, tt.wantSub)
			}
		})
	}
}

func TestResolveChatParticipants_SquadOnlyAndDeduplication(t *testing.T) {
	useIsolatedChatEnv(t)
	createTestSquad(t, "council", "Council", []string{"alpha", "beta", "gamma"})

	t.Run("squad only without positional profile", func(t *testing.T) {
		got, err := resolveChatParticipants("", Options{Squad: "council"})
		requireNoError(t, err)
		want := []string{"alpha", "beta", "gamma"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("resolveChatParticipants = %#v, want %#v", got, want)
		}
	})

	t.Run("positional first then squad then invites deduplicated", func(t *testing.T) {
		got, err := resolveChatParticipants("lead", Options{
			Squad:  "council",
			Invite: []string{"beta,delta", "aps://profile/lead", "epsilon"},
		})
		requireNoError(t, err)
		want := []string{"lead", "alpha", "beta", "gamma", "delta", "epsilon"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("resolveChatParticipants = %#v, want %#v", got, want)
		}
	})

	t.Run("positional overlapping squad member stays first", func(t *testing.T) {
		got, err := resolveChatParticipants("beta", Options{
			Squad:  "council",
			Invite: []string{"alpha", "zeta"},
		})
		requireNoError(t, err)
		want := []string{"beta", "alpha", "gamma", "zeta"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("resolveChatParticipants = %#v, want %#v", got, want)
		}
	})
}

func TestSquadWithoutPositionalRunsThroughCommand(t *testing.T) {
	useIsolatedChatEnv(t)
	createTestProfile(t, "alpha", "Alpha", "analytical")
	createTestProfile(t, "beta", "Beta", "direct")
	createTestSquad(t, "council", "Council", []string{"alpha", "beta"})

	var seenProfiles []string
	engineFactory = func(_ context.Context, profile *core.Profile, _ Options, _ string) (CoreEngine, error) {
		seenProfiles = append(seenProfiles, profile.ID)
		return stubEngine{
			turnFn: func(_ context.Context, req TurnRequest) (TurnResponse, error) {
				return TurnResponse{Message: Message{
					Role:    roleAssistant,
					Content: "reply from " + req.ProfileID,
				}}, nil
			},
		}, nil
	}

	root := newTestChatRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"chat", "--squad", "council", "--once", "hello squad"})

	requireNoError(t, root.Execute())
	if !reflect.DeepEqual(seenProfiles, []string{"alpha"}) {
		t.Fatalf("sequential squad mode active profile = %#v, want [alpha]", seenProfiles)
	}
	if !strings.Contains(out.String(), "reply from alpha") {
		t.Fatalf("stdout = %q, want reply from alpha", out.String())
	}
}

func TestApplySamplingOverridesUnsetMeansNoOverride(t *testing.T) {
	flags := pflag.NewFlagSet("chat", pflag.ContinueOnError)
	var temperature float64
	var maxTokens int
	flags.Float64Var(&temperature, "temperature", 0, "")
	flags.IntVar(&maxTokens, "max-tokens", 0, "")
	requireNoError(t, flags.Parse(nil))

	var opts Options
	applySamplingOverrides(flags, &opts, &temperature, &maxTokens)
	if opts.Temperature != nil {
		t.Fatalf("Temperature = %v, want nil when flag unset", *opts.Temperature)
	}
	if opts.MaxTokens != nil {
		t.Fatalf("MaxTokens = %v, want nil when flag unset", *opts.MaxTokens)
	}
}

func TestApplySamplingOverridesExplicitZeroOverrides(t *testing.T) {
	flags := pflag.NewFlagSet("chat", pflag.ContinueOnError)
	var temperature float64
	var maxTokens int
	flags.Float64Var(&temperature, "temperature", 0, "")
	flags.IntVar(&maxTokens, "max-tokens", 0, "")
	requireNoError(t, flags.Parse([]string{"--temperature", "0", "--max-tokens", "256"}))

	var opts Options
	applySamplingOverrides(flags, &opts, &temperature, &maxTokens)
	if opts.Temperature == nil || *opts.Temperature != 0 {
		t.Fatalf("Temperature = %v, want explicit 0", opts.Temperature)
	}
	if opts.MaxTokens == nil || *opts.MaxTokens != 256 {
		t.Fatalf("MaxTokens = %v, want 256", opts.MaxTokens)
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func newTestChatRoot() *cobra.Command {
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "output format")
	root.AddCommand(NewCommand())
	return root
}

func createTestSquad(t *testing.T, id, name string, members []string) {
	t.Helper()
	err := coresquad.NewDefaultManager().Create(coresquad.Squad{
		ID:      id,
		Name:    name,
		Type:    coresquad.SquadTypeEnabling,
		Domain:  "testing",
		Members: members,
	})
	requireNoError(t, err)
}

func TestResolveChatParticipants_ComposedAndSubSquad(t *testing.T) {
	useIsolatedChatEnv(t)
	mgr := coresquad.NewDefaultManager()
	requireNoError(t, mgr.Create(coresquad.Squad{
		ID: "eng", Name: "Eng", Type: coresquad.SquadTypeStream, Domain: "eng",
		Members: []string{"alice", "bob", "carol"},
	}))
	requireNoError(t, mgr.Create(coresquad.Squad{
		ID: "exec", Name: "Exec", Type: coresquad.SquadTypeStream, Domain: "org",
		Members: []string{"ceo"},
		SubSquads: []coresquad.Squad{
			{ID: "pod", Name: "Pod", Type: coresquad.SquadTypeStream, Domain: "pod", Members: []string{"dana"}},
		},
		SquadRefs: []coresquad.SquadRef{
			{Squad: "eng", Include: []string{"carol", "alice"}},
		},
	}))

	gotParent, err := resolveChatParticipants("", Options{Squad: "exec"})
	requireNoError(t, err)
	wantParent := []string{"ceo", "dana", "carol", "alice"}
	if !reflect.DeepEqual(gotParent, wantParent) {
		t.Fatalf("exec participants = %v, want %v", gotParent, wantParent)
	}

	gotSub, err := resolveChatParticipants("", Options{Squad: "exec/pod"})
	requireNoError(t, err)
	if !reflect.DeepEqual(gotSub, []string{"dana"}) {
		t.Fatalf("exec/pod participants = %v, want [dana]", gotSub)
	}
}
