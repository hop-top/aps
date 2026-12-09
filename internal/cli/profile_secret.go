package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/storage/secret"

	"hop.top/aps/internal/core"
)

// maxSecretBytes bounds a secret read from stdin.
const maxSecretBytes = 1 << 20

// profileSecretDoc is the structured result of the secret verbs: names
// and metadata only, never a value.
type profileSecretDoc struct {
	Profile string `json:"profile"           yaml:"profile"`
	Name    string `json:"name"              yaml:"name"`
	Set     bool   `json:"set,omitempty"     yaml:"set,omitempty"`
	Deleted bool   `json:"deleted,omitempty" yaml:"deleted,omitempty"`
}

// profileSecretCmd is the `aps profile secret` mid-level command group
// (set, delete, list).
var profileSecretCmd = &cobra.Command{
	Use:   "secret",
	Short: "Manage secrets in a profile's secret store",
}

// resolveSecretProfile picks the profile a secret command works on: the
// positional argument, else --profile, else $APS_PROFILE, else the user
// name ($USER, $USERNAME on Windows). The id must name an existing
// profile; nothing is created.
func resolveSecretProfile(positional string) (string, error) {
	id, source := positional, "the <profile> argument"
	switch {
	case id != "":
	case profileFromFlag() != "":
		id, source = profileFromFlag(), "--profile"
	case profileFromEnv() != "":
		id, source = profileFromEnv(), "APS_PROFILE"
	default:
		if id = os.Getenv("USER"); id == "" {
			id = os.Getenv("USERNAME")
		}
		source = "the user name ($USER)"
	}
	if id != "" {
		if _, err := core.LoadProfile(id); err == nil {
			return id, nil
		}
	}
	msg := fmt.Sprintf("no profile %q (taken from %s)", id, source)
	if id == "" {
		msg = "no profile given and no user name to fall back on"
	}
	return "", &output.Error{
		Code:         output.CodeUsage,
		Message:      msg,
		SuggestedFix: "pass a profile (aps profile secret <cmd> <profile> ...), --profile, or set APS_PROFILE; list them with: aps profile list",
		ExitCode:     2,
	}
}

// secretArgs splits the positional arguments into the optional profile
// and the secret NAME.
func secretArgs(args []string) (profile, name string) {
	if len(args) == 2 {
		return args[0], args[1]
	}
	return "", args[0]
}

// openProfileSecrets opens the configured secret store of the profile the
// command resolves to.
func openProfileSecrets(positional string) (secret.MutableStore, string, error) {
	profileID, err := resolveSecretProfile(positional)
	if err != nil {
		return nil, "", err
	}
	store, err := core.OpenProfileSecretStore(profileID)
	if err != nil {
		return nil, "", fmt.Errorf("opening secret store of profile %q: %w", profileID, err)
	}
	return store, profileID, nil
}

// readSecretValue reads a secret from in: a hidden prompt on a terminal,
// otherwise all of stdin with one trailing newline removed. An empty value
// is refused.
func readSecretValue(in io.Reader, prompt io.Writer, name string) ([]byte, error) {
	var val []byte
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		_, _ = fmt.Fprintf(prompt, "%s (hidden): ", name)
		b, err := term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(prompt)
		if err != nil {
			return nil, fmt.Errorf("reading secret: %w", err)
		}
		val = b
	} else {
		b, err := io.ReadAll(io.LimitReader(in, maxSecretBytes+1))
		if err != nil {
			return nil, fmt.Errorf("reading secret from stdin: %w", err)
		}
		if len(b) > maxSecretBytes {
			return nil, fmt.Errorf("secret exceeds %d bytes", maxSecretBytes)
		}
		s := strings.TrimSuffix(string(b), "\n")
		val = []byte(strings.TrimSuffix(s, "\r"))
	}
	if len(val) == 0 {
		return nil, errors.New("empty secret value: pipe the value on stdin")
	}
	return val, nil
}

var profileSecretSetCmd = &cobra.Command{
	Use:   "set [profile] <NAME>",
	Short: "Store a secret in a profile's secret store",
	Long: `Store the value read from stdin as secret NAME of the profile, through
the configured secrets.backend (the file backend edits the profile's
secrets.env in place, owner-only). A service binding refers to it as
--env NAME=secret:NAME.

The value is never an argument and is never printed: pipe it on stdin
(printf %s "$value" | aps profile secret set my-agent TELEGRAM_BOT_TOKEN), or
type it at the hidden prompt on a terminal. One trailing newline is removed.
An empty value, an unknown profile and a backend that cannot be written (the
env backend is read-only) are refused with nothing stored.

Profile: the optional first argument; without it --profile, then
$APS_PROFILE, then the user name ($USER, $USERNAME on Windows), first match
wins. The profile must exist; none is created.

Mutating: writes the secret store of the profile. Idempotent: setting the
same value again changes nothing.`,
	Args: cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		positional, name := secretArgs(args)
		store, profileID, err := openProfileSecrets(positional)
		if err != nil {
			return err
		}
		val, err := readSecretValue(cmd.InOrStdin(), cmd.ErrOrStderr(), name)
		if err != nil {
			return err
		}
		if err := store.Set(context.Background(), name, val); err != nil {
			return fmt.Errorf("storing secret %q for profile %q: %w", name, profileID, err)
		}
		return profileDocOut(cmd,
			func() (any, error) { return profileSecretDoc{Profile: profileID, Name: name, Set: true}, nil },
			func(w io.Writer) { _, _ = fmt.Fprintf(w, "secret %s set for profile %s\n", name, profileID) })
	},
}

var profileSecretDeleteCmd = &cobra.Command{
	Use:   "delete [profile] <NAME>",
	Short: "Remove a secret from a profile's secret store",
	Long: `Remove secret NAME from the profile's secret store (configured
secrets.backend). Services that bind it as secret:NAME fail to authenticate
until it is set again.

Profile: the optional first argument; without it --profile, then
$APS_PROFILE, then the user name ($USER, $USERNAME on Windows), first match
wins. The profile must exist; none is created.

Mutating: writes the secret store of the profile. Idempotent: removing a
secret that is not there is a no-op.`,
	Args: cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		positional, name := secretArgs(args)
		store, profileID, err := openProfileSecrets(positional)
		if err != nil {
			return err
		}
		if err := store.Delete(context.Background(), name); err != nil && !errors.Is(err, secret.ErrNotFound) {
			return fmt.Errorf("removing secret %q of profile %q: %w", name, profileID, err)
		}
		return profileDocOut(cmd,
			func() (any, error) { return profileSecretDoc{Profile: profileID, Name: name, Deleted: true}, nil },
			func(w io.Writer) { _, _ = fmt.Fprintf(w, "secret %s removed from profile %s\n", name, profileID) })
	},
}

var profileSecretListCmd = &cobra.Command{
	Use:   "list [profile]",
	Short: "List the secret names of a profile (never values)",
	Long: `Print the names of the secrets in the profile's secret store, one per
line, sorted. Values are never printed. With --format json|yaml it
prints a list of {profile, name} records, [] when there are none.

Profile: the optional first argument; without it --profile, then
$APS_PROFILE, then the user name ($USER, $USERNAME on Windows), first match
wins. The profile must exist; none is created.

Read-only. Idempotent.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		positional := ""
		if len(args) == 1 {
			positional = args[0]
		}
		store, profileID, err := openProfileSecrets(positional)
		if err != nil {
			return err
		}
		names, err := store.List(context.Background(), "")
		if err != nil {
			return fmt.Errorf("listing secrets of profile %q: %w", profileID, err)
		}
		sort.Strings(names)
		return profileDocOut(cmd,
			func() (any, error) {
				rows := make([]profileSecretDoc, 0, len(names))
				for _, n := range names {
					rows = append(rows, profileSecretDoc{Profile: profileID, Name: n})
				}
				return rows, nil
			},
			func(w io.Writer) {
				for _, n := range names {
					_, _ = fmt.Fprintln(w, n)
				}
			})
	},
}

func init() {
	profileCmd.AddCommand(profileSecretCmd)
	profileSecretCmd.AddCommand(profileSecretSetCmd)
	profileSecretCmd.AddCommand(profileSecretDeleteCmd)
	profileSecretCmd.AddCommand(profileSecretListCmd)

	_ = kitcli.SetExamples(profileSecretListCmd, []kitcli.Example{
		ex("List the secret names of a profile", "aps profile secret list alice"),
	})
	_ = kitcli.SetExamples(profileSecretSetCmd, []kitcli.Example{
		ex("Store a bot token from stdin", `printf %s "$TOKEN" | aps profile secret set alice TELEGRAM_BOT_TOKEN`),
	})
	_ = kitcli.SetNextSteps(profileSecretSetCmd, []kitcli.NextStep{
		ns("aps profile secret list alice", "confirm the name is stored"),
	})
	_ = kitcli.SetExamples(profileSecretDeleteCmd, []kitcli.Example{
		ex("Remove a stored secret", "aps profile secret delete alice TELEGRAM_BOT_TOKEN"),
	})
	_ = kitcli.SetNextSteps(profileSecretDeleteCmd, []kitcli.NextStep{
		ns("aps profile secret list alice", "confirm removal"),
	})

	kitcli.SetSideEffect(profileSecretListCmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(profileSecretListCmd, kitcli.IdempotencyYes)

	kitcli.SetSideEffect(profileSecretSetCmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(profileSecretSetCmd, kitcli.IdempotencyYes)
	kitcli.OptOutDryRun(profileSecretSetCmd)
	if err := kitcli.SetDryRunRationale(profileSecretSetCmd, "set stores one secret value read from stdin; the result is fully determined by the profile and name arguments, and a preview must not echo the value."); err != nil {
		panic(err)
	}
	kitcli.SetSideEffect(profileSecretDeleteCmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(profileSecretDeleteCmd, kitcli.IdempotencyYes)
	kitcli.OptOutDryRun(profileSecretDeleteCmd)
	if err := kitcli.SetDryRunRationale(profileSecretDeleteCmd, "delete removes a single named secret; the result is fully determined by the profile and name arguments."); err != nil {
		panic(err)
	}
}
