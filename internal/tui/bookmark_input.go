package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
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
	input.Prompt = ""
	input.SetStyles(inputStyles(input, palette))
	input.Focus()
	return &BookmarkNameInput{
		theme: palette, bookmark: bookmark, name: input, validate: validate, width: dialogWidth(0),
	}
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
		m.width = dialogWidth(value.Width)
		m.name.SetWidth(m.width - 18)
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
	lines := []string{m.theme.Muted.Render(target), "", formLabel(m.theme, "nombre", true) + "  " + m.name.View()}
	if m.err != "" {
		lines = append(lines, "", m.theme.Danger.Render("✗ "+m.err))
	}
	lines = append(lines, "", renderHints(m.theme, "enter", "guardar", "esc", "cancelar"))
	return tea.NewView(renderDialog(m.theme, m.width, "Guardar sesión como bookmark", lines...))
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
