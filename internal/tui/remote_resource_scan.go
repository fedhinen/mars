package tui

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/victorruiz/ssm-manager/internal/aws"
	"github.com/victorruiz/ssm-manager/internal/cache"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
	"github.com/victorruiz/ssm-manager/internal/ssm"
	"github.com/victorruiz/ssm-manager/internal/theme"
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

type resourceDelegate struct{ theme theme.Theme }

func (d resourceDelegate) Height() int                         { return 1 }
func (d resourceDelegate) Spacing() int                        { return 0 }
func (d resourceDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d resourceDelegate) Render(w io.Writer, m list.Model, index int, raw list.Item) {
	item, ok := raw.(resourceItem)
	if !ok {
		return
	}
	if item.other {
		line := " " + d.theme.Header.Render("▸ "+otherHostLabel)
		if index == m.Index() {
			line = d.theme.Selected.Render(line)
		}
		fmt.Fprint(w, line)
		return
	}
	resource := item.resource
	line := fmt.Sprintf(
		" %-13s %-24s %-16s %-28s %5d",
		fit(resource.Service, 13), fit(resource.Name, 24), fit(resource.Engine, 16),
		fit(resource.Host, 28), resource.Port,
	)
	if index == m.Index() {
		line = d.theme.Selected.Render(line)
	}
	fmt.Fprint(w, line)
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
	model := list.New([]list.Item{}, resourceDelegate{theme: palette}, 1, 1)
	model.SetShowTitle(false)
	model.SetShowStatusBar(false)
	model.SetShowHelp(false)
	model.SetFilteringEnabled(true)
	model.Styles.Filter.Focused.Prompt = palette.Header
	model.Styles.Filter.Blurred.Prompt = palette.Header
	model.Styles.Filter.Focused.Text = palette.Input
	model.Styles.Filter.Blurred.Text = palette.Input
	model.Styles.Filter.Cursor.Color = palette.Input.GetForeground()
	model.DisableQuitKeybindings()
	input := newPortInput("local", "", palette)
	host := textinput.New()
	host.Placeholder = "db.internal"
	host.CharLimit = 253
	host.SetWidth(40)
	styles := host.Styles()
	styles.Focused.Text = palette.Input
	styles.Focused.Prompt = palette.Input
	host.SetStyles(styles)
	return &RemoteResourceScan{
		ctx: ctx, inventory: inventory, cache: store, theme: palette,
		instance: instance, profile: profile, region: region, list: model,
		localPort: input, targets: targets, otherHost: host,
		otherPort:  newPortInput("remoto", "", palette),
		otherLocal: newPortInput("= remoto", "", palette),
		spinner:    spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(palette.Header)),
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
		return m, cmd
	case sessionStartFailed:
		m.err = value.err.Error()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(value)
		return m, cmd
	case tea.WindowSizeMsg:
		m.width, m.height = value.Width, value.Height
		m.list.SetSize(max(1, value.Width-2), max(1, value.Height-4))
	case tea.KeyPressMsg:
		if m.otherForm {
			return m.updateOtherForm(value)
		}
		if value.String() == "esc" {
			if m.list.SettingFilter() {
				break
			}
			return m, func() tea.Msg { return popRequested{} }
		}
		if value.String() == "ctrl+r" && !m.focusPort {
			m.loading = true
			return m, tea.Batch(m.spinner.Tick, m.load(true))
		}
		if value.String() == "tab" && !m.list.SettingFilter() {
			m.focusPort = !m.focusPort
			if m.focusPort {
				return m, m.localPort.Focus()
			}
			m.localPort.Blur()
			return m, nil
		}
		if value.String() == "enter" && !m.list.SettingFilter() {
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

func (m *RemoteResourceScan) View() tea.View {
	title := fmt.Sprintf(
		"recursos alcanzables desde %s (%s)", m.instance.ID, displayInstance(m.instance),
	)
	body := ""
	if m.loading {
		body = m.spinner.View() + " explorando RDS/Aurora, ElastiCache, DocumentDB y Amazon MQ…"
	} else {
		header := " tipo          nombre                   engine           endpoint                     puerto"
		body = lipgloss.JoinVertical(lipgloss.Left, m.theme.Muted.Render(header), m.list.View())
	}
	if m.otherForm {
		body = lipgloss.JoinVertical(
			lipgloss.Left,
			m.theme.Header.Render(otherHostLabel),
			"host:          "+m.otherHost.View(),
			"puerto remoto: "+m.otherPort.View(),
			"puerto local:  "+m.otherLocal.View(),
		)
	}
	footer := "puerto local: [ " + m.localPort.View() + " ]  (sugerido = puerto remoto)"
	if m.otherForm {
		footer = ""
	}
	if len(m.warnings) > 0 {
		footer += "\n" + m.theme.Warning.Render(fmt.Sprintf("%d consultas AWS fallaron", len(m.warnings)))
	}
	if m.err != "" {
		footer += "\n" + m.theme.Danger.Render(m.err)
	}
	help := "[enter] iniciar forwarding  [tab] editar puerto  [/] filtro  [esc] volver"
	if m.otherForm {
		help = "[enter] iniciar forwarding  [tab] cambiar campo  [esc] volver a la lista"
	}
	footer = strings.TrimPrefix(footer+"\n"+m.theme.HelpBar.Render(help), "\n")
	content := lipgloss.JoinVertical(lipgloss.Left, m.theme.Header.Render(title), body, footer)
	content = fitBlock(content, max(1, m.width-2))
	if m.theme.Plain {
		return tea.NewView(content)
	}
	return tea.NewView(m.theme.Border.Width(max(1, m.width-2)).Render(content))
}

func (m *RemoteResourceScan) SetTheme(value theme.Theme) {
	m.theme = value
	m.list.SetDelegate(resourceDelegate{theme: value})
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
		m.err = "Escribe un host válido"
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
		m.err = err.Error()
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
