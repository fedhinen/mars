package tui

import (
	"context"
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/theme"
)

// titledItem is a list item with a name and a secondary detail.
type titledItem interface {
	Title() string
	Description() string
}

type profileItem struct{ profile aws.Profile }

func (i profileItem) Title() string       { return i.profile.Name }
func (i profileItem) Description() string { return optionalRegion(i.profile.Region) }
func (i profileItem) FilterValue() string { return i.profile.Name + " " + i.profile.Region }

type regionItem string

func (i regionItem) Title() string       { return string(i) }
func (i regionItem) Description() string { return "" }
func (i regionItem) FilterValue() string { return string(i) }

// compactDelegate draws a titledItem on one line: the name, then the detail
// in the muted tone.
type compactDelegate struct{ theme theme.Theme }

func (d compactDelegate) Height() int                         { return 1 }
func (d compactDelegate) Spacing() int                        { return 0 }
func (d compactDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d compactDelegate) Render(w io.Writer, m list.Model, index int, raw list.Item) {
	item, ok := raw.(titledItem)
	if !ok {
		return
	}
	titleWidth := 32
	fmt.Fprint(w, renderRow(d.theme, m.Width(), index == m.Index(),
		cell{text: item.Title(), width: titleWidth},
		cell{text: item.Description(), width: flexWidth(m.Width(), 1, titleWidth), style: d.theme.Muted},
	))
}

// selectList is the loading/error/list body shared by the profile and region
// pickers.
type selectList struct {
	theme   theme.Theme
	list    list.Model
	spinner spinner.Model
	loading bool
	err     error
	what    string
}

func newSelectList(palette theme.Theme, what string) selectList {
	return selectList{
		theme: palette, list: newCompactList(palette, compactDelegate{theme: palette}),
		spinner: newSpinner(palette), loading: true, what: what,
	}
}

func newSpinner(palette theme.Theme) spinner.Model {
	return spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(palette.Accent))
}

func (s *selectList) body(loading string) string {
	switch {
	case s.loading:
		return stateBody(s.theme.Muted, s.spinner.View()+" "+loading)
	case s.err != nil:
		return stateBody(s.theme.Danger, "✗ No se pudieron cargar "+s.what+": "+s.err.Error()) +
			"\n\n  " + s.theme.Muted.Render("ctrl+r para reintentar")
	case len(s.list.Items()) == 0:
		return stateBody(s.theme.Muted, "No hay "+s.what+" para mostrar")
	}
	return s.list.View()
}

// handleKey covers the keys common to both pickers. It returns done=true
// when the key was consumed.
func (s *selectList) handleKey(press tea.KeyPressMsg, reload func() tea.Cmd) (tea.Cmd, bool) {
	if s.list.SettingFilter() {
		return nil, false
	}
	switch {
	case key.Matches(press, keyBack):
		if s.list.IsFiltered() {
			s.list.ResetFilter()
			return nil, true
		}
		return func() tea.Msg { return popRequested{} }, true
	case key.Matches(press, keyRefresh):
		s.loading, s.err = true, nil
		return tea.Batch(s.spinner.Tick, reload()), true
	}
	return nil, false
}

func (s *selectList) setTheme(value theme.Theme) {
	s.theme = value
	s.list.SetDelegate(compactDelegate{theme: value})
	styleCompactList(&s.list, value)
	s.spinner.Style = value.Accent
}

type ProfileSelect struct {
	selectList
	ctx       context.Context
	inventory aws.Inventory
}

func NewProfileSelect(ctx context.Context, inventory aws.Inventory, palette theme.Theme) *ProfileSelect {
	return &ProfileSelect{selectList: newSelectList(palette, "perfiles"), ctx: ctx, inventory: inventory}
}

func (m *ProfileSelect) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.load()) }

func (m *ProfileSelect) load() tea.Cmd {
	return func() tea.Msg {
		profiles, err := m.inventory.Profiles(m.ctx)
		return profilesLoaded{profiles: profiles, err: err}
	}
}

func (m *ProfileSelect) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case profilesLoaded:
		m.loading, m.err = false, value.err
		items := make([]list.Item, 0, len(value.profiles))
		for _, profile := range value.profiles {
			items = append(items, profileItem{profile: profile})
		}
		return m, m.list.SetItems(items)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(value)
		return m, cmd
	case tea.KeyPressMsg:
		if cmd, done := m.handleKey(value, m.load); done {
			return m, cmd
		}
		if value.String() == "enter" && !m.list.SettingFilter() {
			if selected, ok := m.list.SelectedItem().(profileItem); ok {
				return m, func() tea.Msg { return profileChosen(selected.profile) }
			}
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *ProfileSelect) View() tea.View {
	body := m.body("leyendo ~/.aws/config…")
	if m.loading {
		// Profiles load at startup, so the loading state doubles as the
		// start screen.
		body = renderLogo(m.theme) + body
	}
	return tea.NewView(body)
}

func (m *ProfileSelect) SetSize(width, height int)  { m.list.SetSize(max(1, width), max(1, height)) }
func (m *ProfileSelect) SetTheme(value theme.Theme) { m.setTheme(value) }
func (m *ProfileSelect) Crumbs() []string           { return []string{"perfiles"} }
func (m *ProfileSelect) Meta() string               { return listMeta(m.list) }
func (m *ProfileSelect) Filtering() bool            { return m.list.SettingFilter() }
func (m *ProfileSelect) HelpKeys() []key.Binding {
	return []key.Binding{enterKey("elegir"), keyRefresh}
}

type RegionSelect struct {
	selectList
	ctx       context.Context
	inventory aws.Inventory
	profile   string
}

func NewRegionSelect(
	ctx context.Context,
	inventory aws.Inventory,
	palette theme.Theme,
	profile string,
) *RegionSelect {
	return &RegionSelect{
		selectList: newSelectList(palette, "regiones"), ctx: ctx, inventory: inventory, profile: profile,
	}
}

func (m *RegionSelect) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.load()) }

func (m *RegionSelect) load() tea.Cmd {
	return func() tea.Msg {
		regions, err := m.inventory.Regions(m.ctx, m.profile)
		return regionsLoaded{regions: regions, err: err}
	}
}

func (m *RegionSelect) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case regionsLoaded:
		m.loading, m.err = false, value.err
		items := make([]list.Item, 0, len(value.regions))
		for _, region := range value.regions {
			items = append(items, regionItem(region))
		}
		return m, m.list.SetItems(items)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(value)
		return m, cmd
	case tea.KeyPressMsg:
		if cmd, done := m.handleKey(value, m.load); done {
			return m, cmd
		}
		if value.String() == "enter" && !m.list.SettingFilter() {
			if selected, ok := m.list.SelectedItem().(regionItem); ok {
				return m, func() tea.Msg { return regionChosen(selected) }
			}
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *RegionSelect) View() tea.View {
	return tea.NewView(m.body("consultando regiones…"))
}

func (m *RegionSelect) SetSize(width, height int)  { m.list.SetSize(max(1, width), max(1, height)) }
func (m *RegionSelect) SetTheme(value theme.Theme) { m.setTheme(value) }
func (m *RegionSelect) Crumbs() []string           { return []string{m.profile, "región"} }
func (m *RegionSelect) Meta() string               { return listMeta(m.list) }
func (m *RegionSelect) Filtering() bool            { return m.list.SettingFilter() }
func (m *RegionSelect) HelpKeys() []key.Binding {
	return []key.Binding{enterKey("elegir"), keyRefresh}
}

func optionalRegion(region string) string {
	if strings.TrimSpace(region) == "" {
		return "sin región predeterminada"
	}
	return region
}
