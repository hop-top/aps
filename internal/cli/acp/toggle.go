package acp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	kitcli "hop.top/kit/go/console/cli"
)

func NewToggleCmd() *cobra.Command {
	var (
		enabled   string
		transport string
		host      string
		port      string
	)

	cmd := &cobra.Command{
		Use:   "toggle",
		Short: "Enable or disable ACP for a profile",
		Long: `Enable or disable ACP (Agent Client Protocol) for a profile.

Without --enabled flag, toggles the current state (enables if not configured).
With --enabled=on, forces enable. With --enabled=off, forces disable.

Examples:
  aps --profile worker acp toggle                    # Toggle ACP
  aps --profile worker acp toggle --enabled=on       # Force enable
  aps --profile worker acp toggle --enabled=off      # Force disable`,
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
				if profile.ACP != nil && profile.ACP.Enabled {
					action = "disable"
				} else {
					action = "enable"
				}
			}

			// Execute action
			if action == "enable" {
				if err := enableACP(cmd.OutOrStdout(), docFormat(cmd), profile, transport, host, port); err != nil {
					return err
				}
			} else {
				if err := disableACP(cmd.OutOrStdout(), docFormat(cmd), profile); err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&enabled, "enabled", "", "Enable (on), disable (off), or toggle (omit or blank)")
	cmd.Flags().StringVar(&transport, "transport", "stdio", "Transport (stdio, ws, websocket)")
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "Listen host for network transports")
	cmd.Flags().StringVar(&port, "port", "8088", "Listen port for network transports")

	// T-0648 — kit 0.4 signature annotations. Mutates the local profile
	// YAML; idempotency hinges on --enabled (`on`/`off` is idempotent,
	// omitted flag flips state).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	// T-0656 — toggle is a one-line YAML flip on the active profile;
	// preview would echo the --enabled argument back at the user.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "toggle is a one-line YAML flip; previewing would print the prospective enabled bit, which is already implied by the --enabled argument."); err != nil {
		panic(err)
	}

	return cmd
}

func enableACP(w io.Writer, format string, profile *core.Profile, transport, host, port string) error {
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

	transport = normalizeACPTransport(transport)
	if !validACPTransport(transport) {
		return fmt.Errorf("invalid transport %q: use stdio, ws, or websocket", transport)
	}

	// Add "agent-protocol" capability (deduplicates automatically)
	if err := core.AddCapabilityToProfile(profileID, "agent-protocol"); err != nil {
		return fmt.Errorf("failed to add ACP capability: %w", err)
	}

	// Reload profile to get the updated version
	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to reload profile: %w", err)
	}

	// Parse port as integer
	portInt, _ := strconv.Atoi(port)

	// Create or update ACP configuration
	profile.ACP = &core.ACPConfig{
		Enabled:    true,
		Transport:  transport,
		ListenAddr: host,
		Port:       portInt,
	}

	// Save profile
	if err := core.SaveProfile(profile); err != nil {
		return fmt.Errorf("failed to save profile: %w", err)
	}

	if format != "" {
		return renderDoc(w, format, toggleDoc{
			Profile: profileID, Enabled: true, Transport: transport,
			ListenAddr: host, Port: portInt,
		})
	}

	_, _ = fmt.Fprintf(w, "ACP enabled for profile: %s\n", profileID)
	_, _ = fmt.Fprintf(w, "Transport: %s\n", transport)
	if transport != "stdio" {
		_, _ = fmt.Fprintf(w, "Listen address: %s:%s\n", host, port)
	}

	return nil
}

func normalizeACPTransport(transport string) string {
	transport = strings.ToLower(strings.TrimSpace(transport))
	if transport == "" {
		return "stdio"
	}
	if transport == "websocket" {
		return "ws"
	}
	return transport
}

func validACPTransport(transport string) bool {
	switch normalizeACPTransport(transport) {
	case "stdio", "ws":
		return true
	default:
		return false
	}
}

func disableACP(w io.Writer, format string, profile *core.Profile) error {
	profileID := profile.ID

	// Remove "agent-protocol" capability
	if err := core.RemoveCapabilityFromProfile(profileID, "agent-protocol"); err != nil {
		return fmt.Errorf("failed to remove ACP capability: %w", err)
	}

	// Reload profile to get the updated version
	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return fmt.Errorf("failed to reload profile: %w", err)
	}

	// Clear ACP configuration
	profile.ACP = nil

	// Save profile
	if err := core.SaveProfile(profile); err != nil {
		return fmt.Errorf("failed to save profile: %w", err)
	}

	if format != "" {
		return renderDoc(w, format, toggleDoc{Profile: profileID})
	}

	_, _ = fmt.Fprintf(w, "ACP disabled for profile: %s\n", profileID)

	return nil
}
