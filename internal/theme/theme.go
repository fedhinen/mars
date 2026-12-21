// Package theme centralizes every visual choice used by the TUI.
//
// The palette is deliberately small: text, a muted tone for secondary
// information, one accent reserved for focus and the current location, a
// subtle selection background, and semantic colors used only for status
// glyphs and short status messages. Nothing in the TUI depends on color
// alone: selection and focus also carry a glyph (›) so the plain fallback
// stays usable.
package theme

import (
	"image/color"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

type Theme struct {
	// Text is ordinary content. Strong is emphasized content (bold).
	Text   lipgloss.Style
	Strong lipgloss.Style
	// Muted is secondary information: column headers, metadata, hints.
	Muted lipgloss.Style
	// Accent marks focus and the current location; use it sparingly.
	Accent lipgloss.Style
	// SelectedRow is the background of the highlighted row; Cursor is the
	// › glyph that marks it independently of color.
	SelectedRow lipgloss.Style
	Cursor      lipgloss.Style
	// Rule draws the thin separators between screen regions.
	Rule lipgloss.Style
	// Key and KeyDesc style the help footer.
	Key     lipgloss.Style
	KeyDesc lipgloss.Style
	// Semantic roles, for glyphs and status messages only.
	Success lipgloss.Style
	Danger  lipgloss.Style
	Warning lipgloss.Style
	// Dim renders the screen behind a modal dialog.
	Dim lipgloss.Style
	// Border frames modal dialogs; regular views have no border.
	Border lipgloss.Style
	// Input is the text typed into fields.
	Input lipgloss.Style
	// Planet and Moon color the two bodies of the logo mark, with the
	// palette in assets/logo: rust for the planet, ink for Phobos.
	Planet lipgloss.Style
	Moon   lipgloss.Style

	Plain   bool
	Profile colorprofile.Profile
}

func New(out io.Writer, env []string, noColor, dark bool) Theme {
	profile := colorprofile.Detect(out, env)
	termDumb := false
	envNoColor := false
	for _, value := range env {
		termDumb = termDumb || strings.EqualFold(value, "TERM=dumb")
		envNoColor = envNoColor || strings.HasPrefix(value, "NO_COLOR=")
	}
	plain := noColor || envNoColor || termDumb || profile <= colorprofile.ASCII
	if plain {
		// Unstyled fallback: every style is empty and the TUI relies on
		// glyphs (›, ●, ✓, ✗) and layout alone. Dialogs keep an uncolored
		// frame so they stay distinguishable from the screen behind them.
		return Theme{Plain: true, Profile: profile, Border: lipgloss.NewStyle().Border(lipgloss.NormalBorder())}
	}

	// Lip Gloss v2 replaced the old AdaptiveColor value with LightDark plus an
	// explicit output color profile. Keeping this selection here gives the same
	// light/dark semantics while colorprofile.Convert provides the required
	// TrueColor -> ANSI256 -> ANSI degradation.
	adaptive := func(light, darkValue color.Color) color.Color {
		return profile.Convert(lipgloss.LightDark(dark)(light, darkValue))
	}
	accent := adaptive(lipgloss.Color("#0057C2"), lipgloss.Color("#6CC4FF"))
	// Muted keeps at least 4.5:1 against the usual white/black backgrounds.
	muted := adaptive(lipgloss.Color("#666666"), lipgloss.Color("#9A9A9A"))
	rule := adaptive(lipgloss.Color("#D0D0D0"), lipgloss.Color("#3A3A3A"))
	// Selection: a soft tinted background with an explicit foreground so the
	// row keeps a high contrast whatever the terminal's default text color.
	selectedBg := adaptive(lipgloss.Color("#E3ECFA"), lipgloss.Color("#22324A"))
	selectedFg := adaptive(lipgloss.Color("#0B1F3A"), lipgloss.Color("#F2F6FC"))
	// Status roles stay fixed (green/red/yellow); only their tone adapts so the
	// semantic meaning survives both light and dark backgrounds.
	success := adaptive(lipgloss.Color("#0A7D2C"), lipgloss.Color("#3ECF5E"))
	danger := adaptive(lipgloss.Color("#B00020"), lipgloss.Color("#FF6B6B"))
	warning := adaptive(lipgloss.Color("#8A6D00"), lipgloss.Color("#E5C100"))
	border := adaptive(lipgloss.Color("#8A8A8A"), lipgloss.Color("#626262"))
	dim := adaptive(lipgloss.Color("#B8B8B8"), lipgloss.Color("#4A4A4A"))
	planet := adaptive(lipgloss.Color("#C2410C"), lipgloss.Color("#F0703A"))
	moon := adaptive(lipgloss.Color("#1C1C1C"), lipgloss.Color("#ECECEC"))

	return Theme{
		Text:        lipgloss.NewStyle(),
		Strong:      lipgloss.NewStyle().Bold(true),
		Muted:       lipgloss.NewStyle().Foreground(muted),
		Accent:      lipgloss.NewStyle().Bold(true).Foreground(accent),
		SelectedRow: lipgloss.NewStyle().Background(selectedBg).Foreground(selectedFg),
		Cursor:      lipgloss.NewStyle().Bold(true).Foreground(accent),
		Rule:        lipgloss.NewStyle().Foreground(rule),
		Key:         lipgloss.NewStyle().Bold(true),
		KeyDesc:     lipgloss.NewStyle().Foreground(muted),
		Success:     lipgloss.NewStyle().Foreground(success),
		Danger:      lipgloss.NewStyle().Foreground(danger),
		Warning:     lipgloss.NewStyle().Foreground(warning),
		Dim:         lipgloss.NewStyle().Foreground(dim),
		Border:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border),
		Input:       lipgloss.NewStyle().Foreground(accent),
		Planet:      lipgloss.NewStyle().Foreground(planet),
		Moon:        lipgloss.NewStyle().Foreground(moon),
		Profile:     profile,
	}
}

func NewTheme() Theme {
	return New(os.Stdout, os.Environ(), false, true)
}
