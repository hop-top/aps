// Package prompt is the single point where aps asks a person a
// question. Every interactive prompt goes through it so that a command
// run without a terminal (CI, a pipe, an agent) fails fast with a usage
// error naming the flag or argument that answers the question, instead
// of dying inside the prompt library with a raw terminal error.
package prompt

import (
	"fmt"
	"os"

	"github.com/charmbracelet/huh"
	"golang.org/x/term"
	"hop.top/kit/go/console/output"
)

// StdinIsTerminal reports whether stdin is an interactive terminal.
// Tests override it; a test binary may inherit a real terminal.
var StdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// Interactive reports whether a prompt can be shown: stdin is a
// terminal.
func Interactive() bool { return StdinIsTerminal() }

// Require returns nil when a prompt can be shown. Otherwise it returns
// a usage error (exit 2) that names answer, the flag or argument the
// caller must pass instead. Callers about to prompt on their own (for
// example a select) call it first.
func Require(answer string) error {
	if Interactive() {
		return nil
	}
	return &output.Error{
		Code:         output.CodeUsage,
		Message:      fmt.Sprintf("cannot prompt: stdin is not a terminal; %s is required", answer),
		SuggestedFix: fmt.Sprintf("pass %s", answer),
		ExitCode:     2,
	}
}

// Confirm prompts the user with a yes/no question using huh.
// Returns true if confirmed, false otherwise. Defaults to false.
// Without a terminal it returns the usage error from Require naming
// bypass, the flag (for example "--force") that skips the question.
func Confirm(title, bypass string) (bool, error) {
	if err := Require(bypass); err != nil {
		return false, err
	}
	var confirmed bool
	err := huh.NewConfirm().
		Title(title).
		Affirmative("Yes").
		Negative("No").
		Value(&confirmed).
		Run()
	if err != nil {
		return false, err
	}
	return confirmed, nil
}

// Select prompts the user to pick one of options. Without a terminal it
// returns the usage error from Require naming answer, the flag or
// argument that supplies the choice.
func Select(title, answer string, options []huh.Option[string], value *string) error {
	if err := Require(answer); err != nil {
		return err
	}
	if err := huh.NewSelect[string]().
		Title(title).
		Options(options...).
		Value(value).
		Run(); err != nil {
		return fmt.Errorf("select %q: %w", title, err)
	}
	return nil
}
