package service

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/core/msgroute"
	"hop.top/aps/internal/logging"
)

// structuredFormat returns the structured format selected by the global
// --format flag ("json" or "yaml"), or "" for the human view.
func structuredFormat() string {
	f := strings.ToLower(strings.TrimSpace(globals.Format()))
	if machineReadableFormat(f) {
		return f
	}
	return ""
}

// emitDoc writes v as one json/yaml document to the command's stdout.
func emitDoc(cmd *cobra.Command, format string, v any) error {
	return renderDoc(cmd.OutOrStdout(), format, v)
}

func renderDoc(w io.Writer, format string, v any) error {
	if format == output.YAML {
		// Round-trip through JSON so yaml keys follow the json field
		// names used by every other format.
		var generic any
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("render service: %w", err)
		}
		if err := json.Unmarshal(raw, &generic); err != nil {
			return fmt.Errorf("render service: %w", err)
		}
		v = generic
	}
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render service: %w", err)
	}
	return nil
}

type validationDoc struct {
	ConfigValid    bool     `json:"config_valid"`
	ConfigIssues   []string `json:"config_issues"`
	ConfigWarnings []string `json:"config_warnings"`
}

func newValidationDoc(v core.ServiceValidationResult) validationDoc {
	d := validationDoc{ConfigValid: v.Valid, ConfigIssues: v.Issues, ConfigWarnings: v.Warnings}
	if d.ConfigIssues == nil {
		d.ConfigIssues = []string{}
	}
	if d.ConfigWarnings == nil {
		d.ConfigWarnings = []string{}
	}
	return d
}

// --- add ---

type addDoc struct {
	ID         string `json:"id"`
	InputType  string `json:"input_type"`
	Type       string `json:"type"`
	Adapter    string `json:"adapter"`
	Profile    string `json:"profile"`
	ResolvedBy string `json:"resolved_by,omitempty"`
	validationDoc
	DryRun bool   `json:"dry_run"`
	Saved  string `json:"saved,omitempty"`
	Note   string `json:"note,omitempty"`
}

// --- show ---

type routeDoc struct {
	Match    string `json:"match"`
	Profile  string `json:"profile,omitempty"`
	Action   string `json:"action"`
	Terminal bool   `json:"terminal,omitempty"`
}

type routingDoc struct {
	File     string     `json:"file,omitempty"`
	Contacts string     `json:"contacts,omitempty"`
	Count    int        `json:"contact_entries,omitempty"`
	Routes   []routeDoc `json:"routes"`
}

type authDoc struct {
	Scheme             string   `json:"scheme"`
	Provider           string   `json:"provider,omitempty"`
	Header             string   `json:"header,omitempty"`
	TokenLiteral       bool     `json:"token_literal,omitempty"`
	TokenEnv           string   `json:"token_env,omitempty"`
	SecretLiteral      bool     `json:"signature_secret_literal,omitempty"`
	SignatureSecretEnv string   `json:"signature_secret_env,omitempty"`
	TimestampHeader    string   `json:"timestamp_header,omitempty"`
	TimestampTolerance string   `json:"timestamp_tolerance,omitempty"`
	ReplayIDHeader     string   `json:"replay_id_header,omitempty"`
	SecretBinding      string   `json:"secret_binding,omitempty"`
	Payload            string   `json:"payload,omitempty"`
	MinSecretBytes     int      `json:"min_secret_bytes,omitempty"`
	Issues             []string `json:"issues,omitempty"`
}

type showDoc struct {
	ID           string            `json:"id"`
	Type         string            `json:"type"`
	Adapter      string            `json:"adapter"`
	Profile      string            `json:"profile"`
	Description  string            `json:"description,omitempty"`
	Options      map[string]string `json:"options,omitempty"`
	Routing      *routingDoc       `json:"routing,omitempty"`
	RoutingError string            `json:"routing_error,omitempty"`
	Auth         *authDoc          `json:"auth,omitempty"`
	Receives     string            `json:"receives"`
	Executes     string            `json:"executes"`
	Replies      string            `json:"replies"`
	Maturity     string            `json:"maturity"`
}

func newShowDoc(service *core.ServiceConfig) showDoc {
	runtime := core.DescribeServiceRuntime(service)
	doc := showDoc{
		ID: service.ID, Type: service.Type, Adapter: service.Adapter,
		Profile: service.Profile, Description: service.Description,
		Receives: runtime.Receives, Executes: runtime.Executes,
		Replies: runtime.Replies, Maturity: runtime.Maturity,
	}
	if len(service.Options) > 0 {
		doc.Options = map[string]string{}
		keys := make([]string, 0, len(service.Options))
		for k := range service.Options {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			doc.Options[k] = service.Options[k]
		}
	}
	if core.HasRouteTable(service) {
		table, err := core.LoadServiceRouteTable(service)
		if err != nil {
			doc.RoutingError = err.Error()
		} else {
			doc.Routing = newRoutingDoc(service, table)
		}
	}
	doc.Auth = newAuthDoc(service)
	return doc
}

// newRoutingDoc mirrors the human routing block for a loaded table.
func newRoutingDoc(service *core.ServiceConfig, table *msgroute.Table) *routingDoc {
	rd := &routingDoc{File: table.Source(), Routes: []routeDoc{}}
	if service.Routing.Contacts != nil {
		src := strings.TrimSpace(service.Routing.Contacts.Path)
		if src == "" {
			src = "inline"
		}
		rd.Contacts, rd.Count = src, len(table.Contacts())
	} else if c := table.Contacts(); len(c) > 0 {
		rd.Contacts, rd.Count = table.Source(), len(c)
	}
	routes := table.Routes()
	for i, r := range routes {
		rd.Routes = append(rd.Routes, routeDoc{
			Match: r.Match, Profile: r.Profile, Action: r.Action,
			Terminal: i == len(routes)-1,
		})
	}
	return rd
}

// newAuthDoc mirrors printAuth: nil for non-message services, a "none"
// scheme when the service enforces no inbound auth. Secret values never
// appear, only the env names the human view prints.
func newAuthDoc(service *core.ServiceConfig) *authDoc {
	if service == nil || service.Type != core.ServiceTypeMessage {
		return nil
	}
	if spec, ok := core.UmaAdapterSpecForService(service); ok && spec.GenericWebhook {
		auth, issues := core.UmaWebhookAuthFor(service.Options)
		if auth.Scheme == "" {
			return &authDoc{Scheme: "none"}
		}
		return &authDoc{
			Scheme: auth.Scheme, Header: auth.Header,
			SecretBinding: auth.SecretBinding, Payload: auth.Payload,
			MinSecretBytes:  auth.MinSecretBytes,
			TimestampHeader: auth.TimestampHeader, ReplayIDHeader: auth.ReplayHeader,
			TimestampTolerance: tolerance(auth.TimestampHeader, auth.TimestampTolerance),
			Issues:             issues,
		}
	}
	summary := msgtypes.NewServiceValidator().DescribeAuth(msgtypes.ServiceValidationConfig{
		ID: service.ID, Adapter: service.Adapter, Env: service.Env, Options: service.Options,
	})
	req := summary.Requirements
	if req.Scheme == msgtypes.AuthSchemeNone && !summary.ProviderValidated {
		return &authDoc{Scheme: "none"}
	}
	scheme := string(req.Scheme)
	if summary.ProviderValidated && req.Scheme == msgtypes.AuthSchemeNone {
		scheme = summary.Provider + "-signature"
	}
	return &authDoc{
		Scheme: scheme, Provider: summary.Provider, Header: req.Header,
		TokenLiteral: req.Token != "", TokenEnv: req.TokenEnv,
		SecretLiteral: req.SignatureSecret != "", SignatureSecretEnv: req.SignatureSecretEnv,
		TimestampHeader:    req.TimestampHeader,
		TimestampTolerance: tolerance(req.TimestampHeader, req.TimestampTolerance),
		ReplayIDHeader:     req.ReplayIDHeader,
	}
}

func tolerance(header string, v any) string {
	if header == "" {
		return ""
	}
	return fmt.Sprint(v)
}

// --- routes ---

type routesDoc struct {
	ID      string   `json:"id"`
	Routes  []string `json:"routes"`
	Replies string   `json:"replies,omitempty"`
}

func newRoutesDoc(service *core.ServiceConfig) routesDoc {
	runtime := core.DescribeServiceRuntime(service)
	doc := routesDoc{ID: service.ID, Routes: append([]string{}, runtime.Routes...)}
	if len(runtime.Routes) > 0 {
		if spec, ok := core.UmaAdapterSpecForService(service); ok && spec.ReceiveOnly {
			doc.Replies = runtime.Replies
		}
	}
	return doc
}

// --- status ---

type retryPolicyDoc struct {
	MaxAttempts int    `json:"max_attempts"`
	BaseDelay   string `json:"base_delay"`
	MaxDelay    string `json:"max_delay"`
}

type attemptDoc struct {
	At          string `json:"at,omitempty"`
	Provider    string `json:"provider,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	ChannelID   string `json:"channel_id,omitempty"`
	Attempt     int    `json:"attempt,omitempty"`
	MaxAttempts int    `json:"max_attempts,omitempty"`
	Status      string `json:"status,omitempty"`
	DeliveryID  string `json:"delivery_id,omitempty"`
	Retriable   bool   `json:"retriable,omitempty"`
	Delay       string `json:"delay,omitempty"`
	Error       string `json:"error,omitempty"`
}

type deliveryDoc struct {
	Status      string         `json:"status"`
	LastError   string         `json:"last_error,omitempty"`
	RetryPolicy retryPolicyDoc `json:"retry_policy"`
	Attempts    []attemptDoc   `json:"attempts"`
}

type eventDoc struct {
	At        string `json:"at,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	Platform  string `json:"platform,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	SenderID  string `json:"sender_id,omitempty"`
	Status    string `json:"status,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type statusDoc struct {
	ID             string      `json:"id"`
	Type           string      `json:"type"`
	Adapter        string      `json:"adapter"`
	Profile        string      `json:"profile"`
	Lifecycle      string      `json:"lifecycle"`
	WebhookURL     *string     `json:"webhook_url"`
	Receives       string      `json:"receives"`
	Replies        string      `json:"replies"`
	DeliveryHealth string      `json:"delivery_health"`
	Delivery       deliveryDoc `json:"delivery"`
	LastInbound    *eventDoc   `json:"last_inbound"`
	LastOutbound   *eventDoc   `json:"last_outbound"`
	validationDoc
	Start string `json:"start"`
	Stop  string `json:"stop"`
}

func timeString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func newEventDoc(e *core.ServiceEventMeta) *eventDoc {
	if e == nil {
		return nil
	}
	d := &eventDoc{
		At: timeString(e.At), MessageID: e.MessageID, Platform: e.Platform,
		ChannelID: e.ChannelID, SenderID: e.SenderID, Status: e.Status,
	}
	if e.Detail != "" {
		d.Detail = logging.Apply(e.Detail)
	}
	return d
}

func newDeliveryDoc(service *core.ServiceConfig) deliveryDoc {
	d := deliveryDoc{
		Status:      "unknown",
		RetryPolicy: retryPolicyDoc{MaxAttempts: 3, BaseDelay: "1s", MaxDelay: "30s"},
		Attempts:    []attemptDoc{},
	}
	if service == nil || service.Delivery == nil {
		return d
	}
	del := service.Delivery
	d.Status = strings.TrimSpace(del.Status)
	if d.Status == "" {
		d.Status = deliveryHealth(service)
	}
	if del.LastError != "" {
		d.LastError = logging.Apply(del.LastError)
	}
	if del.RetryPolicy != nil {
		d.RetryPolicy = retryPolicyDoc{
			MaxAttempts: del.RetryPolicy.MaxAttempts,
			BaseDelay:   del.RetryPolicy.BaseDelay,
			MaxDelay:    del.RetryPolicy.MaxDelay,
		}
	}
	for _, a := range del.Attempts {
		ad := attemptDoc{
			At: timeString(a.At), Provider: a.Provider, MessageID: a.MessageID,
			ChannelID: a.ChannelID, Attempt: a.Attempt, MaxAttempts: a.MaxAttempts,
			Status: a.Status, DeliveryID: a.DeliveryID, Retriable: a.Retriable, Delay: a.Delay,
		}
		if a.RedactedError != "" {
			ad.Error = logging.Apply(a.RedactedError)
		}
		d.Attempts = append(d.Attempts, ad)
	}
	return d
}

func newStatusDoc(service *core.ServiceConfig, baseURL string) statusDoc {
	runtime := core.DescribeServiceRuntime(service)
	doc := statusDoc{
		ID: service.ID, Type: service.Type, Adapter: service.Adapter,
		Profile: service.Profile, Lifecycle: "configured",
		Receives: runtime.Receives, Replies: runtime.Replies,
		DeliveryHealth: deliveryHealth(service),
		Delivery:       newDeliveryDoc(service),
		LastInbound:    newEventDoc(service.LastInbound),
		LastOutbound:   newEventDoc(service.LastOutbound),
		validationDoc:  newValidationDoc(core.ValidateServiceConfig(service)),
		Start:          "aps service start " + service.ID,
		Stop:           "interrupt the foreground server",
	}
	if url, err := core.ServiceWebhookURL(service, baseURL); err == nil {
		doc.WebhookURL = &url
	}
	return doc
}

// --- stop ---

type stopDoc struct {
	ID        string `json:"id"`
	Lifecycle string `json:"lifecycle"`
	Stop      string `json:"stop"`
}

func newStopDoc(id string) stopDoc {
	return stopDoc{
		ID:        id,
		Lifecycle: "external",
		Stop:      "interrupt the aps service start or aps serve process that owns this service",
	}
}

// --- test ---

type probeDoc struct {
	Sender    string `json:"sender,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Status    int    `json:"status,omitempty"`
	Response  string `json:"response,omitempty"`
	Verified  bool   `json:"verified"`
}

type testDoc struct {
	ID string `json:"id"`
	validationDoc
	WebhookURL string    `json:"webhook_url,omitempty"`
	Probe      string    `json:"probe"`
	ProbeInfo  *probeDoc `json:"probe_result,omitempty"`
}

// --- start ---

type startDoc struct {
	ID string `json:"id"`
	validationDoc
	Lifecycle  string `json:"lifecycle"`
	ListenAddr string `json:"listen_addr"`
	Receives   string `json:"receives,omitempty"`
	WebhookURL string `json:"webhook_url,omitempty"`
	Stop       string `json:"stop"`
}

// runTestStructured is `service test` under --format json|yaml: one
// document, then the same errors the human path returns.
func runTestStructured(cmd *cobra.Command, format string, service *core.ServiceConfig, validation core.ServiceValidationResult, opts testOptions) error {
	doc := testDoc{ID: service.ID, validationDoc: newValidationDoc(validation), Probe: "skipped"}
	webhookURL, urlErr := core.ServiceWebhookURL(service, opts.baseURL)
	if urlErr == nil {
		doc.WebhookURL = webhookURL
	}
	if !validation.Valid {
		if err := emitDoc(cmd, format, doc); err != nil {
			return err
		}
		return fmt.Errorf("service config is invalid")
	}
	if urlErr != nil {
		if err := emitDoc(cmd, format, doc); err != nil {
			return err
		}
		return fmt.Errorf("resolve webhook url: %w", urlErr)
	}
	if !opts.probe {
		return emitDoc(cmd, format, doc)
	}
	doc.Probe = "sent"
	res, sendErr := sendProbe(cmd, service, webhookURL, opts.timeout)
	doc.ProbeInfo = newProbeDoc(res, sendErr)
	if err := emitDoc(cmd, format, doc); err != nil {
		return err
	}
	if sendErr != nil {
		return sendErr
	}
	return probeStatusError(res.status)
}

// emitStartDoc renders the `service start` preamble as one document; the
// foreground server runs after it.
func emitStartDoc(cmd *cobra.Command, format string, service *core.ServiceConfig, validation core.ServiceValidationResult, opts startOptions) error {
	doc, err := newStartDoc(service, validation, opts)
	if doc != nil {
		if emitErr := emitDoc(cmd, format, doc); emitErr != nil {
			return emitErr
		}
	}
	return err
}

func newStartDoc(service *core.ServiceConfig, validation core.ServiceValidationResult, opts startOptions) (*startDoc, error) {
	doc := &startDoc{
		ID: service.ID, validationDoc: newValidationDoc(validation),
		Lifecycle: "starting", ListenAddr: opts.addr,
		Stop: "interrupt this process",
	}
	if !validation.Valid {
		doc.Lifecycle = "not-started"
		return doc, fmt.Errorf("service config is invalid")
	}
	receives, webhookURL, err := startReceiveInfo(service, opts.baseURL)
	if err != nil {
		return nil, err
	}
	doc.Receives, doc.WebhookURL = receives, webhookURL
	return doc, nil
}
