package adapter

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/confirmtoken"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/cli/prompt"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/adapter/mobile"
)

func newRevokeCmd() *cobra.Command {
	var (
		force      bool
		revokeAll  bool
		jsonOutput bool
	)

	cmd := &cobra.Command{
		Use:   "revoke [device-id]",
		Short: "Revoke a paired mobile device",
		Long: `Revoke a mobile device's access token, disconnecting it immediately.

The device must re-pair via a new QR code to reconnect.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			deviceID := ""
			if len(args) > 0 {
				deviceID = args[0]
			}
			if deviceID == "" && !revokeAll {
				return fmt.Errorf("provide a device ID or use --all")
			}
			// T-0648 — read --profile, --dry-run, --quiet from kit-managed globals.
			profileID := globals.Profile()
			if profileID == "" {
				return fmt.Errorf("--profile is required")
			}
			return runRevoke(deviceID, profileID, force, globals.DryRun(), revokeAll, wantStructured(jsonOutput), globals.Quiet())
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Skip confirmation")
	cmd.Flags().BoolVar(&revokeAll, "all", false, "Revoke all devices")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Same as --format json (--format wins when both are given)")
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — revoke invalidates a mobile device's access token; the
	// loss is irreversible (device must re-pair via a new QR code).
	// Re-revoking the same device is idempotent.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	return cmd
}

func runRevoke(deviceID, profileID string, force, dryRun, revokeAll, jsonOut, quiet bool) error {
	registry, err := getRegistry()
	if err != nil {
		return err
	}

	if revokeAll {
		return revokeAllDevices(registry, profileID, force, dryRun, jsonOut, quiet)
	}

	device, err := registry.GetAdapter(deviceID)
	if err != nil {
		return err
	}

	if device.ProfileID != profileID {
		return fmt.Errorf("device '%s' is not linked to profile '%s'", deviceID, profileID)
	}

	if dryRun && jsonOut {
		return emitDoc(map[string]any{
			keyDeviceID: deviceID,
			keyProfile:  profileID,
			keyStatus:   string(device.Status),
			keyDryRun:   true,
		})
	}

	if dryRun {
		fmt.Printf("Dry run: would revoke device '%s'\n\n", deviceID)
		fmt.Printf("  Device:  %s (%s)\n", device.AdapterName, device.AdapterOS)
		fmt.Printf("  Status:  %s\n", device.Status)
		fmt.Printf("  Profile: %s\n\n", profileID)
		fmt.Println("  No changes made. Remove --dry-run to revoke.")
		return nil
	}

	if !force {
		nw := noteWriter(jsonOut)
		_, _ = fmt.Fprintf(nw, "  Device: %s\n", device.AdapterName)
		_, _ = fmt.Fprintf(nw, "  Status: %s\n\n", device.Status)

		confirmed, err := prompt.Confirm("Revoke this device?", "--force")
		if err != nil {
			return err
		}
		if !confirmed {
			_, _ = fmt.Fprintln(nw, "  Cancelled.")
			if jsonOut {
				return emitDoc(map[string]any{
					keyDeviceID: deviceID,
					keyStatus:   "cancelled",
					keyRevoked:  false,
				})
			}
			return nil
		}
	}

	if err := registry.RevokeAdapter(deviceID); err != nil {
		return err
	}

	if jsonOut {
		return emitDoc(map[string]any{
			keyDeviceID: deviceID,
			keyStatus:   "revoked",
			keyRevoked:  true,
		})
	}

	if !quiet {
		fmt.Printf("  %s Device '%s' revoked.\n", successStyle.Render("✓"), deviceID)
	}
	return nil
}

func revokeAllDevices(registry *mobile.Registry, profileID string, force, dryRun, jsonOut, quiet bool) error {
	devices, err := registry.ListAdapters(profileID)
	if err != nil {
		return err
	}

	var active []*mobile.MobileAdapter
	for _, d := range devices {
		if d.Status == mobile.PairingStateActive || d.Status == mobile.PairingStatePending {
			active = append(active, d)
		}
	}

	if len(active) == 0 && jsonOut {
		return emitDoc(map[string]any{keyRevoked: 0, keyProfile: profileID})
	}

	if len(active) == 0 {
		fmt.Println(dimStyle.Render("  No active devices to revoke."))
		return nil
	}

	if dryRun && jsonOut {
		ids := make([]string, 0, len(active))
		for _, d := range active {
			ids = append(ids, d.AdapterID)
		}
		return emitDoc(map[string]any{
			keyProfile: profileID,
			"devices":  ids,
			keyDryRun:  true,
		})
	}

	if dryRun {
		fmt.Printf("Dry run: would revoke %d devices for profile '%s'\n", len(active), profileID)
		for _, d := range active {
			fmt.Printf("  - %s (%s, %s)\n", d.AdapterID, d.AdapterName, d.Status)
		}
		fmt.Println("\n  No changes made.")
		return nil
	}

	if !force {
		nw := noteWriter(jsonOut)
		_, _ = fmt.Fprintf(nw, "  Revoke ALL %d devices for profile '%s'?\n\n", len(active), profileID)
		for _, d := range active {
			_, _ = fmt.Fprintf(nw, "    %s  %s (%s)\n", dimStyle.Render(d.AdapterID), d.AdapterName, d.Status)
		}

		confirmed, err := prompt.Confirm(
			fmt.Sprintf("Revoke all %d devices for profile '%s'?", len(active), profileID), "--force")
		if err != nil {
			return err
		}
		if !confirmed {
			_, _ = fmt.Fprintln(nw, "  Cancelled.")
			if jsonOut {
				return emitDoc(map[string]any{keyRevoked: 0, keyProfile: profileID})
			}
			return nil
		}
	}

	revoked := 0
	for _, d := range active {
		if err := registry.RevokeAdapter(d.AdapterID); err != nil {
			fmt.Fprintf(os.Stderr, "  Failed to revoke %s: %v\n", d.AdapterID, err)
			continue
		}
		revoked++
	}

	if jsonOut {
		return emitDoc(map[string]any{
			keyRevoked: revoked,
			keyProfile: profileID,
		})
	}

	if !quiet {
		fmt.Printf("  %s Revoked %d devices.\n", successStyle.Render("✓"), revoked)
	}
	return nil
}

func getRegistry() (*mobile.Registry, error) {
	dataDir, err := core.GetDataDir()
	if err != nil {
		return nil, err
	}
	return mobile.NewRegistry(filepath.Join(dataDir, "devices"))
}
