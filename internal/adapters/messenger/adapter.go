package messenger

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"hop.top/aps/internal/adapters/umabridge"
	"hop.top/aps/internal/core"
	coremessenger "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/core/protocol"
	"hop.top/aps/internal/logging"
	"hop.top/kit/go/ai/ext"
)

type Adapter struct {
	status  string
	mu      sync.RWMutex
	history *coremessenger.LazyConversationStore

	umaOptions umabridge.Options
	umaSeams   umaSeams
	uma        *umaMounts
}

// AdapterOption configures an Adapter.
type AdapterOption func(*Adapter)

// WithUmaOptions sets the host-side settings of the uma provider factories
// (REST origins, timeouts). They are test seams: no service option reaches
// them, so a channel cannot redirect credentials to another origin.
func WithUmaOptions(o umabridge.Options) AdapterOption {
	return func(a *Adapter) { a.umaOptions = o }
}

var _ protocol.ProtocolServer = (*Adapter)(nil)
var _ protocol.HTTPProtocolAdapter = (*Adapter)(nil)
var _ ext.Extension = (*Adapter)(nil)

// NewAdapter returns a stopped Adapter configured by opts.
func NewAdapter(opts ...AdapterOption) *Adapter {
	a := &Adapter{status: "stopped"}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

func (a *Adapter) Meta() ext.Metadata {
	return ext.Metadata{
		Name:        "messenger",
		Version:     "v1",
		Description: "APS message service webhook adapter",
	}
}

func (a *Adapter) Capabilities() ext.Capability {
	return ext.CapRegistry
}

func (a *Adapter) Init(ctx context.Context) error {
	return a.Start(ctx, nil)
}

func (a *Adapter) Close() error {
	return a.Stop()
}

func (a *Adapter) Name() string {
	return "messenger"
}

// Start marks the adapter running.
func (a *Adapter) Start(ctx context.Context, config interface{}) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status = "running"
	return nil
}

// Stop stops the adapter and closes its uma mounts.
func (a *Adapter) Stop() error {
	a.mu.Lock()
	uma := a.uma
	a.uma = nil
	a.mu.Unlock()
	// Bridges first: a running turn still records to the history store.
	if uma != nil {
		uma.close()
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.status = "stopped"
	if a.history != nil {
		if err := a.history.Close(); err != nil {
			return fmt.Errorf("close messenger conversation store: %w", err)
		}
	}
	return nil
}

func (a *Adapter) Status() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

func (a *Adapter) RegisterRoutes(mux *http.ServeMux, apsCore protocol.APSCore) error {
	normalizer := NewNormalizer()
	router := NewMessageRouterWithExecutor(&serviceRouteResolver{base: coremessenger.NewManager()}, normalizer, apsCore,
		WithConversationStore(a.conversationStore()))
	mounts := a.mountUma(router)
	handler := NewHandler(router, normalizer, nil, WithUmaWebhook(mounts.serve))
	mounts.chatRunner = handler.chatRunner

	// Only the per-service route is exposed. The platform-keyed
	// Handler.ServeHTTP entrypoint has no service, so ValidateRequest
	// (provider hooks, generic auth, allowlists) never runs on it; mounting
	// it would hand untrusted callers an unauthenticated parse + routing
	// surface.
	//
	// The native providers take POST only. A uma service takes every method
	// at this URL, so the provider's own GET (WhatsApp Cloud subscription
	// verification) reaches the uma receiver; what answers a method is the
	// receiver, which refuses the ones it does not serve.
	mux.HandleFunc("/services/{service}/webhook", func(w http.ResponseWriter, r *http.Request) {
		serviceID := r.PathValue("service")
		if isRetiredService(serviceID) {
			// Not served: the one answer is how to move the service. It names
			// the command and nothing of the configuration.
			writeError(w, http.StatusGone, core.RetiredServiceNotice())
			return
		}
		if r.Method != http.MethodPost && !isUmaService(serviceID) {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		service, err := core.LoadService(serviceID)
		if err != nil {
			writeError(w, http.StatusNotFound, fmt.Sprintf("service %q not found", serviceID))
			return
		}
		if service.Type != "message" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("service %q has type %q, not message", serviceID, service.Type))
			return
		}
		if strings.TrimSpace(service.Adapter) == "" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("service %q has no message adapter", serviceID))
			return
		}
		handler.ServeServiceWebhook(w, r, service.ID, service.Adapter)
	})
	return nil
}

// StartReceivers starts a receiver for every uma service that takes its
// provider's events without a webhook (a poll loop, a persistent
// connection), after RegisterRoutes. Only `aps serve` calls it: the adapter
// starts none on its own, so a command that merely registers routes, or a
// service with a webhook, runs no receiver. ctx ends them, as Stop does.
func (a *Adapter) StartReceivers(ctx context.Context) error {
	logRetiredServices(a.umaSeams.log())
	a.mu.RLock()
	uma := a.uma
	a.mu.RUnlock()
	if uma == nil {
		return errors.New("messenger: routes are not registered; no receiver can start")
	}
	uma.startReceivers(ctx)
	return nil
}

// mountUma installs the uma bridge host for a router, closing the one a
// previous registration left.
func (a *Adapter) mountUma(router *MessageRouter) *umaMounts {
	mounts := newUmaMounts(router, a.umaOptions)
	mounts.seams = a.umaSeams
	a.mu.Lock()
	previous := a.uma
	a.uma = mounts
	a.mu.Unlock()
	if previous != nil {
		previous.close()
	}
	return mounts
}

// isRetiredService reports whether the id names a persisted service whose
// adapter was retired.
func isRetiredService(serviceID string) bool {
	service, err := core.LoadService(serviceID)
	if err != nil {
		return false
	}
	_, retired := core.ServiceMigrationFor(service)
	return retired
}

// logRetiredServices logs, once, each service `aps serve` does not serve
// because its adapter was retired, with what to do about it. A service that
// cannot be read is skipped: serve never stops for one.
func logRetiredServices(log *logging.Logger) {
	services, _ := core.ListServices()
	for _, service := range services {
		if issue, retired := core.RetiredServiceIssue(service); retired {
			log.Warn("service not served", "service", service.ID, "reason", issue)
		}
	}
}

// isUmaService reports whether the id names a persisted message service
// hosted by uma.
func isUmaService(serviceID string) bool {
	service, err := core.LoadService(serviceID)
	return err == nil && service.Type == "message" && strings.TrimSpace(service.Adapter) == core.AdapterUma
}

// conversationStore returns the adapter-owned thread history store. It opens
// lazily under the APS data dir on the first recorded turn, so registering
// routes never touches disk; open failures are logged per call by the
// router and never block message handling.
func (a *Adapter) conversationStore() coremessenger.ConversationStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.history == nil {
		a.history = coremessenger.NewLazyConversationStore(func() (coremessenger.ConversationStore, error) {
			return coremessenger.OpenDefaultConversationStore(coremessenger.ConversationStoreOptions{})
		})
	}
	return a.history
}

// serviceRouteResolver layers message-service dispatch on top of the legacy
// link store: explicit channel mappings win, then the service's route table
// (sender-keyed) when declared, else the service default_action.
type serviceRouteResolver struct {
	base RouteResolver
}

var (
	_ RouteResolver        = (*serviceRouteResolver)(nil)
	_ MessageRouteResolver = (*serviceRouteResolver)(nil)
)

// ResolveChannelRoute keeps the channel-only contract for callers without a
// message in hand. Services that declare a route table cannot be resolved
// here because the sender is unknown; they report a routing failure.
func (r *serviceRouteResolver) ResolveChannelRoute(messengerName, channelID string) (*coremessenger.ProfileMessengerLink, string, error) {
	return r.resolve(messengerName, channelID, nil)
}

// ResolveRouteForMessage resolves with the sender in hand: explicit channel
// mapping, then route table (stamping the decision on platform_metadata
// .routing), then default_action.
func (r *serviceRouteResolver) ResolveRouteForMessage(_ context.Context, messengerName string, msg *coremessenger.NormalizedMessage) (*coremessenger.ProfileMessengerLink, string, error) {
	if msg == nil {
		return nil, "", fmt.Errorf("message is nil")
	}
	return r.resolve(messengerName, msg.Channel.ID, msg)
}

func (r *serviceRouteResolver) resolve(messengerName, channelID string, msg *coremessenger.NormalizedMessage) (*coremessenger.ProfileMessengerLink, string, error) {
	link, action, err := r.base.ResolveChannelRoute(messengerName, channelID)
	if err == nil {
		return link, action, nil
	}
	if !coremessenger.IsUnknownChannel(err) {
		return nil, "", fmt.Errorf("resolve channel %s on %s: %w", channelID, messengerName, err)
	}
	service, ok := loadMessageService(messengerName)
	if !ok {
		return nil, "", err
	}
	if !core.HasRouteTable(service) {
		return defaultActionRoute(service, err)
	}
	if msg == nil {
		return nil, "", fmt.Errorf("service %s: %w", service.ID,
			coremessenger.ErrRoutingFailed("", fmt.Errorf("sender route table needs the message; channel-only resolution cannot pick a route")))
	}
	return routeTableRoute(service, msg)
}

// routeTableRoute compiles the service route table, resolves the sender, and
// stamps the decision on the message. Load failures fail closed.
func routeTableRoute(service *core.ServiceConfig, msg *coremessenger.NormalizedMessage) (*coremessenger.ProfileMessengerLink, string, error) {
	table, err := core.LoadServiceRouteTable(service)
	if err != nil {
		return nil, "", fmt.Errorf("service %s: %w", service.ID, coremessenger.ErrRoutingFailed(msg.ID, err))
	}
	decision := table.Resolve(msg.Sender.ID)
	mapping := decision.Mapping()
	if mapping == "" {
		return nil, "", fmt.Errorf("service %s: %w", service.ID, coremessenger.ErrRoutingFailed(msg.ID, fmt.Errorf("route table produced no target")))
	}
	if msg.PlatformMetadata == nil {
		msg.PlatformMetadata = map[string]any{}
	}
	msg.PlatformMetadata["routing"] = decision.Metadata()
	return &coremessenger.ProfileMessengerLink{
		ProfileID:     decision.Route.Profile,
		MessengerName: service.ID,
		Enabled:       true,
		DefaultAction: mapping,
	}, mapping, nil
}

// loadMessageService returns the persisted message service behind a route
// key, or false when the key is not a message service with a profile.
func loadMessageService(messengerName string) (*core.ServiceConfig, bool) {
	service, err := core.LoadService(messengerName)
	if err != nil || service.Type != "message" || service.Profile == "" {
		return nil, false
	}
	return service, true
}

// defaultActionRoute expands option default_action into a profile=action
// mapping. unknownErr is returned when the option is absent.
func defaultActionRoute(service *core.ServiceConfig, unknownErr error) (*coremessenger.ProfileMessengerLink, string, error) {
	defaultAction := strings.TrimSpace(service.Options[core.OptionDefaultAction])
	if defaultAction == "" {
		return nil, "", unknownErr
	}
	actionMapping := defaultAction
	if !strings.Contains(defaultAction, "=") && !strings.Contains(defaultAction, ":") {
		actionMapping = service.Profile + "=" + defaultAction
	}
	return &coremessenger.ProfileMessengerLink{
		ProfileID:     service.Profile,
		MessengerName: service.ID,
		Enabled:       true,
		DefaultAction: actionMapping,
	}, actionMapping, nil
}
