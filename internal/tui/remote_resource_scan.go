package tui

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/cache"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
)

// configuredService marks resources that come from the config's targets.
const configuredService = "configurado"

const otherHostLabel = "Otro host…"

// resourceItem is a discovered or configured resource, or (other == true)
// the entry that opens the manual host form.
type resourceItem struct {
	resource aws.RemoteResource
	other    bool
}

func (i resourceItem) FilterValue() string {
	if i.other {
		return otherHostLabel
	}
	return i.resource.Service + " " + i.resource.Name + " " + i.resource.Engine + " " + i.resource.Host
}

// resourceColumns are the widths of the resource table; the endpoint takes
// the remaining space.
type resourceColumns struct{ kind, name, engine, host, port int }

func resourceColumnsFor(width int) resourceColumns {
	columns := resourceColumns{kind: 12, name: 22, engine: 14, port: 5}
	columns.host = flexWidth(width, 10, columns.kind, columns.name, columns.engine, columns.port)
	return columns
}

func (c resourceColumns) cells(kind, name, engine, host, port string, text, muted lipgloss.Style) []cell {
	return []cell{
		{text: kind, width: c.kind, style: muted},
		{text: name, width: c.name, style: text},
		{text: engine, width: c.engine, style: muted},
		{text: host, width: c.host, style: text},
		{text: port, width: c.port, style: muted, right: true},
	}
}

type resourceDelegate struct{ theme theme.Theme }

func (d resourceDelegate) Height() int                         { return 1 }
func (d resourceDelegate) Spacing() int                        { return 0 }
func (d resourceDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d resourceDelegate) Render(w io.Writer, m list.Model, index int, raw list.Item) {
	item, ok := raw.(resourceItem)
	if !ok {
		return
	}
	selected := index == m.Index()
	if item.other {
		fmt.Fprint(w, renderRow(d.theme, m.Width(), selected,
			cell{text: "+ " + otherHostLabel, width: flexWidth(m.Width(), 1), style: d.theme.Strong},
		))
		return
	}
	resource := item.resource
	fmt.Fprint(w, renderRow(d.theme, m.Width(), selected, resourceColumnsFor(m.Width()).cells(
		resource.Service, resource.Name, resource.Engine, resource.Host, strconv.Itoa(resource.Port),
		d.theme.Text, d.theme.Muted,
	)...))
}

type RemoteResourceScan struct {
	ctx       context.Context
	inventory aws.Inventory
	cache     cache.Store
	theme     theme.Theme
	instance  aws.Instance
	profile   string
	region    string
	list      list.Model
	localPort textinput.Model
	spinner   spinner.Model
	loading   bool
	focusPort bool
	width     int
	height    int
	warnings  []string
	err       string
	targets   []appconfig.Target
	// otherForm is the "Otro host…" form: host, remote port and local port.
	otherForm  bool
	otherFocus int
	otherHost  textinput.Model
	otherPort  textinput.Model
	otherLocal textinput.Model
}

func NewRemoteResourceScan(
	ctx context.Context,
	inventory aws.Inventory,
	store cache.Store,
	palette theme.Theme,
	instance aws.Instance,
	profile string,
	region string,
	targets []appconfig.Target,
) *RemoteResourceScan {
	model := newCompactList(palette, resourceDelegate{theme: palette})
	input := newPortInput("local", "", palette)
	host := textinput.New()
	host.Placeholder = "db.internal"
	host.CharLimit = 253
	host.SetWidth(40)
	host.Prompt = ""
	host.SetStyles(inputStyles(host, palette))
	return &RemoteResourceScan{
		ctx: ctx, inventory: inventory, cache: store, theme: palette,
		instance: instance, profile: profile, region: region, list: model,
		localPort: input, targets: targets, otherHost: host,
		otherPort:  newPortInput("remoto", "", palette),
		otherLocal: newPortInput("= remoto", "", palette),
		spinner:    newSpinner(palette),
		loading:    true,
	}
}

func (m *RemoteResourceScan) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.load(false))
}

func (m *RemoteResourceScan) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case resourcesLoaded:
		m.loading = false
		m.warnings = value.result.Warnings
		cmd := m.list.SetItems(m.items(value.result.Hosts))
		m.suggestPort()
		m.layout()
		return m, cmd
	case sessionStartFailed:
		m.err = value.err.Error()
		m.layout()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(value)
		return m, cmd
	case tea.WindowSizeMsg:
		m.SetSize(value.Width, value.Height)
	case tea.KeyPressMsg:
		if m.otherForm {
			return m.updateOtherForm(value)
		}
		if m.list.SettingFilter() {
			break
		}
		switch {
		case key.Matches(value, keyBack):
			switch {
			case m.focusPort:
				m.focusPort = false
				m.localPort.Blur()
				m.suggestPort()
			case m.list.IsFiltered():
				m.list.ResetFilter()
			default:
				return m, func() tea.Msg { return popRequested{} }
			}
			return m, nil
		case key.Matches(value, keyRefresh) && !m.focusPort:
			m.loading = true
			return m, tea.Batch(m.spinner.Tick, m.load(true))
		case value.String() == "tab":
			m.focusPort = !m.focusPort
			if m.focusPort {
				return m, m.localPort.Focus()
			}
			m.localPort.Blur()
			return m, nil
		case value.String() == "enter":
			if item, ok := m.list.SelectedItem().(resourceItem); ok && item.other {
				return m, m.openOtherForm()
			}
			return m, m.start()
		}
	}
	if m.focusPort {
		var cmd tea.Cmd
		m.localPort, cmd = m.localPort.Update(msg)
		return m, cmd
	}
	before := m.list.Index()
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	if before != m.list.Index() {
		m.suggestPort()
	}
	return m, cmd
}

// messages are the warning and error lines shown under the port field.
func (m *RemoteResourceScan) messages() []string {
	lines := []string{}
	if len(m.warnings) > 0 {
		text := fmt.Sprintf("! %d consultas AWS fallaron: %s", len(m.warnings), m.warnings[0])
		if len(m.warnings) == 1 {
			text = "! 1 consulta AWS falló: " + m.warnings[0]
		}
		lines = append(lines, "  "+m.theme.Warning.Render(text))
	}
	if m.err != "" {
		lines = append(lines, "  "+m.theme.Danger.Render("✗ "+m.err))
	}
	return lines
}

// layout gives the list the lines left by the column header, the port field
// and the messages.
func (m *RemoteResourceScan) layout() {
	// The column header, a blank line and the port field.
	reserved := 3 + len(m.messages())
	m.list.SetSize(max(1, m.width), max(1, m.height-reserved))
}

func (m *RemoteResourceScan) View() tea.View {
	if m.otherForm {
		inputs := m.otherInputs()
		lines := []string{"", "  " + m.theme.Strong.Render(otherHostLabel), ""}
		for index, label := range []string{"host         ", "puerto remoto", "puerto local "} {
			lines = append(lines, formLabel(m.theme, label, m.otherFocus == index)+"  "+inputs[index].View())
		}
		lines = append(lines, "", "  "+m.theme.Muted.Render("puerto local vacío = mismo que el remoto"))
		lines = append(lines, m.messages()...)
		return tea.NewView(strings.Join(lines, "\n"))
	}
	if m.loading {
		return tea.NewView(stateBody(m.theme.Muted,
			m.spinner.View()+" explorando RDS/Aurora, ElastiCache, DocumentDB y Amazon MQ…"))
	}
	header := renderRow(m.theme, m.list.Width(), false, resourceColumnsFor(m.list.Width()).cells(
		"tipo", "nombre", "engine", "endpoint", "puerto", m.theme.Muted, m.theme.Muted,
	)...)
	port := formLabel(m.theme, "puerto local", m.focusPort) + "  " + m.localPort.View()
	if !m.focusPort {
		port += m.theme.Muted.Render("  tab para cambiarlo")
	}
	filter, rows := splitListView(m.list)
	lines := append([]string{filter, header, rows, "", port}, m.messages()...)
	return tea.NewView(strings.Join(lines, "\n"))
}

func (m *RemoteResourceScan) SetSize(width, height int) {
	m.width, m.height = width, height
	m.layout()
}

func (m *RemoteResourceScan) SetTheme(value theme.Theme) {
	m.theme = value
	m.list.SetDelegate(resourceDelegate{theme: value})
	styleCompactList(&m.list, value)
	m.spinner.Style = value.Accent
}

func (m *RemoteResourceScan) Crumbs() []string {
	return []string{m.profile, m.region, displayInstance(m.instance), "recursos"}
}

func (m *RemoteResourceScan) Meta() string {
	if m.otherForm || m.loading {
		return ""
	}
	return listMeta(m.list)
}

func (m *RemoteResourceScan) HelpKeys() []key.Binding {
	switch {
	case m.otherForm:
		return []key.Binding{enterKey("iniciar"), bind("tab", "siguiente campo", "tab"), bind("esc", "volver a la lista", "esc")}
	case m.focusPort:
		return []key.Binding{enterKey("iniciar"), bind("tab", "volver a la lista", "tab")}
	}
	return []key.Binding{enterKey("iniciar"), bind("tab", "puerto local", "tab"), keyRefresh}
}

// Filtering reports whether the user is typing (filter or form fields), so
// global shortcuts stay out of the way.
func (m *RemoteResourceScan) Filtering() bool {
	return m.list.SettingFilter() || m.otherForm || m.focusPort
}

// items lists the discovered resources, then the configured targets, then
// the "Otro host…" entry.
func (m *RemoteResourceScan) items(discovered []aws.RemoteResource) []list.Item {
	items := make([]list.Item, 0, len(discovered)+len(m.targets)+1)
	for _, resource := range discovered {
		items = append(items, resourceItem{resource: resource})
	}
	for _, target := range m.targets {
		items = append(items, resourceItem{resource: aws.RemoteResource{
			Name: target.Name, Service: configuredService, Host: target.Host, Port: target.RemotePort,
		}})
	}
	return append(items, resourceItem{other: true})
}

func (m *RemoteResourceScan) openOtherForm() tea.Cmd {
	m.otherForm, m.otherFocus, m.err = true, 0, ""
	m.focusPort = false
	m.localPort.Blur()
	m.otherPort.Blur()
	m.otherLocal.Blur()
	return m.otherHost.Focus()
}

func (m *RemoteResourceScan) otherInputs() []*textinput.Model {
	return []*textinput.Model{&m.otherHost, &m.otherPort, &m.otherLocal}
}

func (m *RemoteResourceScan) updateOtherForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	inputs := m.otherInputs()
	switch msg.String() {
	case "esc":
		m.otherForm, m.err = false, ""
		m.layout()
		for _, input := range inputs {
			input.Blur()
		}
		return m, nil
	case "tab", "down", "shift+tab", "up":
		step := 1
		if msg.String() == "shift+tab" || msg.String() == "up" {
			step = len(inputs) - 1
		}
		inputs[m.otherFocus].Blur()
		m.otherFocus = (m.otherFocus + step) % len(inputs)
		return m, inputs[m.otherFocus].Focus()
	case "enter":
		return m, m.startOther()
	}
	var cmd tea.Cmd
	*inputs[m.otherFocus], cmd = inputs[m.otherFocus].Update(msg)
	return m, cmd
}

// startOther validates the manual host form. An empty local port reuses the
// remote port.
func (m *RemoteResourceScan) startOther() tea.Cmd {
	host := strings.TrimSpace(m.otherHost.Value())
	if host == "" || strings.ContainsAny(host, " \t") {
		m.err = "Escribe un host válido (sin espacios)"
		return nil
	}
	remote, err := parsePort(m.otherPort.Value())
	if err != nil {
		m.err = "El puerto remoto debe estar entre 1 y 65535"
		return nil
	}
	local := remote
	if strings.TrimSpace(m.otherLocal.Value()) != "" {
		if local, err = parsePort(m.otherLocal.Value()); err != nil {
			m.err = "El puerto local debe estar entre 1 y 65535"
			return nil
		}
	}
	m.err = ""
	return m.request(host, remote, local)
}

func (m *RemoteResourceScan) request(host string, remote, local int) tea.Cmd {
	spec := ssm.Spec{
		Type: "remote-host", Profile: m.profile, Region: m.region,
		InstanceID: m.instance.ID, Host: host, RemotePort: remote, LocalPort: local,
	}
	return func() tea.Msg { return sessionRequested{instance: m.instance, spec: spec} }
}

func (m *RemoteResourceScan) suggestPort() {
	item, ok := m.list.SelectedItem().(resourceItem)
	if ok && !item.other && !m.focusPort {
		m.localPort.SetValue(strconv.Itoa(item.resource.Port))
	}
}

func (m *RemoteResourceScan) start() tea.Cmd {
	item, ok := m.list.SelectedItem().(resourceItem)
	if !ok || item.other {
		return nil
	}
	local, err := parsePort(m.localPort.Value())
	if err != nil {
		m.err = "El puerto local debe estar entre 1 y 65535"
		m.layout()
		return nil
	}
	return m.request(item.resource.Host, item.resource.Port, local)
}

func (m *RemoteResourceScan) load(refresh bool) tea.Cmd {
	return func() tea.Msg {
		key := cache.Key("resources", m.profile, m.region, m.instance.VPCID)
		cacheWarning := ""
		if !refresh {
			cached := aws.DiscoveryResult{Hosts: []aws.RemoteResource{}, Warnings: []string{}}
			if hit, err := m.cache.Load(key, &cached); hit {
				return resourcesLoaded{result: cached, cached: true}
			} else if err != nil {
				cacheWarning = err.Error()
			}
		}
		result := m.inventory.DiscoverRemoteResources(m.ctx, m.profile, m.region, m.instance.VPCID)
		if err := m.cache.Save(key, result); err != nil {
			result.Warnings = append(result.Warnings, err.Error())
		}
		// Added after Save so the cache warning is shown but not persisted.
		if cacheWarning != "" {
			result.Warnings = append(result.Warnings, cacheWarning)
		}
		return resourcesLoaded{result: result}
	}
}
