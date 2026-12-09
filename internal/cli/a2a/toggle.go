package a2a

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	kitcli "hop.top/kit/go/console/cli"
)

func NewToggleCmd() *cobra.Command {
	var (
		enabled  string
		protocol string
		host     string
		port     string
		url      string
	)

	cmd := &cobra.Command{
		Use:   "toggle",
		Short: "Enable or disable A2A for a profile",
		Long: `Enable or disable A2A (Agent-to-Agent) protocol for a profile.

Without --enabled flag, toggles the current state (enables if not configured).
With --enabled=on, forces enable. With --enabled=off, forces disable.

Examples:
  aps --profile worker a2a toggle                    # Toggle A2A
  aps --profile worker a2a toggle --enabled=on       # Force enable
  aps --profile worker a2a toggle --enabled=off      # Force disable
  aps --profile worker a2a toggle --protocol=grpc --port=9000`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --profile from root globals.
			profileID := globals.Profile()
			if profileID == "" {
				return errors.New("--profile is required")
			}

			// Load profile
			profile, err := core.LoadProfile(profileID)
			if err != nil {
				return fmt.Errorf("failed to load profile %s: %w", profileID, err)
			}

			// Determine action: enable, disable, or toggle
			action := ""

			if cmd.Flags().Changed("enabled") {
				// Flag was explicitly provided
				if enabled == "" || enabled == "on" {
					action = "enable"
				} else if enabled == "off" {
					action = "disable"
				} else {
					return fmt.Errorf("invalid value for --enabled: %s (use: on, off, or omit for toggle)", enabled)
				}
			} else {
				// Flag not provided - toggle based on current state
				if core.ProfileHasCapability(profile, "a2a") {
					action = "disable"
				} else {
					action = "enable"
				}
			}

			// Execute action
			if action == "enable" {
				if err := enableA2A(cmd.OutOrStdout(), docFormat(cmd), profile, protocol, host, port, url); err != nil {
					return err
				}
			} else {
				if err := disableA2A(cmd.OutOrStdout(), docFormat(cmd), profile); err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&enabled, "enabled", "", "Enable (on), disable (off), or toggle (omit or blank)")
	cmd.Flags().StringVar(&protocol, "protocol", "jsonrpc", "Protocol binding (jsonrpc, grpc, http)")
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "Listen host")
	cmd.Flags().StringVar(&port, "port", "8081", "Listen port")
	cmd.Flags().StringVar(&url, "url", "", "Public endpoint URL (defaults to http://{host}:{port})")

	// T-0648 — kit 0.4 signature annotations. Mutates the local profile
	// YAML; idempotency hinges on --enabled (`on`/`off` is idempotent,
	// omitted flag flips state).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	// T-0656 — toggle flips a single boolean and rewrites the profile
	// YAML; preview would print the prospective new value, which is
	// the same as the argument.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "toggle is a one-line YAML flip; previewing would print the prospective enabled bit, which is already implied by the --enabled argument."); err != nil {
		panic(err)
	}

	return cmd
}

func enableA2A(w io.Writer, format string, profile *core.Profile, protocol, host, port, publicURL string) error {
	profileID := profile.ID

	// Validate port is numeric
	if _, err := strconv.Atoi(port); err != nil {
		return fmt.Errorf("invalid port number: %s", port)
	}

	// Validate host can be parsed
	if host != "" && net.ParseIP(host) == nil {
		// Could be a hostname, not just IP
		// For now, allow it to pass through
	}

	// Add "a2a" capability (deduplicates automatically)
	if err := core.AddCapabilityToProfile(profileID, "a2a"); err != nil {
		return fmt.Errorf("failed to add A2A capability: %w", err)
	}

	// Reload profile to get the updated version
	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to reload profile: %w", err)
	}

	// Build listen address
	listenAddr := fmt.Sprintf("%s:%s", host, port)

	// Build public endpoint
	publicEndpoint := publicURL
	if publicEndpoint == "" {
		publicEndpoint = fmt.Sprintf("http://%s:%s", host, port)
	}

	// Validate protocol binding
	validBindings := map[string]bool{
		"jsonrpc": true,
		"grpc":    true,
		"http":    true,
		"slim":    true,
	}
	if !validBindings[protocol] {
		return fmt.Errorf("invalid protocol binding: %s (use: jsonrpc, grpc, http, slim)", protocol)
	}

	// Create A2A configuration
	profile.A2A = &core.A2AConfig{
		ProtocolBinding: protocol,
		ListenAddr:      listenAddr,
		PublicEndpoint:  publicEndpoint,
	}

	// Save profile
	if err := core.SaveProfile(profile); err != nil {
		return fmt.Errorf("failed to save profile: %w", err)
	}

	if format != "" {
		return renderDoc(w, format, toggleDoc{
			Profile: profileID, Enabled: true, ProtocolBinding: protocol,
			ListenAddr: listenAddr, PublicEndpoint: publicEndpoint,
		}, false)
	}

	_, _ = fmt.Fprintf(w, "A2A enabled for profile: %s\n", profileID)
	_, _ = fmt.Fprintf(w, "Protocol binding: %s\n", protocol)
	_, _ = fmt.Fprintf(w, "Listen address: %s\n", listenAddr)
	_, _ = fmt.Fprintf(w, "Public endpoint: %s\n", publicEndpoint)

	return nil
}

func disableA2A(w io.Writer, format string, profile *core.Profile) error {
	profileID := profile.ID

	// Remove "a2a" capability
	if err := core.RemoveCapabilityFromProfile(profileID, "a2a"); err != nil {
		return fmt.Errorf("failed to remove A2A capability: %w", err)
	}

	// Reload profile to get the updated version
	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to reload profile: %w", err)
	}

	// Clear A2A configuration
	profile.A2A = nil

	// Save profile
	if err := core.SaveProfile(profile); err != nil {
		return fmt.Errorf("failed to save profile: %w", err)
	}

	if format != "" {
		return renderDoc(w, format, toggleDoc{Profile: profileID}, false)
	}

	_, _ = fmt.Fprintf(w, "A2A disabled for profile: %s\n", profileID)

	return nil
}
