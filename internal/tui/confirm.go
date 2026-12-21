package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/fedhinen/mars/internal/theme"
)

// quitConfirmed is sent when the user confirms leaving with active sessions.
type quitConfirmed struct{}

// Confirm is a yes/no dialog. y or enter sends yes; n or esc closes it.
type Confirm struct {
	theme   theme.Theme
	title   string
	message string
	yes     tea.Msg
	width   int
}

func NewConfirm(palette theme.Theme, title, message string, yes tea.Msg) *Confirm {
	return &Confirm{theme: palette, title: title, message: message, yes: yes, width: dialogWidth(0)}
}

func (m *Confirm) Init() tea.Cmd { return nil }

func (m *Confirm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = dialogWidth(value.Width)
	case tea.KeyPressMsg:
		switch value.String() {
		case "y", "enter":
			yes := m.yes
			return m, func() tea.Msg { return yes }
		case "n", "esc":
			return m, func() tea.Msg { return popRequested{} }
		}
	}
	return m, nil
}

func (m *Confirm) View() tea.View {
	return tea.NewView(renderDialog(
		m.theme, m.width, m.title, m.message, "",
		renderHints(m.theme, "y", "sí", "n", "no"),
	))
}

func (m *Confirm) SetTheme(value theme.Theme) { m.theme = value }

func (m *Confirm) isModal() {}
