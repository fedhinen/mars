package cli

import (
	"os"

	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/logo"
	"github.com/fedhinen/mars/internal/theme"
	appversion "github.com/fedhinen/mars/internal/version"
	"github.com/spf13/cobra"
)

func init() {
	cobra.AddTemplateFunc("marsVersion", versionBanner)
}

// versionTemplate prints the logo mark next to the name and version.
const versionTemplate = "{{marsVersion .}}\n"

// versionBanner renders `mars --version`. Colors follow the same rules as
// the TUI (--no-color, NO_COLOR, TERM=dumb, pipes), so redirected output is
// plain text.
func versionBanner(cmd *cobra.Command) string {
	out := cmd.OutOrStdout()
	noColor, _ := cmd.Flags().GetBool("no-color")
	dark := true
	if !noColor && isInteractiveTerminal(cmd.InOrStdin(), out) {
		in, _ := cmd.InOrStdin().(*os.File)
		file, _ := out.(*os.File)
		dark = lipgloss.HasDarkBackground(in, file)
	}
	palette := theme.New(out, os.Environ(), noColor, dark)
	return logo.Banner(palette.Planet, palette.Moon,
		palette.Strong.Render("mars"),
		palette.Muted.Render("versión "+appversion.Version),
	)
}
