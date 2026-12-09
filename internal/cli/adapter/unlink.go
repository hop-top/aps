package adapter

import (
	"fmt"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/globals"
	coreadapter "hop.top/aps/internal/core/adapter"
	"hop.top/aps/internal/events"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

// newLinkDeleteCmd creates the `aps adapter link delete` subcommand.
// T-0398 renamed from `unlink` (verb-with-un-) to `delete` (CRUD verb
// under the `link` noun parent). `rm`/`remove` kept as conventional
// shorthands.
func newLinkDeleteCmd() *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:     "delete <device>",
		Aliases: []string{"remove", "rm"},
		Short:   "Unlink a device from a profile",
		Long: `Detach an adapter device from a profile, removing the
profile id from the device's linked-profiles list and publishing
an adapter-unlinked event. For messenger devices this also tears
down the routing entry that mapped channels to skills. The device
record itself is preserved — use aps adapter delete (when
available) to remove the device entirely. Companion read is
aps adapter link list.

The command errors when the device is not currently linked to the
named profile. --json emits the structured outcome.
--profile and --dry-run inherit from the root globals; --profile
is required. --dry-run prints the would-be transition without
mutating anything.

Mutates the local registry only. Not naturally idempotent — a
second invocation against an already-unlinked device returns a
"not linked" error so the operator can distinguish drift.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --profile and --dry-run from kit-managed globals.
			profileID := globals.Profile()
			if profileID == "" {
				return fmt.Errorf("--profile is required")
			}
			return runUnlink(args[0], profileID, wantStructured(jsonOutput), globals.DryRun(), clinote.FromCmd(cmd))
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Same as --format json (--format wins when both are given)")
	clinote.AddFlag(cmd) // T-1291

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

func runUnlink(deviceName, profileID string, jsonOut, dryRun bool, note string) error {
	dev, err := coreadapter.LoadAdapter(deviceName)
	if err != nil {
		return err
	}

	if dryRun {
		if jsonOut {
			return emitDoc(map[string]any{
				keyDevice:  dev.Name,
				keyProfile: profileID,
				keyLinked:  dev.IsLinkedToProfile(profileID),
				keyDryRun:  true,
			})
		}
		return renderUnlinkDryRun(dev, profileID)
	}

	if !dev.IsLinkedToProfile(profileID) {
		return fmt.Errorf("device '%s' is not linked to profile '%s'", deviceName, profileID)
	}

	err = defaultManager.UnlinkAdapter(deviceName, profileID)
	if err != nil {
		return err
	}

	publishEvent(string(events.TopicAdapterUnlinked), "", events.AdapterUnlinkedPayload{
		ProfileID:   profileID,
		AdapterType: string(dev.Type),
		AdapterID:   deviceName,
		Note:        note,
	})

	if jsonOut {
		return renderUnlinkJSON(dev, profileID)
	}

	fmt.Printf("Unlinked %s from %s\n", deviceName, profileID)
	return nil
}

func renderUnlinkDryRun(dev *coreadapter.Adapter, profileID string) error {
	fmt.Printf("Dry run: unlinking %s from %s\n\n", dev.Name, profileID)
	fmt.Printf("  Device:     %s (%s)\n", dev.Name, dev.Type)
	fmt.Printf("  Profile:    %s\n", profileID)
	if dev.IsLinkedToProfile(profileID) {
		fmt.Printf("  Status:     will be unlinked\n")
	} else {
		fmt.Printf("  Status:     not linked\n")
	}
	fmt.Println()
	fmt.Println("No changes made. Remove --dry-run to unlink.")
	return nil
}

func renderUnlinkJSON(dev *coreadapter.Adapter, profileID string) error {
	data := map[string]interface{}{
		keyDevice:  dev.Name,
		keyProfile: profileID,
		keyLinked:  false,
	}
	return emitDoc(data)
}
