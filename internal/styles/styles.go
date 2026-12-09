// Package styles holds the shared terminal color and text styles of the aps CLI.
package styles

import (
	"image/color"
	"os"
	"strings"

	"github.com/mattn/go-isatty"

	"charm.land/lipgloss/v2"
)

// Palette — consistent across TUI + CLI
var (
	ColorTitle     = lipgloss.Color("205") // pink — headings
	ColorAccent    = lipgloss.Color("170") // light pink — selections, highlights
	ColorSuccess   = lipgloss.Color("42")  // green — confirmations
	ColorError     = lipgloss.Color("196") // red — errors
	ColorWarn      = lipgloss.Color("214") // orange — warnings
	ColorDim       = lipgloss.Color("240") // grey — secondary info
	ColorBuiltin   = lipgloss.Color("75")  // blue — builtin badges
	ColorManaged   = lipgloss.Color("114") // teal — managed badges
	ColorRef       = lipgloss.Color("179") // gold — reference badges
	ColorMessenger = lipgloss.Color("201") // magenta — messenger device badges
	ColorProtocol  = lipgloss.Color("75")  // blue — protocol device badges
	ColorDesktop   = lipgloss.Color("114") // teal — desktop device badges
	ColorMobile    = lipgloss.Color("179") // gold — mobile device badges
)

// Renderers
var (
	Title   = paint(lipgloss.NewStyle().Bold(true).Foreground(ColorTitle))
	Accent  = fg(ColorAccent)
	Success = fg(ColorSuccess)
	Error   = paint(lipgloss.NewStyle().Bold(true).Foreground(ColorError))
	Warn    = fg(ColorWarn)
	Dim     = fg(ColorDim)
	Bold    = paint(lipgloss.NewStyle().Bold(true))
)

// colorOn is decided once at start-up; lipgloss v2 renders escape
// sequences unconditionally, so plain output means plain styles.
var colorOn = colorEnabled(os.Getenv, os.Args[1:], stdoutIsTerminal())

func stdoutIsTerminal() bool {
	return isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// colorEnabled reports whether styled output is wanted. Order: NO_COLOR
// (any non-empty value, no-color.org) and --no-color win; then
// CLICOLOR_FORCE (explicit force, same switch kit honours); then TERM=dumb
// and a non-terminal stdout turn colour off.
func colorEnabled(getenv func(string) string, args []string, stdoutTTY bool) bool {
	if getenv("NO_COLOR") != "" {
		return false
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--no-color" || a == "--no-color=true" {
			return false
		}
	}
	if f := getenv("CLICOLOR_FORCE"); f != "" && f != "0" {
		return true
	}
	if getenv("TERM") == "dumb" {
		return false
	}
	return stdoutTTY
}

// paint returns s when colour is on and an unstyled style otherwise.
func paint(s lipgloss.Style) lipgloss.Style {
	if !colorOn {
		return lipgloss.NewStyle()
	}
	return s
}

// fg is a foreground-only style that honours the colour decision.
func fg(c color.Color) lipgloss.Style {
	return paint(lipgloss.NewStyle().Foreground(c))
}

// KindBadge renders a colored badge for capability kind
func KindBadge(kind string) string {
	switch kind {
	case "builtin":
		return fg(ColorBuiltin).Render("builtin")
	case "external":
		return fg(ColorDim).Render("external")
	default:
		return fg(ColorDim).Render(kind)
	}
}

// TypeBadge renders a colored badge for capability type (managed/reference)
func TypeBadge(typ string) string {
	switch typ {
	case "managed":
		return fg(ColorManaged).Render("managed")
	case "reference":
		return fg(ColorRef).Render("reference")
	default:
		return Dim.Render("--")
	}
}

// StatusDot renders a colored dot for enabled/disabled state
func StatusDot(enabled bool) string {
	if enabled {
		return fg(ColorSuccess).Render("●")
	}
	return fg(ColorDim).Render("○")
}

func DeviceTypeBadge(deviceType string) string {
	switch deviceType {
	case "messenger":
		return fg(ColorMessenger).Render("messenger")
	case "protocol":
		return fg(ColorProtocol).Render("protocol")
	case "desktop":
		return fg(ColorDesktop).Render("desktop")
	case "mobile":
		return fg(ColorMobile).Render("mobile")
	case "sense", "actuator":
		return Dim.Render(deviceType)
	default:
		return Dim.Render(deviceType)
	}
}

func DeviceStateBadge(state string) string {
	switch state {
	case "running":
		return fg(ColorSuccess).Render("● running")
	case "stopped":
		return fg(ColorDim).Render("○ stopped")
	case "starting":
		return fg(ColorWarn).Render("◐ starting")
	case "failed":
		return fg(ColorError).Render("● failed")
	default:
		return fg(ColorDim).Render("○ unknown")
	}
}

func DeviceStateDot(state string) string {
	switch state {
	case "running":
		return fg(ColorSuccess).Render("●")
	case "stopped":
		return fg(ColorDim).Render("○")
	case "starting":
		return fg(ColorWarn).Render("◐")
	case "failed":
		return fg(ColorError).Render("●")
	default:
		return fg(ColorDim).Render("○")
	}
}

func HealthBadge(health string) string {
	switch health {
	case "healthy":
		return fg(ColorSuccess).Render("healthy")
	case "unhealthy":
		return fg(ColorError).Render("unhealthy")
	default:
		return Dim.Render("--")
	}
}

func StrategyBadge(strategy string) string {
	switch strategy {
	case "subprocess":
		return Dim.Render("process")
	case "script":
		return Dim.Render("script")
	case "builtin":
		return fg(ColorBuiltin).Render("builtin")
	default:
		return Dim.Render(strategy)
	}
}

func ScopeBadge(scope string) string {
	switch scope {
	case "global":
		return Dim.Render("global")
	default:
		return Accent.Render(scope)
	}
}

// PresenceBadge renders a colored badge for device presence state.
func PresenceBadge(state string) string {
	switch state {
	case "online":
		return fg(ColorSuccess).Render("* online")
	case "away":
		return fg(ColorWarn).Render("~ away")
	case "offline":
		return fg(ColorDim).Render("o offline")
	case "linking":
		return fg(ColorBuiltin).Render(". linking")
	default:
		return Dim.Render("? " + state)
	}
}

// PresenceDot renders just the dot for compact presence display.
func PresenceDot(state string) string {
	switch state {
	case "online":
		return fg(ColorSuccess).Render("*")
	case "away":
		return fg(ColorWarn).Render("~")
	case "offline":
		return fg(ColorDim).Render("o")
	case "linking":
		return fg(ColorBuiltin).Render(".")
	default:
		return Dim.Render("?")
	}
}

// EventTypeBadge renders a colored badge for event type category.
func EventTypeBadge(eventType string) string {
	switch {
	case strings.HasPrefix(eventType, "profile."):
		return fg(ColorAccent).Render(eventType)
	case strings.HasPrefix(eventType, "action."):
		return fg(ColorBuiltin).Render(eventType)
	case strings.HasPrefix(eventType, "device."):
		return fg(ColorManaged).Render(eventType)
	case strings.HasPrefix(eventType, "workspace."):
		return Dim.Render(eventType)
	case strings.HasPrefix(eventType, "conflict"):
		return fg(ColorError).Render(eventType)
	default:
		return Dim.Render(eventType)
	}
}

// ResultBadge renders a colored badge for allow/deny results.
func ResultBadge(result string) string {
	switch result {
	case "allow":
		return fg(ColorSuccess).Render("ALLOW")
	case "deny":
		return fg(ColorError).Render("DENY")
	default:
		return Dim.Render(result)
	}
}

// ConflictStatusBadge renders a colored badge for conflict status.
func ConflictStatusBadge(status string) string {
	switch status {
	case "pending":
		return fg(ColorWarn).Render("pending")
	case "manual":
		return fg(ColorError).Render("manual")
	case "auto_resolved":
		return fg(ColorBuiltin).Render("auto-resolved")
	case "resolved":
		return fg(ColorSuccess).Render("resolved")
	default:
		return Dim.Render(status)
	}
}

// SessionStatusBadge renders a colored badge for session status.
func SessionStatusBadge(status string) string {
	switch status {
	case "active":
		return fg(ColorSuccess).Render("● active")
	case "inactive":
		return fg(ColorDim).Render("○ inactive")
	case "errored":
		return fg(ColorError).Render("● errored")
	default:
		return Dim.Render("? " + status)
	}
}

// TierBadge renders a colored badge for session tier.
func TierBadge(tier string) string {
	switch tier {
	case "premium":
		return fg(ColorAccent).Render(tier)
	case "standard":
		return fg(ColorBuiltin).Render(tier)
	default:
		return Dim.Render(tier)
	}
}

// RoleBadge renders a colored badge for a device role.
func RoleBadge(role string) string {
	switch role {
	case "owner":
		return paint(lipgloss.NewStyle().Foreground(ColorAccent).Bold(true)).Render("owner")
	case "collaborator":
		return fg(ColorBuiltin).Render("collaborator")
	case "viewer":
		return Dim.Render("viewer")
	default:
		return Dim.Render(role)
	}
}
