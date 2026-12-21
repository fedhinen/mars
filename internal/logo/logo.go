// Package logo draws the mars mark in the terminal: the planet with Phobos
// biting its upper-right edge, reduced to quadrant blocks. It follows the
// geometry in assets/logo (planet r84, moon r30 at 45°, bite r42) with the
// gap widened slightly so it survives at character resolution.
package logo

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Width and Height are the size of the mark in terminal cells.
const Width, Height = 9, 4

// The planet and the moon are separate layers so each can take its own
// color; they never share a cell, which keeps the gap between them clean.
var (
	planet = [Height]string{
		"  ▄▄▄    ",
		"▗████▙   ",
		"████████ ",
		"▝▀████▀▘ ",
	}
	moon = [Height]string{
		"      ▟█▙",
		"      ▝▀▘",
		"         ",
		"         ",
	}
)

type body int

const (
	bodyPlanet body = iota
	bodyMoon
	bodyNone
)

// Lines returns the mark, one string per row, every row exactly Width cells
// wide. planetStyle and moonStyle color each body; empty styles give the
// plain mark, which still reads without color.
func Lines(planetStyle, moonStyle lipgloss.Style) []string {
	styles := [...]lipgloss.Style{bodyPlanet: planetStyle, bodyMoon: moonStyle}
	lines := make([]string, Height)
	for row := range Height {
		planetRunes, moonRunes := []rune(planet[row]), []rune(moon[row])
		var b strings.Builder
		// Consecutive cells of the same body are rendered as one run.
		var run []rune
		current := bodyNone
		flush := func() {
			if current != bodyNone {
				b.WriteString(styles[current].Render(string(run)))
			} else {
				b.WriteString(string(run))
			}
			run = run[:0]
		}
		for column := range Width {
			glyph, body := ' ', bodyNone
			switch {
			case planetRunes[column] != ' ':
				glyph, body = planetRunes[column], bodyPlanet
			case moonRunes[column] != ' ':
				glyph, body = moonRunes[column], bodyMoon
			}
			if body != current {
				flush()
				current = body
			}
			run = append(run, glyph)
		}
		flush()
		lines[row] = b.String()
	}
	return lines
}

// Banner places text to the right of the mark, centered on its rows: the
// mark, a gap, then each text line (usually the name and a detail).
func Banner(planetStyle, moonStyle lipgloss.Style, text ...string) string {
	lines := Lines(planetStyle, moonStyle)
	offset := max(0, (Height-len(text))/2)
	for index, line := range text {
		row := offset + index
		if row >= Height {
			lines = append(lines, strings.Repeat(" ", Width)+"   "+line)
			continue
		}
		lines[row] += "   " + line
	}
	for index := range lines {
		lines[index] = strings.TrimRight(lines[index], " ")
	}
	return strings.Join(lines, "\n")
}
