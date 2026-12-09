package a2a

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/logging"
)

// docFormat returns json or yaml when the command asked for a structured
// document (--format flag, else the global), and "" for the human view.
func docFormat(cmd *cobra.Command) string {
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	f = strings.ToLower(f)
	if f == output.JSON || f == output.YAML {
		return f
	}
	return ""
}

// renderDoc writes v as one json/yaml document through the kit renderer.
// Field names are the json names in both formats. When redact is set the
// serialized bytes pass through the secret redactor before leaving the
// process (peer-supplied task text can carry secrets).
func renderDoc(w io.Writer, format string, v any, redact bool) error {
	var buf bytes.Buffer
	if err := output.Render(&buf, output.JSON, v); err != nil {
		return fmt.Errorf("render a2a: %w", err)
	}
	body := buf.Bytes()
	if redact {
		body = logging.ApplyBytes(body)
	}
	if format == output.JSON {
		if _, err := w.Write(body); err != nil {
			return fmt.Errorf("render a2a: %w", err)
		}
		return nil
	}
	// yaml: re-shape through the json document so field names match.
	var generic any
	if err := json.Unmarshal(body, &generic); err != nil {
		return fmt.Errorf("render a2a: %w", err)
	}
	if err := output.Render(w, output.YAML, generic); err != nil {
		return fmt.Errorf("render a2a: %w", err)
	}
	return nil
}

type cancelDoc struct {
	TaskID    string `json:"task_id"   yaml:"task_id"`
	Target    string `json:"target"    yaml:"target"`
	Cancelled bool   `json:"cancelled" yaml:"cancelled"`
}

type subscribeDoc struct {
	TaskID     string `json:"task_id"     yaml:"task_id"`
	Target     string `json:"target"      yaml:"target"`
	Subscribed bool   `json:"subscribed"  yaml:"subscribed"`
	WebhookURL string `json:"webhook_url" yaml:"webhook_url"`
}

type toggleDoc struct {
	Profile         string `json:"profile"          yaml:"profile"`
	Enabled         bool   `json:"enabled"          yaml:"enabled"`
	ProtocolBinding string `json:"protocol_binding" yaml:"protocol_binding"`
	ListenAddr      string `json:"listen_addr"      yaml:"listen_addr"`
	PublicEndpoint  string `json:"public_endpoint"  yaml:"public_endpoint"`
}
