package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
)

type panelSession struct {
	session      ssm.Session
	instanceName string
	label        string
}

// name is what the panel shows: the label when there is one, otherwise the
// instance name.
func (p panelSession) name() string {
	if p.label != "" {
		return p.label
	}
	return p.instanceName
}

// SessionsPanel lists the background sessions under the base view. Root
// shows it while there are sessions; it takes keys only when focused (tab).
type SessionsPanel struct {
	theme    theme.Theme
	sessions []panelSession
	cursor   int
	offset   int
	focused  bool
	now      time.Time
	width    int
	height   int
}

func NewSessionsPanel(palette theme.Theme) SessionsPanel {
	return SessionsPanel{theme: palette, sessions: []panelSession{}, now: time.Now(), height: 3}
}

func (m SessionsPanel) Init() tea.Cmd { return nil }

func (m SessionsPanel) Update(msg tea.Msg) (SessionsPanel, tea.Cmd) {
	if press, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(press, keyDown):
			m.cursor = min(m.cursor+1, max(0, len(m.sessions)-1))
		case key.Matches(press, keyUp):
			m.cursor = max(0, m.cursor-1)
		}
		m.scroll()
	}
	return m, nil
}

// Len is the number of active sessions.
func (m *SessionsPanel) Len() int { return len(m.sessions) }

// rows is how many session rows fit under the title.
func (m *SessionsPanel) rows() int { return max(1, m.height-1) }

// scroll keeps the cursor inside the visible window.
func (m *SessionsPanel) scroll() {
	rows := m.rows()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+rows {
		m.offset = m.cursor - rows + 1
	}
	m.offset = max(0, min(m.offset, len(m.sessions)-rows))
}

func (m SessionsPanel) View() tea.View {
	title := fmt.Sprintf("sesiones (%d)", len(m.sessions))
	if m.focused {
		title = m.theme.Accent.Render(title)
	} else {
		title = m.theme.Muted.Render(title)
	}
	lines := []string{title}
	nameWidth, typeWidth, timeWidth := 24, 0, 8
	typeWidth = flexWidth(m.width, 10, 1, nameWidth, timeWidth)
	end := min(len(m.sessions), m.offset+m.rows())
	for index := m.offset; index < end; index++ {
		entry := m.sessions[index]
		lines = append(lines, renderRow(
			m.theme, m.width, m.focused && index == m.cursor,
			cell{text: "●", width: 1, style: m.theme.Success},
			cell{text: entry.name(), width: nameWidth},
			cell{text: sessionTarget(entry.session.Spec), width: typeWidth, style: m.theme.Muted},
			cell{text: elapsed(m.now.Sub(entry.session.StartedAt)), width: timeWidth, style: m.theme.Muted, right: true},
		))
	}
	return tea.NewView(fitBlock(strings.Join(lines, "\n"), max(1, m.width)))
}

// sessionTarget describes what a session connects to.
func sessionTarget(spec ssm.Spec) string {
	switch spec.Type {
	case "port-forward":
		return fmt.Sprintf("localhost:%d → %d", spec.LocalPort, spec.RemotePort)
	case "remote-host":
		return fmt.Sprintf("localhost:%d → %s:%d", spec.LocalPort, spec.Host, spec.RemotePort)
	}
	return "shell"
}

// HelpKeys lists the panel shortcuts shown while it is focused.
func (m *SessionsPanel) HelpKeys() []key.Binding {
	return []key.Binding{keyKill, keyMark, bind("esc", "volver a la lista", "esc")}
}

func (m *SessionsPanel) Add(session ssm.Session, instanceName, label string) {
	m.sessions = append(m.sessions, panelSession{session: session, instanceName: instanceName, label: label})
	m.cursor = len(m.sessions) - 1
	m.scroll()
}

func (m *SessionsPanel) Remove(id string) {
	for index, session := range m.sessions {
		if session.session.ID != id {
			continue
		}
		m.sessions = append(m.sessions[:index], m.sessions[index+1:]...)
		break
	}
	m.cursor = min(m.cursor, max(0, len(m.sessions)-1))
	m.scroll()
}

func (m *SessionsPanel) SelectedID() string {
	if len(m.sessions) == 0 {
		return ""
	}
	return m.sessions[m.cursor].session.ID
}

// Selected returns the highlighted session and its instance name.
func (m *SessionsPanel) Selected() (ssm.Session, string, bool) {
	if len(m.sessions) == 0 {
		return ssm.Session{}, "", false
	}
	entry := m.sessions[m.cursor]
	return entry.session, entry.instanceName, true
}

func (m *SessionsPanel) Done(id string) <-chan error {
	for _, entry := range m.sessions {
		if entry.session.ID == id {
			return entry.session.Done
		}
	}
	return nil
}

// SetSize sets the width and the total height (title plus rows).
func (m *SessionsPanel) SetSize(width, height int) {
	m.width, m.height = width, max(2, height)
	m.scroll()
}

// SetFocused shows the cursor and highlights the title while the panel has
// the keyboard.
func (m *SessionsPanel) SetFocused(focused bool) { m.focused = focused }

func (m *SessionsPanel) SetNow(now time.Time) { m.now = now }

func (m *SessionsPanel) SetTheme(value theme.Theme) { m.theme = value }

func elapsed(duration time.Duration) string {
	if duration < 0 {
		duration = 0
	}
	total := int(duration.Round(time.Second).Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, (total/60)%60, total%60)
}
