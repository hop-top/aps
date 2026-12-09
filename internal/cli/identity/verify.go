package identity

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	idpkg "hop.top/aps/internal/agntcy/identity"
	kitcli "hop.top/kit/go/console/cli"
)

// NewVerifyCmd creates the identity verify command.
func NewVerifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify <did>",
		Short: "Verify and resolve a DID",
		Long: `Resolve a DID to its DID Document and display verification details.

Example:
  aps identity verify did:key:z6Mk...`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			did := args[0]

			doc, err := idpkg.ResolveDID(did)
			if err != nil {
				return fmt.Errorf("failed to resolve DID: %w", err)
			}

			w := cmd.OutOrStdout()
			if format := docFormat(cmd); format != "" {
				return renderDoc(w, format, verifyDoc{DID: did, Resolved: true, DIDDocument: plain(doc)})
			}

			_, _ = fmt.Fprintf(w, "DID: %s\n", did)
			_, _ = fmt.Fprintf(w, "Resolved: true\n")

			data, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				return fmt.Errorf("failed to format DID document: %w", err)
			}

			_, _ = fmt.Fprintf(w, "\nDID Document:\n%s\n", string(data))

			return nil
		},
	}

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}
