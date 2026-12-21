package logo

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestBodiesNeverShareACell(t *testing.T) {
	t.Parallel()
	for row := range Height {
		planetRunes, moonRunes := []rune(planet[row]), []rune(moon[row])
		if len(planetRunes) != Width || len(moonRunes) != Width {
			t.Fatalf("row %d widths = %d/%d, want %d", row, len(planetRunes), len(moonRunes), Width)
		}
		for column := range Width {
			if planetRunes[column] != ' ' && moonRunes[column] != ' ' {
				t.Errorf("row %d column %d holds both bodies", row, column)
			}
		}
	}
}

func TestLinesKeepWidthWithAndWithoutColor(t *testing.T) {
	t.Parallel()
	plain := Lines(lipgloss.NewStyle(), lipgloss.NewStyle())
	colored := Lines(
		lipgloss.NewStyle().Foreground(lipgloss.Color("#C2410C")),
		lipgloss.NewStyle().Foreground(lipgloss.Color("#ECECEC")),
	)
	for row := range Height {
		if strings.Contains(plain[row], "\x1b") {
			t.Errorf("plain row %d has escape codes: %q", row, plain[row])
		}
		if got := ansi.StringWidth(plain[row]); got != Width {
			t.Errorf("plain row %d width = %d, want %d", row, got, Width)
		}
		if got := ansi.Strip(colored[row]); got != plain[row] {
			t.Errorf("colored row %d = %q, want %q", row, got, plain[row])
		}
	}
}

func TestBannerCentersTextBesideTheMark(t *testing.T) {
	t.Parallel()
	lines := strings.Split(Banner(lipgloss.NewStyle(), lipgloss.NewStyle(), "mars", "versión dev"), "\n")
	if len(lines) != Height {
		t.Fatalf("banner height = %d, want %d", len(lines), Height)
	}
	if !strings.HasSuffix(lines[1], "   mars") || !strings.HasSuffix(lines[2], "   versión dev") {
		t.Fatalf("text not centered beside the mark:\n%s", strings.Join(lines, "\n"))
	}
	for index, line := range lines {
		if line != strings.TrimRight(line, " ") {
			t.Errorf("line %d has trailing spaces: %q", index, line)
		}
	}
}
