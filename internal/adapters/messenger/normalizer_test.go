package messenger

import (
	"testing"

	msgtypes "hop.top/aps/internal/core/messenger"
)

func TestNormalizer_NormalizeGitHub(t *testing.T) {
	n := NewNormalizer()

	tests := []struct {
		name    string
		raw     map[string]any
		wantErr bool
		check   func(t *testing.T, msg *msgtypes.NormalizedMessage)
	}{
		{
			name: "issue opened event",
			raw: map[string]any{
				"action": "opened",
				"sender": map[string]any{
					"login": "octocat",
					"id":    float64(1),
				},
				"repository": map[string]any{
					"full_name": "octocat/hello-world",
					"name":      "hello-world",
				},
				"issue": map[string]any{
					"number": float64(42),
					"title":  "Found a bug",
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Platform != "github" {
					t.Errorf("platform = %q, want %q", msg.Platform, "github")
				}
				if msg.Sender.ID != "1" {
					t.Errorf("sender.ID = %q, want %q", msg.Sender.ID, "1")
				}
				if msg.Sender.Name != "octocat" {
					t.Errorf("sender.Name = %q, want %q", msg.Sender.Name, "octocat")
				}
				if msg.Sender.PlatformHandle != "octocat" {
					t.Errorf("sender.PlatformHandle = %q, want %q", msg.Sender.PlatformHandle, "octocat")
				}
				if msg.Channel.ID != "octocat/hello-world" {
					t.Errorf("channel.ID = %q, want %q", msg.Channel.ID, "octocat/hello-world")
				}
				if msg.Channel.Name != "hello-world" {
					t.Errorf("channel.Name = %q, want %q", msg.Channel.Name, "hello-world")
				}
				if msg.Channel.Type != "topic" {
					t.Errorf("channel.Type = %q, want %q", msg.Channel.Type, "topic")
				}
				if msg.Text != "[opened] Found a bug" {
					t.Errorf("text = %q, want %q", msg.Text, "[opened] Found a bug")
				}
				if msg.Thread == nil {
					t.Fatal("thread should not be nil for issue event")
				}
				if msg.Thread.ID != "42" {
					t.Errorf("thread.ID = %q, want %q", msg.Thread.ID, "42")
				}
				if msg.Thread.Type != "issue" {
					t.Errorf("thread.Type = %q, want %q", msg.Thread.Type, "issue")
				}
			},
		},
		{
			name: "pull request opened event",
			raw: map[string]any{
				"action": "opened",
				"sender": map[string]any{
					"login": "dev1",
					"id":    float64(99),
				},
				"repository": map[string]any{
					"full_name": "org/repo",
					"name":      "repo",
				},
				"pull_request": map[string]any{
					"number": float64(10),
					"title":  "Add feature X",
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Text != "[opened] Add feature X" {
					t.Errorf("text = %q, want %q", msg.Text, "[opened] Add feature X")
				}
				if msg.Thread == nil {
					t.Fatal("thread should not be nil for PR event")
				}
				if msg.Thread.ID != "10" {
					t.Errorf("thread.ID = %q, want %q", msg.Thread.ID, "10")
				}
			},
		},
		{
			name: "comment event extracts body",
			raw: map[string]any{
				"action": "created",
				"sender": map[string]any{
					"login": "reviewer",
					"id":    float64(55),
				},
				"repository": map[string]any{
					"full_name": "org/repo",
					"name":      "repo",
				},
				"comment": map[string]any{
					"body": "Looks good to me!",
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Text != "Looks good to me!" {
					t.Errorf("text = %q, want %q", msg.Text, "Looks good to me!")
				}
			},
		},
		{
			name: "sender without numeric id uses login",
			raw: map[string]any{
				"action": "pushed",
				"sender": map[string]any{
					"login": "bot-user",
				},
				"repository": map[string]any{
					"full_name": "org/repo",
					"name":      "repo",
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Sender.ID != "bot-user" {
					t.Errorf("sender.ID = %q, want %q (login fallback)", msg.Sender.ID, "bot-user")
				}
			},
		},
		{
			name: "organization-level event without repository",
			raw: map[string]any{
				"action": "member_added",
				"sender": map[string]any{
					"login": "admin",
					"id":    float64(1),
				},
				"organization": map[string]any{
					"login": "myorg",
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Channel.ID != "myorg" {
					t.Errorf("channel.ID = %q, want %q", msg.Channel.ID, "myorg")
				}
			},
		},
		{
			name:    "missing sender",
			raw:     map[string]any{"action": "opened"},
			wantErr: true,
		},
		{
			name: "missing repository and organization",
			raw: map[string]any{
				"action": "something",
				"sender": map[string]any{
					"login": "user",
					"id":    float64(1),
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := n.Normalize("github", tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if msg.ID == "" {
				t.Error("message ID should not be empty")
			}
			tt.check(t, msg)
		})
	}
}

func TestNormalizer_NormalizeEmail(t *testing.T) {
	n := NewNormalizer()

	tests := []struct {
		name    string
		raw     map[string]any
		wantErr bool
		check   func(t *testing.T, msg *msgtypes.NormalizedMessage)
	}{
		{
			name: "typical email",
			raw: map[string]any{
				"from":    "alice@example.com",
				"to":      "bob@example.com",
				"subject": "Meeting Notes",
				"body":    "Here are the meeting notes.",
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Platform != "email" {
					t.Errorf("platform = %q, want %q", msg.Platform, "email")
				}
				if msg.Sender.ID != "alice@example.com" {
					t.Errorf("sender.ID = %q, want %q", msg.Sender.ID, "alice@example.com")
				}
				if msg.Sender.Name != "alice@example.com" {
					t.Errorf("sender.Name = %q, want %q", msg.Sender.Name, "alice@example.com")
				}
				if msg.Channel.ID != "bob@example.com" {
					t.Errorf("channel.ID = %q, want %q", msg.Channel.ID, "bob@example.com")
				}
				if msg.Channel.Type != "direct" {
					t.Errorf("channel.Type = %q, want %q", msg.Channel.Type, "direct")
				}
				if msg.Text != "Here are the meeting notes." {
					t.Errorf("text = %q, want %q", msg.Text, "Here are the meeting notes.")
				}
				if msg.Thread == nil {
					t.Fatal("thread should not be nil when subject is set")
				}
				if msg.Thread.ID != "Meeting Notes" {
					t.Errorf("thread.ID = %q, want %q", msg.Thread.ID, "Meeting Notes")
				}
				if msg.Thread.Type != "topic" {
					t.Errorf("thread.Type = %q, want %q", msg.Thread.Type, "topic")
				}
			},
		},
		{
			name: "email without subject",
			raw: map[string]any{
				"from": "alice@example.com",
				"to":   "bob@example.com",
				"body": "No subject here.",
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Thread != nil {
					t.Error("thread should be nil when no subject")
				}
			},
		},
		{
			name: "email with attachments",
			raw: map[string]any{
				"from":    "alice@example.com",
				"to":      "bob@example.com",
				"subject": "Files",
				"body":    "See attached.",
				"attachments": []any{
					map[string]any{
						"type":       "document",
						"url":        "https://files.example.com/report.pdf",
						"mime_type":  "application/pdf",
						"size_bytes": float64(1024),
					},
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if len(msg.Attachments) != 1 {
					t.Fatalf("attachments count = %d, want 1", len(msg.Attachments))
				}
				if msg.Attachments[0].Type != "document" {
					t.Errorf("attachments[0].Type = %q, want %q", msg.Attachments[0].Type, "document")
				}
				if msg.Attachments[0].URL != "https://files.example.com/report.pdf" {
					t.Errorf("attachments[0].URL = %q, want url", msg.Attachments[0].URL)
				}
				if msg.Attachments[0].SizeBytes != 1024 {
					t.Errorf("attachments[0].SizeBytes = %d, want 1024", msg.Attachments[0].SizeBytes)
				}
			},
		},
		{
			name: "missing from",
			raw: map[string]any{
				"to":   "bob@example.com",
				"body": "no sender",
			},
			wantErr: true,
		},
		{
			name: "missing to",
			raw: map[string]any{
				"from": "alice@example.com",
				"body": "no recipient",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := n.Normalize("email", tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if msg.ID == "" {
				t.Error("message ID should not be empty")
			}
			tt.check(t, msg)
		})
	}
}

func TestNormalizer_NormalizeSMS(t *testing.T) {
	n := NewNormalizer()

	msg, err := n.Normalize("sms", map[string]any{
		"MessageSid":        "SM123",
		"From":              "+15551230001",
		"To":                "+15559870002",
		"Body":              "Hello over SMS",
		"NumMedia":          "1",
		"MediaUrl0":         "https://api.twilio.com/media/ME123",
		"MediaContentType0": "image/jpeg",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg.Platform != "sms" {
		t.Errorf("platform = %q, want sms", msg.Platform)
	}
	if msg.ID != "SM123" {
		t.Errorf("id = %q, want SM123", msg.ID)
	}
	if msg.Sender.ID != "+15551230001" {
		t.Errorf("sender.ID = %q, want from number", msg.Sender.ID)
	}
	if msg.Channel.ID != "+15559870002" {
		t.Errorf("channel.ID = %q, want receiving number", msg.Channel.ID)
	}
	if msg.Text != "Hello over SMS" {
		t.Errorf("text = %q, want body", msg.Text)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Type != "image" {
		t.Fatalf("attachments = %#v, want one image attachment", msg.Attachments)
	}
}

func TestNormalizer_NormalizeWhatsApp(t *testing.T) {
	n := NewNormalizer()

	tests := []struct {
		name  string
		raw   map[string]any
		check func(t *testing.T, msg *msgtypes.NormalizedMessage)
	}{
		{
			name: "cloud api text message",
			raw: map[string]any{
				"entry": []any{
					map[string]any{
						"changes": []any{
							map[string]any{
								"value": map[string]any{
									"metadata": map[string]any{
										"phone_number_id":      "123456789012345",
										"display_phone_number": "+15559870002",
									},
									"contacts": []any{
										map[string]any{
											"profile": map[string]any{"name": "Alice"},
										},
									},
									"messages": []any{
										map[string]any{
											"id":        "wamid.123",
											"from":      "+15551230001",
											"timestamp": "1710000000",
											"type":      "text",
											"text":      map[string]any{"body": "Hello on WhatsApp"},
											"context":   map[string]any{"id": "wamid.parent"},
										},
									},
								},
							},
						},
					},
				},
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.ID != "wamid.123" {
					t.Errorf("id = %q, want cloud message id", msg.ID)
				}
				if msg.Channel.ID != "123456789012345" {
					t.Errorf("channel.ID = %q, want phone number id", msg.Channel.ID)
				}
				if msg.Channel.Name != "+15559870002" {
					t.Errorf("channel.Name = %q, want display phone", msg.Channel.Name)
				}
				if msg.Sender.Name != "Alice" {
					t.Errorf("sender.Name = %q, want contact name", msg.Sender.Name)
				}
				if msg.Text != "Hello on WhatsApp" {
					t.Errorf("text = %q, want text body", msg.Text)
				}
				if msg.Thread == nil || msg.Thread.ID != "wamid.parent" {
					t.Fatalf("thread = %#v, want context reply", msg.Thread)
				}
			},
		},
		{
			name: "twilio style whatsapp message",
			raw: map[string]any{
				"MessageSid": "SM123",
				"From":       "whatsapp:+15551230001",
				"To":         "whatsapp:+15559870002",
				"Body":       "Hello through Twilio WhatsApp",
			},
			check: func(t *testing.T, msg *msgtypes.NormalizedMessage) {
				t.Helper()
				if msg.Channel.ID != "whatsapp:+15559870002" {
					t.Errorf("channel.ID = %q, want receiving WhatsApp number", msg.Channel.ID)
				}
				if msg.Text != "Hello through Twilio WhatsApp" {
					t.Errorf("text = %q, want body", msg.Text)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := n.Normalize("whatsapp", tt.raw)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if msg.Platform != "whatsapp" {
				t.Errorf("platform = %q, want whatsapp", msg.Platform)
			}
			tt.check(t, msg)
		})
	}
}

func TestNormalizer_NormalizeUnsupportedPlatform(t *testing.T) {
	n := NewNormalizer()

	tests := []struct {
		name     string
		platform string
		raw      map[string]any
	}{
		{
			name:     "unknown platform",
			platform: "matrix",
			raw:      map[string]any{"message": "hello"},
		},
		{
			name:     "empty platform string",
			platform: "",
			raw:      map[string]any{"message": "hello"},
		},
		{
			name:     "arbitrary string",
			platform: "some-random-platform",
			raw:      map[string]any{"data": "test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := n.Normalize(tt.platform, tt.raw)
			if err == nil {
				t.Fatal("expected error for unsupported platform, got nil")
			}
			if msg != nil {
				t.Error("expected nil message for unsupported platform")
			}
		})
	}
}

func TestNormalizer_NormalizeNilPayload(t *testing.T) {
	n := NewNormalizer()

	platforms := []string{"github", "email", "sms", "whatsapp"}
	for _, platform := range platforms {
		t.Run(platform, func(t *testing.T) {
			msg, err := n.Normalize(platform, nil)
			if err == nil {
				t.Fatal("expected error for nil payload, got nil")
			}
			if msg != nil {
				t.Error("expected nil message for nil payload")
			}
		})
	}
}

func TestNormalizer_Denormalize(t *testing.T) {
	n := NewNormalizer()

	tests := []struct {
		name     string
		platform string
		result   *ActionResult
		wantErr  bool
		check    func(t *testing.T, resp map[string]any)
	}{
		{
			name:     "github success",
			platform: "github",
			result: &ActionResult{
				Status: "success",
				Output: "Check passed.",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["body"] != "Check passed." {
					t.Errorf("body = %v, want %q", resp["body"], "Check passed.")
				}
				if resp["state"] != "success" {
					t.Errorf("state = %v, want %q", resp["state"], "success")
				}
			},
		},
		{
			name:     "github failed",
			platform: "github",
			result: &ActionResult{
				Status: "failed",
				Output: "Check failed.",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["state"] != "failure" {
					t.Errorf("state = %v, want %q", resp["state"], "failure")
				}
			},
		},
		{
			name:     "email success",
			platform: "email",
			result: &ActionResult{
				Status: "success",
				Output: "Reply body.",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["body"] != "Reply body." {
					t.Errorf("body = %v, want %q", resp["body"], "Reply body.")
				}
				if resp["subject"] != "Re: Action Result" {
					t.Errorf("subject = %v, want %q", resp["subject"], "Re: Action Result")
				}
			},
		},
		{
			name:     "email with output data",
			platform: "email",
			result: &ActionResult{
				Status:     "success",
				Output:     "Body",
				OutputData: map[string]any{"extra": true},
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["data"] == nil {
					t.Error("data should be set when OutputData is present")
				}
			},
		},
		{
			name:     "sms success",
			platform: "sms",
			result: &ActionResult{
				Status: "success",
				Output: "SMS response body.",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["body"] != "SMS response body." {
					t.Errorf("body = %v, want SMS response body", resp["body"])
				}
			},
		},
		{
			name:     "whatsapp success",
			platform: "whatsapp",
			result: &ActionResult{
				Status: "success",
				Output: "WhatsApp response body.",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["type"] != "text" {
					t.Errorf("type = %v, want text", resp["type"])
				}
				text, ok := resp["text"].(map[string]any)
				if !ok {
					t.Fatalf("text = %#v, want text object", resp["text"])
				}
				if text["body"] != "WhatsApp response body." {
					t.Errorf("text.body = %v, want WhatsApp response body", text["body"])
				}
			},
		},
		{
			name:     "unknown platform returns generic response",
			platform: "matrix",
			result: &ActionResult{
				Status: "success",
				Output: "generic output",
			},
			check: func(t *testing.T, resp map[string]any) {
				t.Helper()
				if resp["status"] != "success" {
					t.Errorf("status = %v, want %q", resp["status"], "success")
				}
				if resp["output"] != "generic output" {
					t.Errorf("output = %v, want %q", resp["output"], "generic output")
				}
			},
		},
		{
			name:     "nil result",
			platform: "sms",
			result:   nil,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := n.Denormalize(tt.platform, tt.result)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp == nil {
				t.Fatal("response should not be nil")
			}
			tt.check(t, resp)
		})
	}
}

func TestHelpers(t *testing.T) {
	t.Run("getString", func(t *testing.T) {
		tests := []struct {
			name string
			m    map[string]any
			key  string
			want string
		}{
			{"string value", map[string]any{"k": "hello"}, "k", "hello"},
			{"float64 integer", map[string]any{"k": float64(42)}, "k", "42"},
			{"float64 decimal", map[string]any{"k": float64(3.14)}, "k", "3.14"},
			{"missing key", map[string]any{}, "k", ""},
			{"nil value", map[string]any{"k": nil}, "k", ""},
			{"bool value", map[string]any{"k": true}, "k", "true"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := getString(tt.m, tt.key)
				if got != tt.want {
					t.Errorf("getString(%v, %q) = %q, want %q", tt.m, tt.key, got, tt.want)
				}
			})
		}
	})

	t.Run("getInt64", func(t *testing.T) {
		tests := []struct {
			name string
			m    map[string]any
			key  string
			want int64
		}{
			{"float64 value", map[string]any{"k": float64(123)}, "k", 123},
			{"int64 value", map[string]any{"k": int64(456)}, "k", 456},
			{"int value", map[string]any{"k": int(789)}, "k", 789},
			{"string number", map[string]any{"k": "100"}, "k", 100},
			{"missing key", map[string]any{}, "k", 0},
			{"nil value", map[string]any{"k": nil}, "k", 0},
			{"non-numeric string", map[string]any{"k": "abc"}, "k", 0},
			{"bool value", map[string]any{"k": true}, "k", 0},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := getInt64(tt.m, tt.key)
				if got != tt.want {
					t.Errorf("getInt64(%v, %q) = %d, want %d", tt.m, tt.key, got, tt.want)
				}
			})
		}
	})

	t.Run("getMap", func(t *testing.T) {
		tests := []struct {
			name    string
			m       map[string]any
			key     string
			wantNil bool
		}{
			{"map value", map[string]any{"k": map[string]any{"a": 1}}, "k", false},
			{"missing key", map[string]any{}, "k", true},
			{"nil value", map[string]any{"k": nil}, "k", true},
			{"non-map value", map[string]any{"k": "string"}, "k", true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := getMap(tt.m, tt.key)
				if tt.wantNil && got != nil {
					t.Errorf("getMap() = %v, want nil", got)
				}
				if !tt.wantNil && got == nil {
					t.Error("getMap() = nil, want non-nil")
				}
			})
		}
	})

	t.Run("formatInt64", func(t *testing.T) {
		tests := []struct {
			in   int64
			want string
		}{
			{0, "0"},
			{42, "42"},
			{-1001234567890, "-1001234567890"},
		}
		for _, tt := range tests {
			t.Run(tt.want, func(t *testing.T) {
				got := formatInt64(tt.in)
				if got != tt.want {
					t.Errorf("formatInt64(%d) = %q, want %q", tt.in, got, tt.want)
				}
			})
		}
	})
}
