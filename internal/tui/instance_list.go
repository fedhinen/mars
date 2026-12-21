package tui

import (
	"context"
	"fmt"
	"io"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/cache"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
)

type instanceItem struct{ instance aws.Instance }

func (i instanceItem) FilterValue() string {
	return i.instance.ID + " " + i.instance.Name + " " + i.instance.PrivateIP + " " + i.instance.Type
}

// instanceColumns are the widths of the instance table for a given width.
// The name takes the remaining space; the IP appears on wide terminals.
type instanceColumns struct{ name, id, ip, kind, state int }

const (
	instanceIDWidth    = 19
	instanceIPWidth    = 15
	instanceTypeWidth  = 11
	instanceStateWidth = 10
	instanceSSMWidth   = 3
	wideLayout         = 100
)

func columnsFor(width int) instanceColumns {
	columns := instanceColumns{id: instanceIDWidth, kind: instanceTypeWidth, state: instanceStateWidth}
	fixed := []int{columns.id, columns.kind, 1, columns.state, instanceSSMWidth}
	if width >= wideLayout {
		columns.ip = instanceIPWidth
		fixed = append(fixed, columns.ip)
	}
	columns.name = flexWidth(width, 8, fixed...)
	return columns
}

// cells lays out one row; header rows pass empty glyphs.
func (c instanceColumns) cells(
	name, id, ip, kind, glyph, state, ssm string,
	text, muted, glyphStyle, ssmStyle lipgloss.Style,
) []cell {
	cells := []cell{{text: name, width: c.name, style: text}, {text: id, width: c.id, style: muted}}
	if c.ip > 0 {
		cells = append(cells, cell{text: ip, width: c.ip, style: muted})
	}
	return append(cells,
		cell{text: kind, width: c.kind, style: muted},
		cell{text: glyph, width: 1, style: glyphStyle},
		cell{text: state, width: c.state, style: muted},
		cell{text: ssm, width: instanceSSMWidth, style: ssmStyle},
	)
}

type instanceDelegate struct{ theme theme.Theme }

func (d instanceDelegate) Height() int                         { return 1 }
func (d instanceDelegate) Spacing() int                        { return 0 }
func (d instanceDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d instanceDelegate) Render(w io.Writer, m list.Model, index int, raw list.Item) {
	item, ok := raw.(instanceItem)
	if !ok {
		return
	}
	instance := item.instance
	// One glyph for the state (● running, ○ otherwise) and one mark for SSM
	// reachability; color reinforces them but is never the only signal.
	glyph, glyphStyle := "○", d.theme.Warning
	switch instance.State {
	case "running":
		glyph, glyphStyle = "●", d.theme.Success
	case "stopped", "terminated":
		glyphStyle = d.theme.Danger
	}
	ssmMark, ssmStyle := "✗", d.theme.Danger
	text := d.theme.Text
	if instance.SSMAvailable {
		ssmMark, ssmStyle = "✓", d.theme.Success
	} else {
		// Without SSM there is nothing to do with the instance: dim it.
		text = d.theme.Muted
	}
	columns := columnsFor(m.Width())
	fmt.Fprint(w, renderRow(d.theme, m.Width(), index == m.Index(), columns.cells(
		displayInstance(instance), instance.ID, instance.PrivateIP, instance.Type,
		glyph, instance.State, ssmMark,
		text, d.theme.Muted, glyphStyle, ssmStyle,
	)...))
}

type InstanceList struct {
	ctx           context.Context
	inventory     aws.Inventory
	cache         cache.Store
	theme         theme.Theme
	profile       string
	region        string
	list          list.Model
	spinner       spinner.Model
	loading       bool
	cached        bool
	warning       string
	err           error
	width         int
	height        int
	refreshOnInit bool
}

func NewInstanceList(
	ctx context.Context,
	inventory aws.Inventory,
	store cache.Store,
	palette theme.Theme,
	profile string,
	region string,
) *InstanceList {
	return newInstanceList(ctx, inventory, store, palette, profile, region, false)
}

func NewFreshInstanceList(
	ctx context.Context,
	inventory aws.Inventory,
	store cache.Store,
	palette theme.Theme,
	profile string,
	region string,
) *InstanceList {
	return newInstanceList(ctx, inventory, store, palette, profile, region, true)
}

func newInstanceList(
	ctx context.Context,
	inventory aws.Inventory,
	store cache.Store,
	palette theme.Theme,
	profile string,
	region string,
	refreshOnInit bool,
) *InstanceList {
	return &InstanceList{
		ctx: ctx, inventory: inventory, cache: store, theme: palette,
		profile: profile, region: region, refreshOnInit: refreshOnInit,
		list:    newCompactList(palette, instanceDelegate{theme: palette}),
		spinner: newSpinner(palette), loading: true,
	}
}

func (m *InstanceList) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.load(m.refreshOnInit))
}

func (m *InstanceList) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case instancesLoaded:
		m.loading, m.err, m.cached, m.warning = false, value.err, value.cached, value.warning
		items := make([]list.Item, 0, len(value.instances))
		for _, instance := range value.instances {
			items = append(items, instanceItem{instance: instance})
		}
		cmd := m.list.SetItems(items)
		m.SetSize(m.width, m.height)
		return m, cmd
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(value)
		return m, cmd
	case tea.WindowSizeMsg:
		m.SetSize(value.Width, value.Height)
	case tea.KeyPressMsg:
		if m.list.SettingFilter() {
			break
		}
		switch {
		case key.Matches(value, keyBack):
			if m.list.IsFiltered() {
				m.list.ResetFilter()
				return m, nil
			}
			return m, func() tea.Msg { return popRequested{} }
		case key.Matches(value, keyRefresh):
			m.loading, m.err = true, nil
			return m, tea.Batch(m.spinner.Tick, m.load(true))
		case key.Matches(value, keyRegion):
			return m, func() tea.Msg { return regionChangeRequested{} }
		case value.String() == "enter":
			return m, m.withSSM(func(instance aws.Instance) tea.Msg { return actionsRequested(instance) })
		case key.Matches(value, keyShell):
			return m, m.withSSM(func(instance aws.Instance) tea.Msg {
				return sessionRequested{instance: instance, spec: ssm.Spec{
					Type: "shell", Profile: m.profile, Region: m.region, InstanceID: instance.ID,
				}}
			})
		case key.Matches(value, keyForward):
			return m, m.withSSM(func(instance aws.Instance) tea.Msg { return localForwardRequested(instance) })
		case key.Matches(value, keyRemote):
			return m, m.withSSM(func(instance aws.Instance) tea.Msg { return remoteScanRequested(instance) })
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// withSSM runs an action on the selected instance when SSM can reach it.
// Action keys are always consumed so they never fall through to the list's
// own bindings (h and g also page and jump there).
func (m *InstanceList) withSSM(message func(aws.Instance) tea.Msg) tea.Cmd {
	instance, ok := m.selected()
	if !ok || !instance.SSMAvailable {
		return nil
	}
	return func() tea.Msg { return message(instance) }
}

func (m *InstanceList) View() tea.View {
	switch {
	case m.loading:
		return tea.NewView(stateBody(m.theme.Muted, m.spinner.View()+" consultando instancias…"))
	case m.err != nil:
		return tea.NewView(stateBody(m.theme.Danger, "✗ "+m.err.Error()) +
			"\n\n  " + m.theme.Muted.Render("ctrl+r para reintentar · g para cambiar de región"))
	case len(m.list.Items()) == 0:
		return tea.NewView(stateBody(m.theme.Muted, "No hay instancias en esta región") +
			"\n\n  " + m.theme.Muted.Render("g para cambiar de región · ctrl+r para refrescar"))
	}
	filter, rows := splitListView(m.list)
	lines := []string{filter}
	if m.warning != "" {
		lines = append(lines, "  "+m.theme.Warning.Render("! cache inválida, se consultó AWS: "+m.warning))
	}
	columns := columnsFor(m.list.Width())
	lines = append(lines, renderRow(m.theme, m.list.Width(), false, columns.cells(
		"nombre", "id", "ip", "tipo", "", "estado", "ssm",
		m.theme.Muted, m.theme.Muted, m.theme.Muted, m.theme.Muted,
	)...), rows)
	return tea.NewView(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

func (m *InstanceList) SetTheme(value theme.Theme) {
	m.theme = value
	m.list.SetDelegate(instanceDelegate{theme: value})
	styleCompactList(&m.list, value)
	m.spinner.Style = value.Accent
}

// SetSize sets the body size: the column header (and the cache warning, if
// any) take lines above the list.
func (m *InstanceList) SetSize(width, height int) {
	m.width, m.height = width, height
	reserved := 1
	if m.warning != "" {
		reserved++
	}
	m.list.SetSize(max(1, width), max(1, height-reserved))
}

func (m *InstanceList) Crumbs() []string { return []string{m.profile, m.region} }

func (m *InstanceList) Meta() string {
	meta := listMeta(m.list)
	if m.cached {
		meta = joinMeta(meta, "cache")
	}
	return meta
}

func (m *InstanceList) HelpKeys() []key.Binding {
	actions := []key.Binding{enterKey("acciones"), keyShell, keyForward, keyRemote}
	if instance, ok := m.selected(); !ok || !instance.SSMAvailable {
		// Nothing can be done with this instance: hide its actions.
		actions = nil
	}
	return append(actions, keyRegion, keyRefresh)
}

func (m *InstanceList) hostsPanel() {}

// Filtering reports whether the user is typing a filter, so global shortcuts
// stay out of the way.
func (m *InstanceList) Filtering() bool { return m.list.SettingFilter() }

func (m *InstanceList) selected() (aws.Instance, bool) {
	item, ok := m.list.SelectedItem().(instanceItem)
	return item.instance, ok
}

func (m *InstanceList) load(refresh bool) tea.Cmd {
	return func() tea.Msg {
		key := cache.Key("instances", m.profile, m.region)
		warning := ""
		if !refresh {
			cached := []aws.Instance{}
			hit, err := m.cache.Load(key, &cached)
			if hit {
				return instancesLoaded{instances: cached, cached: true}
			}
			if err != nil {
				// A corrupt or unreadable cache is a miss: query AWS and keep
				// the cache error only as a warning.
				warning = err.Error()
			}
		}
		instances, err := m.inventory.Instances(m.ctx, m.profile, m.region)
		if err == nil {
			err = m.cache.Save(key, instances)
		}
		return instancesLoaded{instances: instances, warning: warning, err: err}
	}
}

func joinMeta(parts ...string) string {
	out := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if out != "" {
			out += " · "
		}
		out += part
	}
	return out
}
