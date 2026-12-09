package a2a

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	a2apkg "hop.top/aps/internal/a2a"
	"hop.top/aps/internal/cli/globals"
	kitcli "hop.top/kit/go/console/cli"
)

func NewShowCardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show the Agent Card for a profile",
		Long:  `Display the A2A Agent Card for a specified profile.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --profile / --format from the tool-level
			// globals; no local shadow.
			profileID := globals.Profile()
			if profileID == "" {
				return errors.New("--profile is required")
			}

			profile, err := loadProfile(profileID)
			if err != nil {
				return err
			}

			card, err := a2apkg.GenerateAgentCardFromProfile(profile)
			if err != nil {
				return fmt.Errorf("failed to generate agent card: %w", err)
			}

			w := cmd.OutOrStdout()
			if format := docFormat(cmd); format != "" {
				return renderDoc(w, format, card, false)
			}
			_, _ = fmt.Fprintf(w, "Agent Card for Profile: %s\n", profile.ID)
			_, _ = fmt.Fprintf(w, "Display Name: %s\n", profile.DisplayName)
			_, _ = fmt.Fprintf(w, "URL: %s\n", card.URL)
			_, _ = fmt.Fprintf(w, "Transport: %s\n", card.PreferredTransport)
			if card.Description != "" {
				_, _ = fmt.Fprintf(w, "Description: %s\n", card.Description)
			}
			_, _ = fmt.Fprintf(w, "\nCapabilities:\n")
			_, _ = fmt.Fprintf(w, "  - Streaming: %v\n", card.Capabilities.Streaming)
			_, _ = fmt.Fprintf(w, "  - Push Notifications: %v\n", card.Capabilities.PushNotifications)
			_, _ = fmt.Fprintf(w, "  - State Transition History: %v\n", card.Capabilities.StateTransitionHistory)
			if len(card.Capabilities.Extensions) > 0 {
				_, _ = fmt.Fprintf(w, "  - Extensions: %d\n", len(card.Capabilities.Extensions))
			}
			return nil
		},
	}

	// T-0648 — kit 0.4 signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}
