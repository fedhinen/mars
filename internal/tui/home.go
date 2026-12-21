package tui

import (
	"fmt"
	"io"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/theme"
)

const exploreLabel = "Explorar perfiles AWS…"

// homeItem is either the "explore AWS profiles" entry (bookmark == nil) or a
// configured bookmark.
type homeItem struct{ bookmark *appconfig.Bookmark }

func (i homeItem) FilterValue() string {
	if i.bookmark == nil {
		return exploreLabel
	}
	kind, target := bookmarkColumns(*i.bookmark)
	return i.bookmark.Name + " " + kind + " " + target + " " + i.bookmark.Profile + " " + i.bookmark.Region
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
	selected := index == m.Index()
	if item.bookmark == nil {
		fmt.Fprint(w, renderRow(d.theme, m.Width(), selected,
			cell{text: "+", width: 1, style: d.theme.Accent},
			cell{text: exploreLabel, width: flexWidth(m.Width(), 1, 1), style: d.theme.Strong},
		))
		return
	}
	bookmark := *item.bookmark
	kind, target := bookmarkColumns(bookmark)
	nameWidth, kindWidth := 22, 12
	cells := []cell{
		{text: "★", width: 1, style: d.theme.Muted},
		{text: bookmark.Name, width: nameWidth},
		{text: kind, width: kindWidth, style: d.theme.Muted},
	}
	if m.Width() >= 100 {
		scopeWidth := 24
		targetWidth := flexWidth(m.Width(), 10, 1, nameWidth, kindWidth, scopeWidth)
		cells = append(cells,
			cell{text: target, width: targetWidth},
			cell{text: bookmark.Profile + " / " + bookmark.Region, width: scopeWidth, style: d.theme.Muted, right: true},
		)
	} else {
		cells = append(cells, cell{text: target, width: flexWidth(m.Width(), 10, 1, nameWidth, kindWidth)})
	}
	fmt.Fprint(w, renderRow(d.theme, m.Width(), selected, cells...))
}

// bookmarkColumns describes a bookmark as a short kind and its target.
// Multi-tunnel bookmarks are summarized by their tunnel count.
func bookmarkColumns(bookmark appconfig.Bookmark) (string, string) {
	instance := bookmark.InstanceName
	if instance == "" {
		instance = bookmark.InstanceID
	}
	if count := len(bookmark.Tunnels); count > 0 {
		noun := "túneles"
		if count == 1 {
			noun = "túnel"
		}
		return fmt.Sprintf("%d %s", count, noun), "via " + instance
	}
	switch bookmark.Type {
	case appconfig.SessionTypeShell:
		return "shell", instance
	case appconfig.SessionTypeForward:
		return "port-fwd", fmt.Sprintf("localhost:%d → %s:%d", bookmark.LocalPort, instance, bookmark.RemotePort)
	case appconfig.SessionTypeRemoteHost:
		return "host remoto", fmt.Sprintf(
			"localhost:%d → %s:%d via %s", bookmark.LocalPort, bookmark.Host, bookmark.RemotePort, instance,
		)
	}
	return string(bookmark.Type), instance
}

// HomeView is the base view when bookmarks are configured: it lists them
// after an entry that opens the dynamic AWS profile explorer.
type HomeView struct {
	theme  theme.Theme
	list   list.Model
	width  int
	height int
	// showLogo is set when the body has room for the logo above every row.
	showLogo bool
}

func NewHomeView(palette theme.Theme, bookmarks []appconfig.Bookmark) *HomeView {
	view := &HomeView{theme: palette, list: newCompactList(palette, homeDelegate{theme: palette})}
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
	m.layout()
}

func (m *HomeView) Init() tea.Cmd { return nil }

func (m *HomeView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if press, ok := msg.(tea.KeyPressMsg); ok && !m.list.SettingFilter() {
		switch press.String() {
		case "esc":
			// The home view is the base: esc only clears an applied filter.
			if m.list.IsFiltered() {
				m.list.ResetFilter()
			}
			return m, nil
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
	if m.showLogo {
		return tea.NewView(renderLogo(m.theme) + m.list.View())
	}
	return tea.NewView(m.list.View())
}

func (m *HomeView) SetSize(width, height int) {
	m.width, m.height = width, height
	m.layout()
}

// layout shows the logo only when the list still fits whole below it
// (its filter line plus every row), so it never pushes items to a new page.
func (m *HomeView) layout() {
	listHeight := m.height - logoBlockHeight
	m.showLogo = listHeight >= len(m.list.Items())+1
	if !m.showLogo {
		listHeight = m.height
	}
	m.list.SetSize(max(1, m.width), max(1, listHeight))
}

func (m *HomeView) SetTheme(value theme.Theme) {
	m.theme = value
	m.list.SetDelegate(homeDelegate{theme: value})
	styleCompactList(&m.list, value)
}

func (m *HomeView) Crumbs() []string { return []string{"bookmarks"} }
func (m *HomeView) Meta() string     { return listMeta(m.list) }

func (m *HomeView) HelpKeys() []key.Binding {
	return []key.Binding{enterKey("abrir")}
}

func (m *HomeView) hostsPanel() {}

// Filtering reports whether the user is typing a filter, so global shortcuts
// stay out of the way.
func (m *HomeView) Filtering() bool { return m.list.SettingFilter() }
