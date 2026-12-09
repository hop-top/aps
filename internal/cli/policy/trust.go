package policy

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	kitcli "hop.top/kit/go/console/cli"
)

func newTrustCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "trust",
		Short: "Manage inbound trust verification policy",
		Long:  `Configure trust verification for inbound A2A requests using DID-based identity.`,
	}

	cmd.AddCommand(newTrustSetCmd())
	cmd.AddCommand(newTrustShowCmd())

	// T-0648 — intermediate node for depth-3 leaves below.
	kitcli.SetHierarchical(cmd)

	return cmd
}

func newTrustSetCmd() *cobra.Command {
	var (
		requireIdentity bool
		allowedIssuers  string
	)

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set trust verification policy for a profile",
		Long: `Configure trust verification for inbound A2A requests.

When require-identity is set, the A2A server will reject requests
without a valid X-Agent-DID header. Optionally restrict to specific
DIDs via --allowed-issuers.

Profile is supplied via the tool-level --profile global:
  aps --profile worker policy trust set --require-identity
  aps --profile worker policy trust set --require-identity --allowed-issuers "did:key:z6Mk..."
  aps --profile worker policy trust set --require-identity=false

--dry-run prints the plan and writes nothing.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --profile from the tool-level global.
			profileID := globals.Profile()
			if profileID == "" {
				return fmt.Errorf("--profile is required")
			}
			if _, err := core.LoadProfile(profileID); err != nil {
				return fmt.Errorf("failed to load profile %s: %w", profileID, err)
			}

			var issuers []string
			if allowedIssuers != "" {
				for _, s := range strings.Split(allowedIssuers, ",") {
					s = strings.TrimSpace(s)
					if s != "" {
						issuers = append(issuers, s)
					}
				}
			}

			if done, err := dryrun.Preview(cmd,
				map[string]any{
					"profile":          profileID,
					"require_identity": requireIdentity,
					"allowed_issuers":  nonNil(issuers),
				},
				dryrun.Effect("update", "profile:"+profileID, true, "enable capability agntcy-trust"),
				dryrun.Effect("update", "profile:"+profileID, true, "set trust policy"),
			); done {
				return dryrun.Wrap(err)
			}

			// Add capability
			if err := core.AddCapabilityToProfile(profileID, "agntcy-trust"); err != nil {
				return fmt.Errorf("failed to add trust capability: %w", err)
			}

			profile, err := core.LoadProfile(profileID)
			if err != nil {
				return fmt.Errorf("failed to reload profile: %w", err)
			}

			profile.Trust = &core.TrustConfig{
				RequireIdentity: requireIdentity,
				AllowedIssuers:  issuers,
			}

			if err := core.SaveProfile(profile); err != nil {
				return fmt.Errorf("failed to save profile: %w", err)
			}

			w := cmd.OutOrStdout()
			if format := docFormat(cmd, false); format != "" {
				return renderDoc(w, format, trustDoc{
					Profile:         profileID,
					Configured:      true,
					RequireIdentity: requireIdentity,
					AllowedIssuers:  nonNil(issuers),
				})
			}

			_, _ = fmt.Fprintf(w, "Trust policy set for profile: %s\n", profileID)
			_, _ = fmt.Fprintf(w, "Require identity: %t\n", requireIdentity)
			if len(issuers) > 0 {
				_, _ = fmt.Fprintf(w, "Allowed issuers:  %s\n", strings.Join(issuers, ", "))
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&requireIdentity, "require-identity", false, "Require X-Agent-DID header on inbound requests")
	cmd.Flags().StringVar(&allowedIssuers, "allowed-issuers", "", "Comma-separated list of allowed DIDs")

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func newTrustShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show trust verification policy for a profile",
		Long: `Display the current trust verification policy configuration.

Profile is supplied via the tool-level --profile global:
  aps --profile worker policy trust show`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --profile from the tool-level global.
			profileID := globals.Profile()
			if profileID == "" {
				return fmt.Errorf("--profile is required")
			}
			profile, err := core.LoadProfile(profileID)
			if err != nil {
				return fmt.Errorf("failed to load profile %s: %w", profileID, err)
			}

			w := cmd.OutOrStdout()
			if format := docFormat(cmd, false); format != "" {
				doc := trustDoc{Profile: profileID, AllowedIssuers: []string{}}
				if profile.Trust != nil {
					doc.Configured = true
					doc.RequireIdentity = profile.Trust.RequireIdentity
					doc.AllowedIssuers = nonNil(profile.Trust.AllowedIssuers)
				}
				return renderDoc(w, format, doc)
			}

			if profile.Trust == nil {
				_, _ = fmt.Fprintf(w, "No trust policy configured for profile: %s\n", profileID)
				return nil
			}

			_, _ = fmt.Fprintf(w, "Trust policy for profile: %s\n", profileID)
			_, _ = fmt.Fprintf(w, "Require identity: %t\n", profile.Trust.RequireIdentity)
			if len(profile.Trust.AllowedIssuers) > 0 {
				_, _ = fmt.Fprintf(w, "Allowed issuers:\n")
				for _, issuer := range profile.Trust.AllowedIssuers {
					_, _ = fmt.Fprintf(w, "  - %s\n", issuer)
				}
			} else {
				_, _ = fmt.Fprintf(w, "Allowed issuers:  (any)\n")
			}

			return nil
		},
	}

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}
