package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
)

type actionItem struct {
	name     string
	kind     string
	shortcut string
}

func (i actionItem) Title() string       { return i.name }
func (i actionItem) Description() string { return i.shortcut }
func (i actionItem) FilterValue() string { return i.name }

type ActionMenu struct {
	theme      theme.Theme
	instance   aws.Instance
	profile    string
	region     string
	list       list.Model
	remotePort textinput.Model
	localPort  textinput.Model
	form       bool
	focus      int
	width      int
	err        string
	pending    bool
}

func NewActionMenu(
	palette theme.Theme,
	instance aws.Instance,
	profile string,
	region string,
) *ActionMenu {
	items := []list.Item{
		actionItem{name: "Shell", kind: "shell", shortcut: "s"},
		actionItem{name: "Port-forward a la instancia", kind: "port-forward", shortcut: "p"},
		actionItem{name: "Port-forward a host remoto", kind: "remote-host", shortcut: "h"},
	}
	menu := newCompactList(palette, compactDelegate{theme: palette})
	menu.SetFilteringEnabled(false)
	menu.SetItems(items)
	remote := newPortInput("puerto remoto", "8080", palette)
	local := newPortInput("puerto local", "8080", palette)
	built := &ActionMenu{
		theme: palette, instance: instance, profile: profile, region: region,
		list: menu, remotePort: remote, localPort: local, width: dialogWidth(0),
	}
	built.resizeList()
	return built
}

func (m *ActionMenu) resizeList() { m.list.SetSize(max(1, m.width-6), len(m.list.Items())) }

func (m *ActionMenu) OpenLocal() {
	m.form = true
	m.focus = 0
	m.remotePort.Focus()
}

func (m *ActionMenu) Init() tea.Cmd { return nil }

func (m *ActionMenu) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = dialogWidth(value.Width)
		m.resizeList()
	case sessionStartFailed:
		m.pending = false
		m.err = value.err.Error()
		return m, nil
	case tea.KeyPressMsg:
		if value.String() == "esc" {
			if m.form {
				m.form = false
				m.err = ""
				m.remotePort.Blur()
				m.localPort.Blur()
				return m, nil
			}
			return m, func() tea.Msg { return popRequested{} }
		}
		if m.form {
			return m.updateForm(value)
		}
		kind := ""
		switch {
		case value.String() == "enter":
			if selected, ok := m.list.SelectedItem().(actionItem); ok {
				kind = selected.kind
			}
		case key.Matches(value, keyShell):
			kind = "shell"
		case key.Matches(value, keyForward):
			kind = "port-forward"
		case key.Matches(value, keyRemote):
			kind = "remote-host"
		}
		if kind != "" {
			if m.pending {
				return m, nil
			}
			switch kind {
			case "shell":
				return m, m.request("shell", 0, 0)
			case "port-forward":
				m.OpenLocal()
				return m, nil
			case "remote-host":
				m.pending = true
				return m, func() tea.Msg { return remoteScanRequested(m.instance) }
			}
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *ActionMenu) updateForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "tab", "shift+tab", "up", "down":
		m.focus = (m.focus + 1) % 2
		if m.focus == 0 {
			m.remotePort.Focus()
			m.localPort.Blur()
		} else {
			m.remotePort.Blur()
			m.localPort.Focus()
		}
		return m, nil
	case "enter":
		if m.pending {
			return m, nil
		}
		remote, remoteErr := parsePort(m.remotePort.Value())
		local, localErr := parsePort(m.localPort.Value())
		if remoteErr != nil || localErr != nil {
			m.err = "Los puertos deben estar entre 1 y 65535"
			return m, nil
		}
		return m, m.request("port-forward", remote, local)
	}
	var cmd tea.Cmd
	if m.focus == 0 {
		m.remotePort, cmd = m.remotePort.Update(msg)
	} else {
		m.localPort, cmd = m.localPort.Update(msg)
	}
	return m, cmd
}

func (m *ActionMenu) request(kind string, remote, local int) tea.Cmd {
	m.pending = true
	spec := ssm.Spec{
		Type: kind, Profile: m.profile, Region: m.region, InstanceID: m.instance.ID,
		RemotePort: remote, LocalPort: local,
	}
	return func() tea.Msg { return sessionRequested{instance: m.instance, spec: spec} }
}

func (m *ActionMenu) View() tea.View {
	title := "Acciones · " + displayInstance(m.instance)
	if m.form {
		lines := []string{
			m.theme.Muted.Render("Port-forward a la instancia"), "",
			formLabel(m.theme, "puerto remoto", m.focus == 0) + "  " + m.remotePort.View(),
			formLabel(m.theme, "puerto local ", m.focus == 1) + "  " + m.localPort.View(),
		}
		lines = append(lines, m.errorLines()...)
		lines = append(lines, "", renderHints(m.theme, "enter", "iniciar", "tab", "cambiar campo", "esc", "volver"))
		return tea.NewView(renderDialog(m.theme, m.width, title, lines...))
	}
	lines := append([]string{m.list.View()}, m.errorLines()...)
	lines = append(lines, "", renderHints(m.theme, "enter", "elegir", "esc", "cerrar"))
	return tea.NewView(renderDialog(m.theme, m.width, title, lines...))
}

func (m *ActionMenu) errorLines() []string {
	if m.err == "" {
		return nil
	}
	return []string{"", m.theme.Danger.Render("✗ " + m.err)}
}

// Resume re-enables the menu when it becomes the top view again.
func (m *ActionMenu) Resume() {
	m.pending = false
	m.err = ""
}

func (m *ActionMenu) SetTheme(value theme.Theme) { m.theme = value }

func (m *ActionMenu) isModal() {}

func newPortInput(placeholder, value string, palette theme.Theme) textinput.Model {
	input := textinput.New()
	input.Placeholder = placeholder
	input.CharLimit = 5
	input.SetWidth(8)
	input.SetValue(value)
	input.Prompt = ""
	input.SetStyles(inputStyles(input, palette))
	return input
}

// inputStyles colors typed text with the input role; the plain theme drops
// every color, including the input's defaults.
func inputStyles(input textinput.Model, palette theme.Theme) textinput.Styles {
	styles := input.Styles()
	if palette.Plain {
		styles.Focused = textinput.StyleState{}
		styles.Blurred = textinput.StyleState{}
		return styles
	}
	styles.Focused.Text = palette.Input
	styles.Focused.Prompt = palette.Input
	return styles
}

func parsePort(value string) (int, error) {
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid port %q", value)
	}
	return port, nil
}
