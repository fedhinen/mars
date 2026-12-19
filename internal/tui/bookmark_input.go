package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
	"github.com/victorruiz/ssm-manager/internal/ssm"
	"github.com/victorruiz/ssm-manager/internal/theme"
)

// BookmarkNameInput is the modal that names an active session before saving
// it as a bookmark.
type BookmarkNameInput struct {
	theme    theme.Theme
	bookmark appconfig.Bookmark
	name     textinput.Model
	validate func(appconfig.Bookmark) error
	width    int
	err      string
}

// NewBookmarkNameInput builds the modal for a session. validate checks the
// named bookmark (for example, that the name is not taken) before saving.
func NewBookmarkNameInput(
	palette theme.Theme,
	session ssm.Session,
	instanceName string,
	validate func(appconfig.Bookmark) error,
) *BookmarkNameInput {
	bookmark := bookmarkFromSession(session, instanceName)
	input := textinput.New()
	input.Placeholder = "nombre del bookmark"
	input.CharLimit = 64
	input.SetWidth(40)
	input.SetValue(suggestBookmarkName(bookmark))
	styles := input.Styles()
	styles.Focused.Text = palette.Input
	styles.Focused.Prompt = palette.Input
	input.SetStyles(styles)
	input.Focus()
	return &BookmarkNameInput{theme: palette, bookmark: bookmark, name: input, validate: validate, width: 58}
}

func bookmarkFromSession(session ssm.Session, instanceName string) appconfig.Bookmark {
	spec := session.Spec
	bookmark := appconfig.Bookmark{
		Type: appconfig.SessionType(spec.Type), Profile: spec.Profile, Region: spec.Region,
		InstanceID: spec.InstanceID, Host: spec.Host,
		RemotePort: spec.RemotePort, LocalPort: spec.LocalPort,
	}
	if instanceName != spec.InstanceID {
		bookmark.InstanceName = instanceName
	}
	return bookmark
}

// suggestBookmarkName returns <instance>-<type>-<localPort>, with spaces
// replaced so the name is easy to type.
func suggestBookmarkName(bookmark appconfig.Bookmark) string {
	instance := bookmark.InstanceName
	if instance == "" {
		instance = bookmark.InstanceID
	}
	parts := []string{strings.Join(strings.Fields(instance), "-"), string(bookmark.Type)}
	if bookmark.LocalPort > 0 {
		parts = append(parts, strconv.Itoa(bookmark.LocalPort))
	}
	return strings.Join(parts, "-")
}

func (m *BookmarkNameInput) Init() tea.Cmd { return textinput.Blink }

func (m *BookmarkNameInput) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = min(64, max(40, value.Width-8))
		m.name.SetWidth(m.width - 8)
		return m, nil
	case tea.KeyPressMsg:
		switch value.String() {
		case "esc":
			return m, func() tea.Msg { return popRequested{} }
		case "enter":
			bookmark := m.bookmark
			bookmark.Name = strings.TrimSpace(m.name.Value())
			if bookmark.Name == "" {
				m.err = "Escribe un nombre"
				return m, nil
			}
			if m.validate != nil {
				if err := m.validate(bookmark); err != nil {
					m.err = err.Error()
					return m, nil
				}
			}
			return m, func() tea.Msg { return bookmarkSaveRequested(bookmark) }
		}
	}
	var cmd tea.Cmd
	m.name, cmd = m.name.Update(msg)
	if _, typed := msg.(tea.KeyPressMsg); typed {
		m.err = ""
	}
	return m, cmd
}

func (m *BookmarkNameInput) View() tea.View {
	target := fmt.Sprintf("%s → localhost:%d", displayBookmarkTarget(m.bookmark), m.bookmark.LocalPort)
	body := lipgloss.JoinVertical(
		lipgloss.Left,
		m.theme.Header.Render("Guardar sesión como bookmark"),
		m.theme.Muted.Render(target),
		"",
		"nombre: "+m.name.View(),
		m.theme.Danger.Render(m.err),
		m.theme.HelpBar.Render("[enter] guardar  [esc] cancelar"),
	)
	if m.theme.Plain {
		return tea.NewView(body)
	}
	return tea.NewView(m.theme.Border.Width(m.width).Padding(1, 2).Render(body))
}

func displayBookmarkTarget(bookmark appconfig.Bookmark) string {
	instance := bookmark.InstanceName
	if instance == "" {
		instance = bookmark.InstanceID
	}
	if bookmark.Host != "" {
		return fmt.Sprintf("%s:%d via %s", bookmark.Host, bookmark.RemotePort, instance)
	}
	return fmt.Sprintf("%s:%d", instance, bookmark.RemotePort)
}

func (m *BookmarkNameInput) SetTheme(value theme.Theme) { m.theme = value }

func (m *BookmarkNameInput) isModal() {}
