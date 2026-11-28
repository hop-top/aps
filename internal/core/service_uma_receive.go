package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// UmaReceivePolling is the receive mode of an adapter that reads its provider
// by polling instead of taking webhooks.
const UmaReceivePolling = "polling"

// optionReceive is the service option that selects the receive mode.
const optionReceive = "receive"

// UmaReceiveMode is one way a uma adapter can take its provider's events,
// as the service option "receive" names it.
type UmaReceiveMode struct {
	// Name is the option value.
	Name string
	// Receiver marks a mode with no webhook: `aps serve` starts a receiver
	// for the service (a poll loop or a persistent connection) and the
	// service's webhook route refuses requests.
	Receiver bool
	// OmitEnv lists bindings the adapter requires in other modes but not in
	// this one, as the webhook secret no poll loop checks.
	OmitEnv []string
}

// webhookReceiveModes is what an adapter that declares no modes supports.
var webhookReceiveModes = []UmaReceiveMode{{Name: receiveModeWebhook}}

// ReceiveModes lists the modes the adapter supports.
func (s UmaAdapterSpec) ReceiveModes() []UmaReceiveMode {
	if len(s.receiveModes) == 0 {
		return webhookReceiveModes
	}
	return s.receiveModes
}

// ReceiveModeNames lists the values of option "receive" the adapter accepts.
func (s UmaAdapterSpec) ReceiveModeNames() []string {
	modes := s.ReceiveModes()
	names := make([]string, 0, len(modes))
	for _, m := range modes {
		names = append(names, m.Name)
	}
	return names
}

// defaultReceiveMode is the mode a service takes when option "receive" is
// unset: the mode the adapter names as its default, else its first mode
// (webhook for an adapter that declares none).
func (s UmaAdapterSpec) defaultReceiveMode() string {
	if s.defaultReceive != "" {
		return s.defaultReceive
	}
	return s.ReceiveModes()[0].Name
}

// ReceiveModeFor resolves the receive mode a service's options select: the
// adapter's default when unset. False when the adapter does not support the
// value.
func (s UmaAdapterSpec) ReceiveModeFor(options map[string]string) (UmaReceiveMode, bool) {
	want := strings.ToLower(strings.TrimSpace(options[optionReceive]))
	if want == "" {
		want = s.defaultReceiveMode()
	}
	for _, m := range s.ReceiveModes() {
		if m.Name == want {
			return m, true
		}
	}
	return UmaReceiveMode{}, false
}

// RequiredEnvFor lists the bindings a service of the adapter must carry in
// the mode its options select.
func (s UmaAdapterSpec) RequiredEnvFor(options map[string]string) []string {
	mode, _ := s.ReceiveModeFor(options)
	if len(mode.OmitEnv) == 0 {
		return s.RequiredEnv
	}
	out := make([]string, 0, len(s.RequiredEnv))
	for _, name := range s.RequiredEnv {
		omit := false
		for _, o := range mode.OmitEnv {
			omit = omit || o == name
		}
		if !omit {
			out = append(out, name)
		}
	}
	return out
}

// ReceivesWithoutWebhook reports whether the mode the options select has no
// webhook, so a receiver runs for the service.
func (s UmaAdapterSpec) ReceivesWithoutWebhook(options map[string]string) bool {
	mode, ok := s.ReceiveModeFor(options)
	return ok && mode.Receiver
}

// UmaReceiverService reports whether a service is a uma-hosted message
// service that receives without a webhook, so `aps serve` runs a receiver
// for it.
func UmaReceiverService(service *ServiceConfig) bool {
	if service == nil || service.Type != ServiceTypeMessage {
		return false
	}
	spec, ok := UmaAdapterSpecForService(service)
	if !ok {
		return false
	}
	return spec.ReceivesWithoutWebhook(service.Options)
}

// PushWebhook reports whether the options turn on the provider's push
// notifications for an adapter that receives without a webhook.
func (s UmaAdapterSpec) PushWebhook(options map[string]string) bool {
	return s.ReceivesWithoutWebhook(options) && s.pushWebhook != nil && s.pushWebhook(options)
}

// UmaServesWebhook reports whether a uma service that runs a receiver also
// takes its provider's push notifications at its webhook route.
func UmaServesWebhook(service *ServiceConfig) bool {
	if !UmaReceiverService(service) {
		return false
	}
	spec, ok := UmaAdapterSpecForService(service)
	return ok && spec.PushWebhook(service.Options)
}

// UmaReceiveModeOf names the receive mode a uma service takes: the one its
// options select, else its adapter's default; empty for a service that is not
// uma-hosted.
func UmaReceiveModeOf(service *ServiceConfig) string {
	spec, ok := UmaAdapterSpecForService(service)
	if !ok {
		return ""
	}
	mode, _ := spec.ReceiveModeFor(service.Options)
	return mode.Name
}

// validateUmaReceiveMode checks option "receive" of a uma service against the
// modes its adapter supports. It replaces the generic message check for an
// adapter that declares modes of its own.
func validateUmaReceiveMode(spec UmaAdapterSpec, value string, result *ServiceValidationResult) {
	if strings.TrimSpace(value) == "" {
		if len(spec.ReceiveModes()) > 1 {
			result.Warnings = append(result.Warnings, "message receive mode not set; assuming "+spec.defaultReceiveMode())
		}
		return
	}
	if _, ok := spec.ReceiveModeFor(map[string]string{optionReceive: value}); !ok {
		result.Issues = append(result.Issues, fmt.Sprintf("uma %s receive mode must be one of %s",
			spec.Key, strings.Join(spec.ReceiveModeNames(), ", ")))
	}
}

// ListServices loads every saved service. A service file that cannot be read
// is left out and reported in the joined error, so one broken file never
// hides the others.
func ListServices() ([]*ServiceConfig, error) {
	dir, err := GetServicesDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("list services: %w", err)
	}
	var (
		out  []*ServiceConfig
		errs []error
	)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		svc, err := LoadService(strings.TrimSuffix(e.Name(), ".yaml"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, svc)
	}
	return out, errors.Join(errs...)
}
