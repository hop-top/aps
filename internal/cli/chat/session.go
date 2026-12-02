package chat

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"

	"github.com/google/uuid"
	"hop.top/aps/internal/core"
	coresession "hop.top/aps/internal/core/session"
)

const transcriptKey = "chat_transcript_json"

// sessionRegistry returns the session registry used by chat sessions.
// Tests may override it to inject an isolated per-test registry.
var sessionRegistry = coresession.GetRegistry

type chatSession struct {
	id        string
	profileID string
	messages  []Message
	registry  *coresession.SessionRegistry
}

func startOrAttachSession(profile *core.Profile, attachID string) (*chatSession, error) {
	registry := sessionRegistry()
	if attachID != "" {
		sess, err := registry.Get(attachID)
		if err != nil {
			return nil, fmt.Errorf("chat session not found: %w", err)
		}
		if string(sess.Type) != sessionType {
			return nil, fmt.Errorf("session %s is not a chat session", attachID)
		}
		messages, err := decodeMessages(sess.Environment[transcriptKey])
		if err != nil {
			return nil, fmt.Errorf("decode chat transcript: %w", err)
		}
		return &chatSession{id: sess.ID, profileID: sess.ProfileID, messages: messages, registry: registry}, nil
	}

	profileDir, err := core.GetProfileDir(profile.ID)
	if err != nil {
		return nil, err
	}
	id := newSessionID()
	info := &coresession.SessionInfo{
		ID:         id,
		ProfileID:  profile.ID,
		ProfileDir: profileDir,
		Command:    "aps chat",
		PID:        os.Getpid(),
		Status:     coresession.SessionActive,
		Type:       coresession.SessionType(sessionType),
		Environment: map[string]string{
			"chat_profile_id": profile.ID,
			transcriptKey:     "[]",
		},
	}
	if profile.Workspace != nil {
		info.WorkspaceID = profile.Workspace.Name
	}
	if err := registry.Register(info); err != nil {
		return nil, err
	}
	return &chatSession{id: id, profileID: profile.ID, registry: registry}, nil
}

func (s *chatSession) append(role, content string) error {
	s.messages = append(s.messages, Message{Role: role, Content: content})
	return s.persist()
}

func (s *chatSession) replaceLastAssistant(content string) error {
	if len(s.messages) == 0 || s.messages[len(s.messages)-1].Role != roleAssistant {
		s.messages = append(s.messages, Message{Role: roleAssistant, Content: content})
	} else {
		s.messages[len(s.messages)-1].Content = content
	}
	return s.persist()
}

func (s *chatSession) persist() error {
	raw, err := json.Marshal(s.messages)
	if err != nil {
		return err
	}
	registry := s.registry
	if registry == nil {
		registry = sessionRegistry()
	}
	if err := registry.UpdateSessionMetadata(s.id, map[string]string{
		transcriptKey:     string(raw),
		"chat_turn_count": strconv.Itoa(countUserTurns(s.messages)),
	}); err != nil {
		return fmt.Errorf("update chat session metadata: %w", err)
	}
	return nil
}

func decodeMessages(raw string) ([]Message, error) {
	if raw == "" {
		return nil, nil
	}
	var messages []Message
	if err := json.Unmarshal([]byte(raw), &messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func countUserTurns(messages []Message) int {
	n := 0
	for _, msg := range messages {
		if msg.Role == roleUser {
			n++
		}
	}
	return n
}

func newSessionID() string {
	return "chat-" + uuid.NewString()
}
