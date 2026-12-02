package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/core"
	corechat "hop.top/aps/internal/core/chat"
	coresession "hop.top/aps/internal/core/session"
	"hop.top/kit/go/console/progress"
)

type stubEngine struct {
	turnFn func(context.Context, TurnRequest) (TurnResponse, error)
}

func (s stubEngine) Turn(ctx context.Context, req TurnRequest) (TurnResponse, error) {
	return s.turnFn(ctx, req)
}

func (s stubEngine) StreamTurn(_ context.Context, _ TurnRequest) (<-chan StreamChunk, error) {
	return nil, errors.New("stream not implemented in stub")
}

// useIsolatedChatEnv configures a temporary APS_DATA_PATH and swaps both the
// session registry and engine factory for the duration of the test.
func useIsolatedChatEnv(t *testing.T) *coresession.SessionRegistry {
	t.Helper()
	t.Setenv("APS_DATA_PATH", t.TempDir())

	reg := coresession.NewForTesting()
	origRegistry := sessionRegistry
	origFactory := engineFactory
	sessionRegistry = func() *coresession.SessionRegistry { return reg }
	t.Cleanup(func() {
		sessionRegistry = origRegistry
		engineFactory = origFactory
		_ = reg.Close()
	})
	return reg
}

func createTestProfile(t *testing.T, id, displayName, tone string) *core.Profile {
	t.Helper()
	p := core.Profile{
		ID:          id,
		DisplayName: displayName,
		Persona: core.Persona{
			Tone: tone,
		},
	}
	requireNoError(t, core.CreateProfile(id, p))
	loaded, err := core.LoadProfile(id)
	requireNoError(t, err)
	return loaded
}

func TestNewSessionID_ConcurrentUniqueness(t *testing.T) {
	reg := useIsolatedChatEnv(t)

	const workers = 50
	ids := make([]string, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			id := newSessionID()
			ids[idx] = id
			errs[idx] = reg.RegisterWithContext(context.Background(), &coresession.SessionInfo{
				ID:        id,
				ProfileID: "p-concurrent",
				Command:   "aps chat",
				Status:    coresession.SessionActive,
				Type:      coresession.SessionTypeChat,
			})
		}(i)
	}
	wg.Wait()

	seen := make(map[string]struct{}, workers)
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("goroutine %d RegisterWithContext(%q) failed: %v", i, id, errs[i])
		}
		if !strings.HasPrefix(id, "chat-") {
			t.Errorf("id[%d] = %q, want chat- prefix", i, id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate session ID minted: %q", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != workers {
		t.Fatalf("unique IDs = %d, want %d", len(seen), workers)
	}
}

func TestRunParallelOnce_IsolatedSessionsAndConcurrentExecution(t *testing.T) {
	reg := useIsolatedChatEnv(t)
	profiles := []*core.Profile{
		createTestProfile(t, "alpha", "Alpha Architect", "analytical"),
		createTestProfile(t, "beta", "Beta Reviewer", "skeptical"),
		createTestProfile(t, "gamma", "Gamma Builder", "pragmatic"),
	}

	var (
		mu             sync.Mutex
		seenPrompts    = make(map[string]string, len(profiles))
		seenHistories  = make(map[string]int, len(profiles))
		seenSessionIDs = make(map[string]string, len(profiles))
		arrived        = make(chan struct{}, len(profiles))
		release        = make(chan struct{})
	)

	go func() {
		for range len(profiles) {
			select {
			case <-arrived:
			case <-time.After(2 * time.Second):
				return
			}
		}
		close(release)
	}()

	engineFactory = func(_ context.Context, profile *core.Profile, _ Options, systemPrompt string) (CoreEngine, error) {
		mu.Lock()
		seenPrompts[profile.ID] = systemPrompt
		mu.Unlock()
		return stubEngine{
			turnFn: func(_ context.Context, req TurnRequest) (TurnResponse, error) {
				arrived <- struct{}{}
				select {
				case <-release:
				case <-time.After(2 * time.Second):
					return TurnResponse{}, errors.New("seats did not execute concurrently")
				}

				mu.Lock()
				seenHistories[req.ProfileID] = len(req.History)
				seenSessionIDs[req.ProfileID] = req.SessionID
				mu.Unlock()

				return TurnResponse{Message: Message{
					Role:    roleAssistant,
					Content: "verdict from " + req.ProfileID,
				}}, nil
			},
		}, nil
	}

	var pbuf bytes.Buffer
	ctx := progress.WithReporter(context.Background(), progress.JSONL(&pbuf))

	cmd := NewCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetContext(ctx)

	err := runParallelOnce(cmd, profiles, Options{
		Squad:    "council",
		Once:     "evaluate design",
		Parallel: true,
	})
	requireNoError(t, err)

	distinctSessions := make(map[string]struct{}, len(profiles))
	for _, p := range profiles {
		wantSystem := corechat.RenderSystemPrompt(p)
		if got := seenPrompts[p.ID]; got != wantSystem {
			t.Errorf("systemPrompt[%s] = %q, want %q", p.ID, got, wantSystem)
		}
		for _, other := range profiles {
			if other.ID != p.ID && strings.Contains(seenPrompts[p.ID], other.DisplayName) {
				t.Errorf("seat %s system prompt leaked sibling %s: %q", p.ID, other.ID, seenPrompts[p.ID])
			}
		}
		if histLen := seenHistories[p.ID]; histLen != 0 {
			t.Errorf("seat %s received non-empty prior history of length %d", p.ID, histLen)
		}
		sid := seenSessionIDs[p.ID]
		if !strings.HasPrefix(sid, "chat-") {
			t.Errorf("seat %s session_id = %q, want chat- prefix", p.ID, sid)
		}
		if _, dup := distinctSessions[sid]; dup {
			t.Errorf("duplicate session_id across seats: %q", sid)
		}
		distinctSessions[sid] = struct{}{}

		stored, getErr := reg.Get(sid)
		requireNoError(t, getErr)
		if stored.ProfileID != p.ID {
			t.Errorf("stored session %s profile = %q, want %q", sid, stored.ProfileID, p.ID)
		}
		if stored.Environment["chat_turn_count"] != "1" {
			t.Errorf("stored session %s turn_count = %q, want 1", sid, stored.Environment["chat_turn_count"])
		}
		if !strings.Contains(stored.Environment[transcriptKey], "verdict from "+p.ID) {
			t.Errorf("stored transcript for %s missing own verdict: %q", p.ID, stored.Environment[transcriptKey])
		}
	}

	if gotProgress := pbuf.String(); !strings.Contains(gotProgress, `"phase":"turn"`) {
		t.Errorf("expected progress events, got %q", gotProgress)
	}
}

func TestRunParallelOnce_DeterministicOrderingAndFormats(t *testing.T) {
	useIsolatedChatEnv(t)
	createTestProfile(t, "first", "First", "calm")
	createTestProfile(t, "second", "Second", "sharp")
	createTestProfile(t, "third", "Third", "bold")
	createTestSquad(t, "council", "Council", []string{"first", "second", "third"})

	delays := map[string]time.Duration{
		"first":  40 * time.Millisecond,
		"second": 20 * time.Millisecond,
		"third":  0,
	}

	engineFactory = func(_ context.Context, profile *core.Profile, _ Options, _ string) (CoreEngine, error) {
		delay := delays[profile.ID]
		return stubEngine{
			turnFn: func(_ context.Context, req TurnRequest) (TurnResponse, error) {
				if delay > 0 {
					time.Sleep(delay)
				}
				return TurnResponse{Message: Message{
					Role:    roleAssistant,
					Content: "answer from " + req.ProfileID,
				}}, nil
			},
		}, nil
	}

	t.Run("text format preserves member order", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "--squad", "council", "--parallel", "--once", "choose", "--format", "text"})
		requireNoError(t, root.Execute())

		got := out.String()
		want := "## first\n\nanswer from first\n\n## second\n\nanswer from second\n\n## third\n\nanswer from third\n"
		if got != want {
			t.Fatalf("text output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("json format with squad", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "--squad", "council", "--parallel", "--once", "choose", "--format", "json"})
		requireNoError(t, root.Execute())

		var raw map[string]any
		requireNoError(t, json.Unmarshal(out.Bytes(), &raw))
		if raw["squad"] != "council" {
			t.Errorf("squad = %v, want council", raw["squad"])
		}
		if raw["prompt"] != "choose" {
			t.Errorf("prompt = %v, want choose", raw["prompt"])
		}

		var decoded parallelReport
		requireNoError(t, json.Unmarshal(out.Bytes(), &decoded))
		if len(decoded.Results) != 3 {
			t.Fatalf("len(results) = %d, want 3", len(decoded.Results))
		}
		wantOrder := []string{"first", "second", "third"}
		for i, wantID := range wantOrder {
			r := decoded.Results[i]
			if r.ProfileID != wantID {
				t.Errorf("results[%d].profile_id = %q, want %q", i, r.ProfileID, wantID)
			}
			if r.Content != "answer from "+wantID {
				t.Errorf("results[%d].content = %q, want %q", i, r.Content, "answer from "+wantID)
			}
			if !strings.HasPrefix(r.SessionID, "chat-") {
				t.Errorf("results[%d].session_id = %q, want chat- prefix", i, r.SessionID)
			}
			if r.Error != "" {
				t.Errorf("results[%d].error = %q, want empty", i, r.Error)
			}
		}
		if strings.Contains(out.String(), `"error"`) {
			t.Errorf("expected error field omitted on succeeding seats, got:\n%s", out.String())
		}
	})

	t.Run("json format omits empty squad when positional plus invite used", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "first", "--invite", "second", "--parallel", "--once", "ping", "--format", "json"})
		requireNoError(t, root.Execute())

		var raw map[string]any
		requireNoError(t, json.Unmarshal(out.Bytes(), &raw))
		if _, hasSquad := raw["squad"]; hasSquad {
			t.Errorf("expected squad omitted when --squad unset, got %v", raw["squad"])
		}
	})

	t.Run("yaml format preserves schema and order", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "--squad", "council", "--parallel", "--once", "choose", "--format", "yaml"})
		requireNoError(t, root.Execute())

		var decoded parallelReport
		requireNoError(t, yaml.Unmarshal(out.Bytes(), &decoded))
		if decoded.Squad != "council" || decoded.Prompt != "choose" {
			t.Fatalf("yaml header mismatch: %+v", decoded)
		}
		if len(decoded.Results) != 3 {
			t.Fatalf("yaml len(results) = %d, want 3", len(decoded.Results))
		}
		for i, wantID := range []string{"first", "second", "third"} {
			if decoded.Results[i].ProfileID != wantID {
				t.Errorf("yaml results[%d].profile_id = %q, want %q", i, decoded.Results[i].ProfileID, wantID)
			}
		}
	})
}

func TestRunParallelOnce_PartialFailurePrintsAllSeatsAndReturnsError(t *testing.T) {
	useIsolatedChatEnv(t)
	createTestProfile(t, "alpha", "Alpha", "calm")
	createTestProfile(t, "beta", "Beta", "direct")
	createTestProfile(t, "gamma", "Gamma", "bold")
	createTestSquad(t, "council", "Council", []string{"alpha", "beta", "gamma"})

	boom := errors.New("upstream rate limited")
	engineFactory = func(_ context.Context, _ *core.Profile, _ Options, _ string) (CoreEngine, error) {
		return stubEngine{
			turnFn: func(_ context.Context, req TurnRequest) (TurnResponse, error) {
				if req.ProfileID == "beta" {
					return TurnResponse{}, boom
				}
				return TurnResponse{Message: Message{
					Role:    roleAssistant,
					Content: "ok from " + req.ProfileID,
				}}, nil
			},
		}, nil
	}

	t.Run("text mode prints all seats and returns error", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "--squad", "council", "--parallel", "--once", "check"})

		err := root.Execute()
		if err == nil {
			t.Fatal("expected error when one seat fails, got nil")
		}
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap seat failure %v", err, boom)
		}

		want := "## alpha\n\nok from alpha\n\n## beta\n\nerror: upstream rate limited\n\n## gamma\n\nok from gamma\n"
		if out.String() != want {
			t.Fatalf("text output mismatch:\ngot:\n%s\nwant:\n%s", out.String(), want)
		}
	})

	t.Run("json mode prints all seats including error and returns error", func(t *testing.T) {
		root := newTestChatRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{"chat", "--squad", "council", "--parallel", "--once", "check", "--format", "json"})

		err := root.Execute()
		if err == nil {
			t.Fatal("expected error when one seat fails, got nil")
		}
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap seat failure %v", err, boom)
		}

		var decoded parallelReport
		requireNoError(t, json.Unmarshal(out.Bytes(), &decoded))
		if len(decoded.Results) != 3 {
			t.Fatalf("len(results) = %d, want 3", len(decoded.Results))
		}
		if decoded.Results[0].ProfileID != "alpha" || decoded.Results[0].Content != "ok from alpha" || decoded.Results[0].Error != "" {
			t.Errorf("alpha result unexpected: %+v", decoded.Results[0])
		}
		if decoded.Results[1].ProfileID != "beta" || decoded.Results[1].Error != "upstream rate limited" {
			t.Errorf("beta result unexpected: %+v", decoded.Results[1])
		}
		if decoded.Results[2].ProfileID != "gamma" || decoded.Results[2].Content != "ok from gamma" || decoded.Results[2].Error != "" {
			t.Errorf("gamma result unexpected: %+v", decoded.Results[2])
		}
	})
}
