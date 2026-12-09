package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/core"
)

type serviceFormat struct {
	name   string
	format string
}

var serviceFormats = []serviceFormat{
	{"json", "json"},
	{"yaml", "yaml"},
	{"json-upper", "JSON"},
}

func decodeServiceDoc(t *testing.T, format, out string) map[string]any {
	t.Helper()
	var got map[string]any
	var err error
	if strings.EqualFold(format, "yaml") {
		err = yaml.Unmarshal([]byte(out), &got)
	} else {
		err = json.Unmarshal([]byte(out), &got)
	}
	require.NoError(t, err, "stdout must be one document: %q", out)
	return got
}

func seedService(t *testing.T) {
	t.Helper()
	require.NoError(t, core.SaveService(&core.ServiceConfig{
		ID: "fmt-bot", Type: "message", Adapter: "sms", Profile: "assistant",
		Description: "format fixture",
		Options: map[string]string{
			"default_action": "reply", "provider": "generic",
			"from": "+15550100001", "receive": "webhook", "reply": "text",
		},
	}))
}

func TestServiceAddFormat(t *testing.T) {
	for _, f := range serviceFormats {
		t.Run(f.name+"/dry-run", func(t *testing.T) {
			umaWarnEnv(t)
			setGlobal(t, "format", f.format)
			stdout, _, err := runAddSplit(t, "fmt-add", "--type", "sms", "--profile", "assistant", "--dry-run")
			require.NoError(t, err)
			doc := decodeServiceDoc(t, f.format, stdout)
			assert.Equal(t, "fmt-add", doc["id"])
			assert.Equal(t, "message", doc["type"])
			assert.Equal(t, "sms", doc["adapter"])
			assert.Equal(t, true, doc["dry_run"])
			assert.Equal(t, "kit alias", doc["resolved_by"])
			assert.NotContains(t, doc, "saved")
			assert.IsType(t, []any{}, doc["config_issues"])
		})
		t.Run(f.name+"/saved", func(t *testing.T) {
			umaWarnEnv(t)
			setGlobal(t, "format", f.format)
			stdout, _, err := runAddSplit(t, "fmt-add", "--type", "github", "--profile", "maintainer",
				"--default-action", "triage", "--label", "team=devex")
			require.NoError(t, err)
			doc := decodeServiceDoc(t, f.format, stdout)
			path, perr := core.GetServicePath("fmt-add")
			require.NoError(t, perr)
			assert.Equal(t, path, doc["saved"])
			assert.Equal(t, false, doc["dry_run"])
			assert.Equal(t, true, doc["config_valid"])
			assert.False(t, strings.HasPrefix(stdout, "saved: "))
		})
	}
}

func TestServiceAddHumanUnchanged(t *testing.T) {
	umaWarnEnv(t)
	setGlobal(t, "format", "table")
	stdout, _, err := runAddSplit(t, "fmt-human", "--type", "sms", "--profile", "assistant", "--dry-run")
	require.NoError(t, err)
	assert.Equal(t, "input_type: sms\ntype: message\nadapter: sms\nresolved_by: kit alias\nconfig_valid: false\n"+
		"config_issue: message service requires option default_action to dispatch inbound messages\n"+
		"config_issue: sms message service requires option provider\n"+
		"config_issue: sms message service requires option from\n"+
		"config_issue: missing env binding TWILIO_ACCOUNT_SID\n"+
		"config_issue: missing env binding TWILIO_AUTH_TOKEN\n"+
		"config_warning: message receive mode not set; assuming webhook\n"+
		"config_warning: reply mode not set; assuming text\n"+
		"config_warning: sms service has no allowed numbers; any sender can route inbound messages\n"+
		"dry_run: true\n", stdout)
}

func runServiceLeaf(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newTestServiceCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestServiceReadFormats(t *testing.T) {
	for _, f := range serviceFormats {
		t.Run(f.name, func(t *testing.T) {
			umaWarnEnv(t)
			seedService(t)
			setGlobal(t, "format", f.format)

			out, err := runServiceLeaf(t, "show", "fmt-bot")
			require.NoError(t, err)
			show := decodeServiceDoc(t, f.format, out)
			assert.Equal(t, "fmt-bot", show["id"])
			assert.Equal(t, "assistant", show["profile"])
			assert.Equal(t, "format fixture", show["description"])
			assert.Equal(t, "reply", show["options"].(map[string]any)["default_action"])
			assert.Contains(t, show, "auth")
			assert.Contains(t, show, "maturity")

			out, err = runServiceLeaf(t, "routes", "fmt-bot")
			require.NoError(t, err)
			routes := decodeServiceDoc(t, f.format, out)
			assert.Equal(t, "fmt-bot", routes["id"])
			assert.IsType(t, []any{}, routes["routes"])

			out, err = runServiceLeaf(t, "status", "fmt-bot")
			require.NoError(t, err)
			status := decodeServiceDoc(t, f.format, out)
			assert.Equal(t, "configured", status["lifecycle"])
			assert.Equal(t, true, status["config_valid"])
			assert.Equal(t, "unknown", status["delivery_health"])
			assert.Equal(t, "http://127.0.0.1:8080/services/fmt-bot/webhook", status["webhook_url"])
			assert.Nil(t, status["last_inbound"])
			assert.Contains(t, status["delivery"], "attempts")
		})
	}
}

func TestServiceReadHumanUnchanged(t *testing.T) {
	umaWarnEnv(t)
	seedService(t)
	setGlobal(t, "format", "table")
	out, err := runServiceLeaf(t, "status", "fmt-bot")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "id: fmt-bot\ntype: message\nadapter: sms\nprofile: assistant\nlifecycle: configured\n"), out)
	out, err = runServiceLeaf(t, "routes", "fmt-bot")
	require.NoError(t, err)
	assert.NotContains(t, out, "{")
}

// Output-path coverage for the lifecycle verbs: only the document
// builders run, nothing starts, stops or connects.
func TestServiceLifecycleDocuments(t *testing.T) {
	umaWarnEnv(t)
	seedService(t)
	svc, err := core.LoadService("fmt-bot")
	require.NoError(t, err)

	doc, err := newStartDoc(svc, core.ValidateServiceConfig(svc), startOptions{addr: "127.0.0.1:8080", baseURL: "http://127.0.0.1:8080"})
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, renderDoc(&buf, "yaml", doc))
	start := decodeServiceDoc(t, "yaml", buf.String())
	assert.Equal(t, "starting", start["lifecycle"])
	assert.Equal(t, "127.0.0.1:8080", start["listen_addr"])
	assert.Equal(t, "http://127.0.0.1:8080/services/fmt-bot/webhook", start["webhook_url"])

	buf.Reset()
	require.NoError(t, renderDoc(&buf, "json", newStopDoc("fmt-bot")))
	stop := decodeServiceDoc(t, "json", buf.String())
	assert.Equal(t, "external", stop["lifecycle"])

	buf.Reset()
	require.NoError(t, renderDoc(&buf, "json", newProbeDoc(probeResult{status: http.StatusOK, body: "ok"}, nil)))
	probe := decodeServiceDoc(t, "json", buf.String())
	assert.Equal(t, true, probe["verified"])
	assert.EqualValues(t, 200, probe["status"])

	cmd := newTestServiceCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, runTestStructured(cmd, "json", svc, core.ValidateServiceConfig(svc), testOptions{baseURL: "http://127.0.0.1:8080"}))
	test := decodeServiceDoc(t, "json", out.String())
	assert.Equal(t, "skipped", test["probe"])
	assert.Equal(t, true, test["config_valid"])
}
