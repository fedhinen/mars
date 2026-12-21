package tui

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fedhinen/mars/internal/logo"
	"github.com/fedhinen/mars/internal/theme"
)

// Shared building blocks for the screen chrome (header, rules, footer) and
// for list rows. Views render only their body; Root composes the rest.

const (
	appName     = "mars"
	cursorGlyph = "›"
	crumbSep    = " › "
	// columnGap separates the cells of a row.
	columnGap = "  "
	// cursorWidth is the width of the "› " prefix every row reserves.
	cursorWidth = 2
)

// cell is one column of a row. text is fitted (and padded) to width; right
// aligns it to the right edge of the column.
type cell struct {
	text  string
	width int
	style lipgloss.Style
	right bool
}

// renderRow draws a list row as a single styled unit: a cursor glyph when
// selected, then each cell. The selection background is inherited by every
// cell, so inner colors (status glyphs) never cut the highlight, and the row
// is padded to width so the highlight spans the whole line.
func renderRow(t theme.Theme, width int, selected bool, cells ...cell) string {
	base := lipgloss.NewStyle()
	prefix := strings.Repeat(" ", cursorWidth)
	if selected {
		base = t.SelectedRow
		prefix = cursorGlyph + " "
	}
	var b strings.Builder
	b.WriteString(t.Cursor.Inherit(base).Render(prefix))
	used := cursorWidth
	for index, column := range cells {
		if index > 0 {
			b.WriteString(base.Render(columnGap))
			used += len(columnGap)
		}
		text := padCell(fit(column.text, column.width), column.width, column.right)
		b.WriteString(column.style.Inherit(base).Render(text))
		used += column.width
	}
	if width > used {
		b.WriteString(base.Render(strings.Repeat(" ", width-used)))
	}
	return ansi.Truncate(b.String(), max(1, width), "…")
}

// flexWidth returns the width left for the flexible column of a row once
// the cursor, the fixed columns and the gaps between all columns are taken.
func flexWidth(total, minimum int, fixed ...int) int {
	used := cursorWidth + len(columnGap)*len(fixed)
	for _, width := range fixed {
		used += width
	}
	return max(minimum, total-used)
}

func padCell(value string, width int, right bool) string {
	gap := width - ansi.StringWidth(value)
	if gap <= 0 {
		return value
	}
	if right {
		return strings.Repeat(" ", gap) + value
	}
	return value + strings.Repeat(" ", gap)
}

// renderHeader draws "mars › a › b" with the current location in the
// accent color and optional metadata aligned to the right.
func renderHeader(t theme.Theme, width int, crumbs []string, meta string) string {
	parts := []string{t.Strong.Render(appName)}
	for index, crumb := range crumbs {
		style := t.Muted
		if index == len(crumbs)-1 {
			style = t.Accent
		}
		parts = append(parts, style.Render(crumb))
	}
	left := strings.Join(parts, t.Muted.Render(crumbSep))
	if meta == "" {
		return ansi.Truncate(left, width, "…")
	}
	right := t.Muted.Render(meta)
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return ansi.Truncate(left+"  "+right, width, "…")
	}
	return left + strings.Repeat(" ", gap) + right
}

// logoBlockHeight is the height of renderLogo: a blank line, then the mark.
const logoBlockHeight = logo.Height + 1

// renderLogo draws the mars mark with its name, for the start screens. It
// ends with a newline; the space below comes from the content that follows
// (a state body's leading blank line, or a list's filter line).
func renderLogo(t theme.Theme) string {
	banner := logo.Banner(t.Planet, t.Moon, t.Strong.Render(appName), t.Muted.Render("sesiones de AWS Systems Manager"))
	lines := strings.Split(banner, "\n")
	for index, line := range lines {
		lines[index] = "  " + line
	}
	return "\n" + strings.Join(lines, "\n") + "\n"
}

func renderRule(t theme.Theme, width int) string {
	return t.Rule.Render(strings.Repeat("─", max(1, width)))
}

// renderHints draws inline key hints ("enter guardar · esc cancelar") for
// dialogs, from key/description pairs.
func renderHints(t theme.Theme, pairs ...string) string {
	items := make([]string, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		items = append(items, t.Key.Render(pairs[index])+" "+t.KeyDesc.Render(pairs[index+1]))
	}
	return strings.Join(items, t.Muted.Render(" · "))
}

// renderDialog frames a modal dialog. title is emphasized; the frame is the
// only border left in the interface.
func renderDialog(t theme.Theme, width int, title string, lines ...string) string {
	body := append([]string{t.Strong.Render(title), ""}, lines...)
	content := fitBlock(strings.Join(body, "\n"), max(1, width-6))
	return t.Border.Width(width).Padding(1, 2).Render(content)
}

// dialogWidth sizes a dialog for the terminal width.
func dialogWidth(terminalWidth int) int {
	if terminalWidth <= 0 {
		return 58
	}
	return min(64, max(40, terminalWidth-8))
}

// formLabel marks the focused field of a form with the cursor glyph so focus
// is visible without color.
func formLabel(t theme.Theme, label string, focused bool) string {
	if focused {
		return t.Cursor.Render(cursorGlyph) + " " + t.Strong.Render(label)
	}
	return "  " + t.Muted.Render(label)
}

// newCompactList builds the list model shared by every view: one-line rows
// drawn by the view's delegate, filtering with "/", and no built-in title,
// status bar, pagination or help (Root draws the chrome and the help).
func newCompactList(t theme.Theme, delegate list.ItemDelegate) list.Model {
	model := list.New([]list.Item{}, delegate, 1, 1)
	model.SetShowTitle(false)
	model.SetShowStatusBar(false)
	model.SetShowPagination(false)
	model.SetShowHelp(false)
	model.SetFilteringEnabled(true)
	model.FilterInput.Prompt = "/ "
	styleCompactList(&model, t)
	model.DisableQuitKeybindings()
	return model
}

func styleCompactList(model *list.Model, t theme.Theme) {
	model.Styles.Filter.Focused.Prompt = t.Accent
	model.Styles.Filter.Blurred.Prompt = t.Muted
	model.Styles.Filter.Focused.Text = t.Input
	model.Styles.Filter.Blurred.Text = t.Input
	model.Styles.Filter.Cursor.Color = t.Input.GetForeground()
	model.Styles.NoItems = t.Muted
}

// listMeta summarizes a list's position and filter for the header, e.g.
// `3/42 · filtro "web"`.
func listMeta(model list.Model) string {
	parts := []string{}
	if total := len(model.VisibleItems()); total > 0 {
		parts = append(parts, strconv.Itoa(model.Index()+1)+"/"+strconv.Itoa(total))
	}
	if model.IsFiltered() {
		parts = append(parts, `filtro "`+model.FilterValue()+`"`)
	}
	return strings.Join(parts, " · ")
}

// splitListView separates the list's first line (the filter input while
// filtering, blank otherwise) from its rows, so views can draw a column
// header between them.
func splitListView(model list.Model) (string, string) {
	view := model.View()
	filter, rows, found := strings.Cut(view, "\n")
	if !found {
		return "", view
	}
	return filter, rows
}

// stateBody renders a loading, empty or error message for a view body.
func stateBody(style lipgloss.Style, text string) string {
	return "\n  " + style.Render(text)
}

func fit(value string, width int) string {
	runes := []rune(strings.TrimSpace(value))
	if width <= 0 {
		return ""
	}
	if len(runes) <= width {
		return string(runes)
	}
	if width == 1 {
		return "…"
	}
	return string(runes[:width-1]) + "…"
}

func fitBlock(value string, width int) string {
	lines := strings.Split(value, "\n")
	for index, line := range lines {
		lines[index] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}

// padBlock returns exactly height lines: longer blocks are cut and shorter
// ones are filled with empty lines, so the chrome below stays in place.
func padBlock(value string, height int) string {
	lines := strings.Split(value, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}
