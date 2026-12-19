package tui

import (
	"fmt"
	"io"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
	"github.com/victorruiz/ssm-manager/internal/theme"
)

const homeHelp = "[enter] abrir  [/] filtro  [Tab] sesiones  [q] salir"

// homeItem is either the "explore AWS profiles" entry (bookmark == nil) or a
// configured bookmark.
type homeItem struct{ bookmark *appconfig.Bookmark }

func (i homeItem) FilterValue() string {
	if i.bookmark == nil {
		return "Explorar perfiles AWS"
	}
	return bookmarkHomeLabel(*i.bookmark)
}

type homeDelegate struct{ theme theme.Theme }

func (d homeDelegate) Height() int                         { return 1 }
func (d homeDelegate) Spacing() int                        { return 0 }
func (d homeDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d homeDelegate) Render(w io.Writer, m list.Model, index int, raw list.Item) {
	item, ok := raw.(homeItem)
	if !ok {
		return
	}
	line := " " + d.theme.Header.Render("▸ Explorar perfiles AWS…")
	if item.bookmark != nil {
		line = " ★ " + bookmarkHomeLabel(*item.bookmark)
	}
	if index == m.Index() {
		line = d.theme.Selected.Render(line)
	}
	fmt.Fprint(w, line)
}

// bookmarkHomeLabel reuses Bookmark.Label for simple bookmarks and summarizes
// multi-tunnel bookmarks by their tunnel count.
func bookmarkHomeLabel(bookmark appconfig.Bookmark) string {
	if len(bookmark.Tunnels) == 0 {
		return bookmark.Label()
	}
	instance := bookmark.InstanceName
	if instance == "" {
		instance = bookmark.InstanceID
	}
	tunnels := "túneles"
	if len(bookmark.Tunnels) == 1 {
		tunnels = "túnel"
	}
	return fmt.Sprintf("%-20s %d %-10s via %s", bookmark.Name, len(bookmark.Tunnels), tunnels, instance)
}

// HomeView is the base view when bookmarks are configured: it lists them
// next to an entry that opens the dynamic AWS profile explorer.
type HomeView struct {
	theme  theme.Theme
	list   list.Model
	width  int
	height int
}

func NewHomeView(palette theme.Theme, bookmarks []appconfig.Bookmark) *HomeView {
	model := list.New([]list.Item{}, homeDelegate{theme: palette}, 1, 1)
	model.SetShowTitle(false)
	model.SetShowStatusBar(false)
	model.SetShowPagination(false)
	model.SetShowHelp(false)
	model.SetFilteringEnabled(true)
	model.Styles.Filter.Focused.Prompt = palette.Header
	model.Styles.Filter.Blurred.Prompt = palette.Header
	model.Styles.Filter.Focused.Text = palette.Input
	model.Styles.Filter.Blurred.Text = palette.Input
	model.Styles.Filter.Cursor.Color = palette.Input.GetForeground()
	model.DisableQuitKeybindings()
	view := &HomeView{theme: palette, list: model}
	view.SetBookmarks(bookmarks)
	return view
}

// SetBookmarks replaces the listed bookmarks, keeping the explore entry first.
func (m *HomeView) SetBookmarks(bookmarks []appconfig.Bookmark) {
	items := make([]list.Item, 0, len(bookmarks)+1)
	items = append(items, homeItem{})
	for index := range bookmarks {
		bookmark := bookmarks[index]
		items = append(items, homeItem{bookmark: &bookmark})
	}
	m.list.SetItems(items)
}

func (m *HomeView) Init() tea.Cmd { return nil }

func (m *HomeView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(value.Width, value.Height)
	case tea.KeyPressMsg:
		if m.list.SettingFilter() {
			break
		}
		switch value.String() {
		case "esc", "q":
			if value.String() == "esc" && m.list.IsFiltered() {
				break
			}
			return m, tea.Quit
		case "enter":
			item, ok := m.list.SelectedItem().(homeItem)
			if !ok {
				return m, nil
			}
			if item.bookmark == nil {
				return m, func() tea.Msg { return exploreRequested{} }
			}
			bookmark := *item.bookmark
			return m, func() tea.Msg { return bookmarkRequested(bookmark) }
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *HomeView) View() tea.View {
	header := m.theme.Header.Render("ssm-manager │ bookmarks")
	content := lipgloss.JoinVertical(lipgloss.Left, header, m.list.View(), m.theme.HelpBar.Render(homeHelp))
	content = fitBlock(content, max(1, m.width-2))
	if m.theme.Plain {
		return tea.NewView(content)
	}
	return tea.NewView(m.theme.Border.Width(max(1, m.width-2)).Render(content))
}

func (m *HomeView) SetSize(width, height int) {
	m.width, m.height = width, height
	headerHeight := lipgloss.Height(m.theme.Header.Render("ssm-manager │ bookmarks"))
	helpHeight := lipgloss.Height(m.theme.HelpBar.Render(homeHelp))
	m.list.SetSize(max(1, width-2), max(1, height-headerHeight-helpHeight-2))
}

func (m *HomeView) SetTheme(value theme.Theme) {
	m.theme = value
	m.list.SetDelegate(homeDelegate{theme: value})
}

// Filtering reports whether the user is typing a filter, so global shortcuts
// stay out of the way.
func (m *HomeView) Filtering() bool { return m.list.SettingFilter() }
