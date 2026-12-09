package adapter

import (
	"fmt"
	"strings"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/globals"
	coreadapter "hop.top/aps/internal/core/adapter"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/events"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

// newLinkAddCmd creates the `aps adapter link add` subcommand. T-0398
// renamed from `link` (verb-only) to `add` (CRUD verb under the
// `link` noun parent).
func newLinkAddCmd() *cobra.Command {
	var jsonOutput bool

	// Messenger-specific flags
	var mappings []string
	var addMapping string
	var removeMapping string
	var defaultAction string

	cmd := &cobra.Command{
		Use:   "add <device>",
		Short: "Link a device to a profile",
		Long: `Attach an existing adapter device to a profile so the
device participates in that profile's runtime. The link is
recorded on the device record and (for messengers) augmented with
channel-action mappings that route inbound messages to skills.
The companion list/delete subcommands are aps adapter link list
and aps adapter link delete.

For messenger devices, --mapping channel=action populates the
routing table (repeatable); --add-mapping and --remove-mapping
mutate a single mapping on an existing link; --default-action sets
the fallback for unmapped channels. Non-messenger devices ignore
the mapping flags. --json emits the structured outcome.
--profile and --dry-run inherit from the root globals; --profile
is required.

Mutates the local registry. Idempotent: re-linking an already-
linked device is a no-op; messenger mapping flags act on the
existing link when one is already present.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — --profile and --dry-run are kit-managed globals;
			// read them via globals accessors instead of declaring local
			// duplicates that shadow them.
			profileID := globals.Profile()
			if profileID == "" {
				return fmt.Errorf("--profile is required")
			}
			opts := linkOpts{
				deviceName:    args[0],
				profileID:     profileID,
				jsonOut:       wantStructured(jsonOutput),
				dryRun:        globals.DryRun(),
				mappings:      mappings,
				addMapping:    addMapping,
				removeMapping: removeMapping,
				defaultAction: defaultAction,
				note:          clinote.FromCmd(cmd), // T-1291
			}
			return runLink(opts)
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Same as --format json (--format wins when both are given)")

	// Messenger-specific flags
	cmd.Flags().StringSliceVar(&mappings, "mapping", nil,
		"Channel=Action mapping (messenger devices only, repeatable)")
	cmd.Flags().StringVar(&addMapping, "add-mapping", "",
		"Add a single channel=action mapping to an existing link")
	cmd.Flags().StringVar(&removeMapping, "remove-mapping", "",
		"Remove a mapping by channel ID from an existing link")
	cmd.Flags().StringVar(&defaultAction, "default-action", "",
		"Set default action for unmapped channels")
	clinote.AddFlag(cmd) // T-1291

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

type linkOpts struct {
	deviceName    string
	profileID     string
	jsonOut       bool
	dryRun        bool
	mappings      []string
	addMapping    string
	removeMapping string
	defaultAction string
	note          string // T-1291 — operator-supplied audit reason
}

func runLink(opts linkOpts) error {
	dev, err := coreadapter.LoadAdapter(opts.deviceName)
	if err != nil {
		return err
	}

	// Handle messenger-specific mutation flags on existing links
	if dev.Type == coreadapter.AdapterTypeMessenger {
		if opts.addMapping != "" {
			return runAddMapping(opts)
		}
		if opts.removeMapping != "" {
			return runRemoveMapping(opts)
		}
		if opts.defaultAction != "" && len(opts.mappings) == 0 {
			return runSetDefaultAction(opts)
		}
	}

	if opts.dryRun {
		if opts.jsonOut {
			doc := map[string]any{
				keyDevice:  dev.Name,
				keyProfile: opts.profileID,
				keyLinked:  dev.IsLinkedToProfile(opts.profileID),
				keyDryRun:  true,
			}
			if len(opts.mappings) > 0 {
				doc["mappings"] = opts.mappings
			}
			return emitDoc(doc)
		}
		return renderLinkDryRun(dev, opts.profileID, opts.mappings)
	}

	// Link the device at the device level
	if !dev.IsLinkedToProfile(opts.profileID) {
		err = defaultManager.LinkAdapter(opts.deviceName, opts.profileID)
		if err != nil {
			return err
		}

		publishEvent(string(events.TopicAdapterLinked), "", events.AdapterLinkedPayload{
			ProfileID:   opts.profileID,
			AdapterType: string(dev.Type),
			AdapterID:   opts.deviceName,
			Note:        opts.note,
		})
	}

	// Handle messenger mappings
	if dev.Type == coreadapter.AdapterTypeMessenger && len(opts.mappings) > 0 {
		parsedMappings, err := parseMappings(opts.mappings)
		if err != nil {
			return err
		}

		err = messengerManager.LinkMessengerToProfile(opts.deviceName, opts.profileID, parsedMappings)
		if err != nil {
			// If link already exists, add mappings individually
			if isLinkAlreadyExists(err) {
				for channelID, action := range parsedMappings {
					if addErr := messengerManager.AddMapping(
						opts.deviceName, opts.profileID, channelID, action,
					); addErr != nil {
						return addErr
					}
				}
			} else {
				return err
			}
		}

		// Set default action if provided alongside mappings
		if opts.defaultAction != "" {
			if err := messengerManager.SetDefaultAction(
				opts.deviceName, opts.profileID, opts.defaultAction,
			); err != nil {
				return err
			}
		}
	}

	if opts.jsonOut {
		return renderLinkJSON(dev, opts.profileID, opts.mappings)
	}

	if dev.Type == coreadapter.AdapterTypeMessenger && len(opts.mappings) > 0 {
		fmt.Printf("Linked %s to %s with %d mapping(s)\n",
			opts.deviceName, opts.profileID, len(opts.mappings))
	} else {
		fmt.Printf("Linked %s to %s\n", opts.deviceName, opts.profileID)
	}
	return nil
}

func runAddMapping(opts linkOpts) error {
	channelID, action, err := parseMapping(opts.addMapping)
	if err != nil {
		return err
	}

	err = messengerManager.AddMapping(opts.deviceName, opts.profileID, channelID, action)
	if err != nil {
		if msgtypes.IsMappingConflict(err) {
			_, _ = fmt.Fprintf(noteWriter(opts.jsonOut), "Error: %s\n", err)
			return err
		}
		return err
	}

	if opts.jsonOut {
		data := map[string]any{
			keyDevice:    opts.deviceName,
			keyProfile:   opts.profileID,
			"channel_id": channelID,
			"action":     action,
			"operation":  "add_mapping",
		}
		return emitDoc(data)
	}

	fmt.Printf("Added mapping %s=%s for %s -> %s\n",
		channelID, action, opts.deviceName, opts.profileID)
	return nil
}

func runRemoveMapping(opts linkOpts) error {
	err := messengerManager.RemoveMapping(opts.deviceName, opts.profileID, opts.removeMapping)
	if err != nil {
		return err
	}

	if opts.jsonOut {
		data := map[string]any{
			keyDevice:    opts.deviceName,
			keyProfile:   opts.profileID,
			"channel_id": opts.removeMapping,
			"operation":  "remove_mapping",
		}
		return emitDoc(data)
	}

	fmt.Printf("Removed mapping for channel '%s' from %s -> %s\n",
		opts.removeMapping, opts.deviceName, opts.profileID)
	return nil
}

func runSetDefaultAction(opts linkOpts) error {
	err := messengerManager.SetDefaultAction(opts.deviceName, opts.profileID, opts.defaultAction)
	if err != nil {
		return err
	}

	if opts.jsonOut {
		data := map[string]any{
			keyDevice:        opts.deviceName,
			keyProfile:       opts.profileID,
			"default_action": opts.defaultAction,
			"operation":      "set_default_action",
		}
		return emitDoc(data)
	}

	fmt.Printf("Set default action '%s' for %s -> %s\n",
		opts.defaultAction, opts.deviceName, opts.profileID)
	return nil
}

func parseMappings(raw []string) (map[string]string, error) {
	result := make(map[string]string)
	for _, m := range raw {
		channelID, action, err := parseMapping(m)
		if err != nil {
			return nil, err
		}
		result[channelID] = action
	}
	return result, nil
}

func parseMapping(raw string) (string, string, error) {
	parts := strings.SplitN(raw, "=", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf(
			"invalid mapping format '%s': expected 'channel_id=action'", raw)
	}
	return parts[0], parts[1], nil
}

func isLinkAlreadyExists(err error) bool {
	if e, ok := err.(*msgtypes.MessengerError); ok {
		return e.Code == msgtypes.ErrCodeLinkAlreadyExists
	}
	return false
}

func renderLinkDryRun(dev *coreadapter.Adapter, profileID string, mappings []string) error {
	fmt.Printf("Dry run: linking %s to %s\n\n", dev.Name, profileID)
	fmt.Printf("  Device:     %s (%s)\n", dev.Name, dev.Type)
	fmt.Printf("  Profile:    %s\n", profileID)
	if dev.IsLinkedToProfile(profileID) {
		fmt.Printf("  Status:     already linked\n")
	} else {
		fmt.Printf("  Status:     will be linked\n")
	}

	if dev.Type == coreadapter.AdapterTypeMessenger && len(mappings) > 0 {
		fmt.Printf("  Mappings:\n")
		for _, m := range mappings {
			fmt.Printf("    %s\n", m)
		}
	}

	fmt.Println()
	fmt.Println("No changes made. Remove --dry-run to link.")
	return nil
}

func renderLinkJSON(dev *coreadapter.Adapter, profileID string, mappings []string) error {
	data := map[string]any{
		keyDevice:  dev.Name,
		keyProfile: profileID,
		keyLinked:  true,
		"strategy": dev.Strategy,
	}
	if len(mappings) > 0 {
		data["mappings"] = mappings
	}
	return emitDoc(data)
}
