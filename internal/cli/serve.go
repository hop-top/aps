package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"hop.top/aps/internal/adapters"
	"hop.top/aps/internal/core/protocol"
	"hop.top/aps/internal/logging"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/progress"
	kitapi "hop.top/kit/go/transport/api"

	"github.com/spf13/cobra"
)

var (
	serveAddr      string
	serveAuthToken string
	serveLogLevel  string

	TestServeAddr      = &serveAddr
	TestServeAuthToken = &serveAuthToken
	TestServeLogLevel  = &serveLogLevel
)

const phaseListen = "listen"

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start protocol server",
	Long:  `Start Agent Protocol server to expose APS functionality via HTTP API.`,
	RunE:  runServe,
}

func init() {
	rootCmd.AddCommand(serveCmd)

	serveAddr = "127.0.0.1:8080"
	serveAuthToken = ""
	serveLogLevel = "info"

	serveCmd.Flags().StringVar(&serveAddr, "addr", "127.0.0.1:8080", "Address to listen on")
	serveCmd.Flags().StringVar(&serveAuthToken, "auth-token", "", "Bearer token for authentication (optional)")
	serveCmd.Flags().StringVar(&serveLogLevel, "log-level", "info", "Log level (debug, info, warn, error)")
	// T-0648 — kit signature annotations. `serve` is a long-running
	// HTTP server (Interactive). Each start binds a fresh listener, so
	// re-invocation is not idempotent without external coordination.
	kitcli.SetSideEffect(serveCmd, kitcli.SideEffectInteractive)
	kitcli.SetIdempotency(serveCmd, kitcli.IdempotencyNo)
	// T-0679 — depth-1 runnable leaf under `aps`; mark intentional so the
	// shape validator (kit/top-level-verb) accepts it under EnforceValidate.
	kitcli.SetTopLevelVerb(serveCmd)
}

// buildServerHandler wires the kit Router with Recovery + RequestID
// middleware globally, registers /health, and mounts adapter routes.
// When authToken is non-empty, kitapi.Auth gates the adapter routes
// (but not /health, which always answers without credentials so that
// liveness probes work uniformly).
func buildServerHandler(mgr *adapters.Manager, core protocol.APSCore, authToken string) (http.Handler, error) {
	router := kitapi.NewRouter(kitapi.WithMiddleware(
		kitapi.Recovery(nil),
		kitapi.RequestID(),
	))

	router.Handle(http.MethodGet, "/health", func(w http.ResponseWriter, r *http.Request) {
		kitapi.JSON(w, http.StatusOK, map[string]string{"status": "healthy"})
	})

	adapterMux := http.NewServeMux()
	if err := mgr.RegisterRoutes(adapterMux, core); err != nil {
		return nil, fmt.Errorf("registering adapter routes: %w", err)
	}

	var protected http.Handler = adapterMux
	if authToken != "" {
		protected = kitapi.Auth(bearerTokenAuth(authToken))(adapterMux)
	}
	router.Mount("/", protected)

	return router, nil
}

// bearerTokenAuth returns a kitapi.AuthFunc that validates a static
// bearer token from the Authorization header.
func bearerTokenAuth(token string) kitapi.AuthFunc {
	const bearerPrefix = "Bearer "
	return func(r *http.Request) (any, error) {
		h := r.Header.Get("Authorization")
		if h == "" {
			return nil, errors.New("missing authorization header")
		}
		if len(h) < len(bearerPrefix) || h[:len(bearerPrefix)] != bearerPrefix {
			return nil, errors.New("invalid authorization header format")
		}
		if h[len(bearerPrefix):] != token {
			return nil, errors.New("invalid token")
		}
		return struct{}{}, nil
	}
}

func runServe(cmd *cobra.Command, args []string) error {
	// This process serves jobs: open the queue and run the pollers.
	// Deferred drain runs after the HTTP server has shut down, so no
	// in-flight request enqueues into a closed engine.
	startJobs()
	defer drainJobs()

	mgr := adapters.DefaultManager()
	if err := mgr.InitAll(cmd.Context()); err != nil {
		return fmt.Errorf("initialising adapters: %w", err)
	}
	defer func() {
		if errs := mgr.CloseAll(); len(errs) != 0 {
			logging.GetLogger().Error("adapter close errors", nil, "errors", errs)
		}
	}()

	core, err := protocol.NewAPSAdapter()
	if err != nil {
		return fmt.Errorf("creating core adapter: %w", err)
	}

	handler, err := buildServerHandler(mgr, core, serveAuthToken)
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	r := progress.FromContext(ctx)
	r.Emit(ctx, progress.Event{Phase: phaseListen, Item: serveAddr})

	listener, err := net.Listen("tcp", serveAddr)
	if err != nil {
		okFalse := false
		r.Emit(ctx, progress.Event{Phase: phaseListen, Item: serveAddr, OK: &okFalse})
		return fmt.Errorf("listening on %s: %w", serveAddr, err)
	}
	okTrue := true
	r.Emit(ctx, progress.Event{Phase: phaseListen, Item: serveAddr, OK: &okTrue})

	logging.GetLogger().Info("protocol server starting",
		"addr", serveAddr, "health", fmt.Sprintf("http://%s/health", serveAddr))

	server := &http.Server{
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			logging.GetLogger().Error("protocol server error", err)
		}
	}()

	// This process serves: receivers of services that take events without a
	// webhook run here and nowhere else. A failing receiver is logged and
	// retried by the adapter; none stops the server.
	receiverCtx, stopReceivers := context.WithCancel(cmd.Context())
	defer stopReceivers()
	if err := mgr.StartReceivers(receiverCtx); err != nil {
		logging.GetLogger().Error("starting receivers", err)
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	logging.GetLogger().Info("shutting down protocol server")
	// Receivers wind down while the server drains; the adapter's close
	// below waits for them, bounded.
	stopReceivers()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		logging.GetLogger().Error("protocol server shutdown error", err)
	}

	logging.GetLogger().Info("protocol server stopped")
	return nil
}
