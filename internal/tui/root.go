package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/victorruiz/ssm-manager/internal/aws"
	"github.com/victorruiz/ssm-manager/internal/awscli"
	"github.com/victorruiz/ssm-manager/internal/cache"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
	"github.com/victorruiz/ssm-manager/internal/ssm"
	"github.com/victorruiz/ssm-manager/internal/theme"
)

const minimumWidth, minimumHeight = 80, 24

type legacyClient interface {
	Profiles(context.Context) ([]string, error)
	Regions(context.Context, string) ([]string, error)
	Instances(context.Context, string, string) ([]awscli.Instance, error)
	DiscoverRemoteHosts(context.Context, string, string, string) awscli.DiscoveryResult
	SessionCommand(context.Context, awscli.SessionSpec) (*exec.Cmd, error)
	StartBackground(context.Context, awscli.SessionSpec) (*awscli.BackgroundSession, error)
}

type inventoryAdapter struct{ client legacyClient }

func (a inventoryAdapter) Profiles(ctx context.Context) ([]aws.Profile, error) {
	names, err := a.client.Profiles(ctx)
	profiles := make([]aws.Profile, 0, len(names))
	for _, name := range names {
		profiles = append(profiles, aws.Profile{Name: name})
	}
	return profiles, err
}
func (a inventoryAdapter) Regions(ctx context.Context, profile string) ([]string, error) {
	return a.client.Regions(ctx, profile)
}
func (a inventoryAdapter) Instances(ctx context.Context, profile, region string) ([]aws.Instance, error) {
	return a.client.Instances(ctx, profile, region)
}
func (a inventoryAdapter) DiscoverRemoteResources(
	ctx context.Context,
	profile string,
	region string,
	vpcID string,
) aws.DiscoveryResult {
	return a.client.DiscoverRemoteHosts(ctx, profile, region, vpcID)
}

type Options struct {
	Inventory aws.Inventory
	Sessions  *ssm.Manager
	Cache     cache.Store
	NoColor   bool
	Input     io.Reader
	Output    io.Writer
	Env       []string
	DryRun    bool
	// Config holds the loaded bookmarks and targets; ConfigPath is where new
	// bookmarks are saved.
	Config     appconfig.Config
	ConfigPath string
	// Events streams external-process progress (AWS SSO login) to the status
	// line. A nil channel disables it.
	Events <-chan awscli.ProcessEvent
}

type statusLevel int

const (
	statusInfo statusLevel = iota
	statusSuccess
	statusError
)

const maxStatusLines = 2

// maxMultilineStatus caps a multi-line status (several dry-run commands).
const maxMultilineStatus = 8

type status struct {
	text  string
	level statusLevel
	// maxLines overrides maxStatusLines when positive.
	maxLines int
}

type Root struct {
	ctx          context.Context
	inventory    aws.Inventory
	sessions     *ssm.Manager
	cache        cache.Store
	theme        theme.Theme
	env          []string
	output       io.Writer
	noColor      bool
	dryRun       bool
	width        int
	height       int
	dark         bool
	stack        []tea.Model
	profile      aws.Profile
	region       string
	panel        SessionsPanel
	panelVisible bool
	status       status
	events       <-chan awscli.ProcessEvent
	now          time.Time
	stopping     map[string]bool
	// starting counts sessions requested but not yet reported by
	// sessionStarted; new requests are ignored while it is positive.
	starting   int
	nextID     int
	cfg        appconfig.Config
	configPath string
}

// Run preserves the public entrypoint while routing presentation through the
// new aws and ssm core boundaries.
func Run(
	ctx context.Context,
	client legacyClient,
	cfg appconfig.Config,
	configPath string,
	dryRun bool,
	in io.Reader,
	out io.Writer,
) error {
	store, err := cache.New("ssm-manager", 5*time.Minute)
	if err != nil {
		return err
	}
	return RunWithOptions(ctx, Options{
		Inventory: inventoryAdapter{client: client}, Sessions: ssm.NewManager(client),
		Cache: store, Input: in, Output: out, Env: os.Environ(), DryRun: dryRun,
		Config: cfg, ConfigPath: configPath,
	})
}

func RunWithOptions(ctx context.Context, options Options) error {
	root := NewRoot(ctx, options)
	program := tea.NewProgram(root, tea.WithInput(options.Input), tea.WithOutput(options.Output))
	_, err := program.Run()
	closeErr := options.Sessions.Close()
	if err != nil {
		return fmt.Errorf("running TUI: %w", err)
	}
	return closeErr
}

func NewRoot(ctx context.Context, options Options) *Root {
	if options.Env == nil {
		options.Env = os.Environ()
	}
	if options.Output == nil {
		options.Output = os.Stdout
	}
	root := &Root{
		ctx: ctx, inventory: options.Inventory, sessions: options.Sessions,
		cache: options.Cache, env: options.Env, output: options.Output, noColor: options.NoColor,
		dryRun: options.DryRun, dark: true, now: time.Now(), stopping: map[string]bool{},
		events: options.Events, cfg: options.Config, configPath: options.ConfigPath,
	}
	root.theme = theme.New(options.Output, options.Env, options.NoColor, root.dark)
	root.panel = NewSessionsPanel(root.theme)
	if len(options.Config.Bookmarks) > 0 {
		root.stack = []tea.Model{NewHomeView(root.theme, options.Config.Bookmarks)}
	} else {
		root.stack = []tea.Model{NewProfileSelect(ctx, options.Inventory, root.theme)}
	}
	return root
}

func (r *Root) Init() tea.Cmd {
	return tea.Batch(r.top().Init(), tick(), r.listenEvents())
}

func (r *Root) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch value := msg.(type) {
	case tea.WindowSizeMsg:
		r.width, r.height = value.Width, value.Height
		r.resizeViews(value)
	case tea.BackgroundColorMsg:
		r.dark = value.IsDark()
		r.theme = theme.New(r.output, r.env, r.noColor, r.dark)
		r.rethemeViews()
	case tea.KeyPressMsg:
		if value.String() == "ctrl+c" {
			return r, tea.Quit
		}
		if !r.isPanelHostTop() || r.topFiltering() {
			break
		}
		if value.String() == "tab" {
			r.panelVisible = !r.panelVisible
			return r, nil
		}
		if r.isInstanceTop() && value.String() == "R" {
			return r, r.changeRegion()
		}
		if r.panelVisible {
			switch value.String() {
			case "x":
				return r, r.killSelected()
			case "b":
				return r, r.openBookmarkInput()
			case "j", "down", "k", "up":
				r.panel, _ = r.panel.Update(value)
				return r, nil
			}
		}
	case profileChosen:
		r.profile = aws.Profile(value)
		if r.profile.Region != "" {
			r.region = r.profile.Region
			return r, r.push(NewInstanceList(r.ctx, r.inventory, r.cache, r.theme, r.profile.Name, r.region))
		}
		return r, r.push(NewRegionSelect(r.ctx, r.inventory, r.theme, r.profile.Name))
	case regionChosen:
		r.region = string(value)
		if r.isInstanceTop() {
			r.pop()
		}
		if len(r.stack) > 1 {
			r.pop()
		}
		return r, r.push(NewFreshInstanceList(r.ctx, r.inventory, r.cache, r.theme, r.profile.Name, r.region))
	case actionsRequested:
		return r, r.push(NewActionMenu(r.theme, aws.Instance(value), r.profile.Name, r.region))
	case localForwardRequested:
		menu := NewActionMenu(r.theme, aws.Instance(value), r.profile.Name, r.region)
		menu.OpenLocal()
		return r, r.push(menu)
	case remoteScanRequested:
		return r, r.push(NewRemoteResourceScan(
			r.ctx, r.inventory, r.cache, r.theme, aws.Instance(value), r.profile.Name, r.region,
			r.cfg.TargetsFor(r.profile.Name, r.region),
		))
	case popRequested:
		return r, r.pop()
	case bookmarkSaveRequested:
		r.pop()
		bookmark := appconfig.Bookmark(value)
		path := r.configPath
		r.setStatus(statusInfo, "guardando bookmark…")
		return r, func() tea.Msg {
			return bookmarkSaved{bookmark: bookmark, err: appconfig.AppendBookmark(path, bookmark)}
		}
	case bookmarkSaved:
		if value.err != nil {
			r.setStatus(statusError, "no se pudo guardar el bookmark: "+value.err.Error())
			return r, nil
		}
		r.addBookmark(value.bookmark)
		r.setStatus(statusSuccess, fmt.Sprintf("bookmark %q guardado en %s", value.bookmark.Name, r.configPath))
		return r, nil
	case exploreRequested:
		return r, r.push(NewProfileSelect(r.ctx, r.inventory, r.theme))
	case bookmarkRequested:
		if r.starting > 0 {
			return r, nil
		}
		requests, err := bookmarkRequests(appconfig.Bookmark(value))
		if err != nil {
			r.setStatus(statusError, err.Error())
			return r, nil
		}
		return r, r.launch(requests)
	case sessionRequested:
		if r.starting > 0 {
			return r, nil
		}
		return r, r.launch([]sessionRequested{value})
	case sessionStarted:
		r.starting = max(0, r.starting-1)
		if value.err != nil {
			message := value.err.Error()
			if value.label != "" {
				message = value.label + ": " + message
			}
			r.setStatus(statusError, message)
			top, cmd := r.top().Update(sessionStartFailed{err: value.err})
			r.stack[len(r.stack)-1] = top
			return r, cmd
		}
		r.panel.Add(value.session, displayInstance(value.instance), value.label)
		r.panelVisible = true
		started := "sesión iniciada"
		if value.label != "" {
			started += ": " + value.label
		}
		r.setStatus(statusSuccess, fmt.Sprintf("%s (PID %d)", started, value.session.PID))
		r.popToPanelHost()
		return r, waitSession(value.session)
	case sessionFinished:
		r.sessions.Forget(value.id)
		r.panel.Remove(value.id)
		stopped := r.stopping[value.id]
		delete(r.stopping, value.id)
		if stopped && value.err == nil {
			r.setStatus(statusSuccess, "sesión detenida")
		} else if value.err != nil {
			r.setStatus(statusError, "la sesión terminó con error: "+value.err.Error())
		} else {
			r.setStatus(statusInfo, "sesión finalizada")
		}
	case sessionKilled:
		r.sessions.Forget(value.id)
		r.panel.Remove(value.id)
		r.setStatus(statusSuccess, "sesión detenida")
	case shellFinished:
		if value.err != nil && !awscli.IsNormalSessionExit(value.err) {
			r.setStatus(statusError, value.err.Error())
		} else {
			r.setStatus(statusInfo, "shell finalizada")
		}
	case processEventMsg:
		r.applyProcessEvent(awscli.ProcessEvent(value))
		return r, r.listenEvents()
	case tickMsg:
		r.now = time.Time(value)
		r.panel.SetNow(r.now)
		return r, tick()
	}

	top, cmd := r.top().Update(msg)
	r.stack[len(r.stack)-1] = top
	return r, cmd
}

func (r *Root) View() tea.View {
	view := tea.NewView(r.render())
	view.AltScreen = true
	return view
}

func (r *Root) render() string {
	if r.width > 0 && (r.width < minimumWidth || r.height < minimumHeight) {
		return fmt.Sprintf("Terminal demasiado pequeña: %dx%d; mínimo %dx%d", r.width, r.height, minimumWidth, minimumHeight)
	}
	r.layoutViews()
	baseIndex := len(r.stack) - 1
	if _, modal := r.stack[baseIndex].(modalView); modal && baseIndex > 0 {
		baseIndex--
	}
	base := r.stack[baseIndex].View().Content
	if r.panelVisible && r.isPanelHostAt(baseIndex) {
		base = lipgloss.JoinVertical(lipgloss.Left, base, r.panel.View().Content)
	}
	if len(r.stack)-1 != baseIndex {
		dialog := r.top().View().Content
		return overlay(base, dialog, r.width, r.height)
	}
	if line := r.renderStatus(); line != "" {
		base = lipgloss.JoinVertical(lipgloss.Left, base, line)
	}
	return base
}

func (r *Root) setStatus(level statusLevel, text string) {
	r.status = status{text: text, level: level}
}

// setMultilineStatus keeps the explicit line breaks of text and allows up to
// maxMultilineStatus lines.
func (r *Root) setMultilineStatus(level statusLevel, text string) {
	r.status = status{text: text, level: level, maxLines: maxMultilineStatus}
}

// renderStatus wraps the status to the terminal width, keeps at most
// maxStatusLines lines and colors it by level.
func (r *Root) renderStatus() string {
	text := strings.TrimSpace(r.status.text)
	if text == "" {
		return ""
	}
	width := r.width
	if width <= 0 {
		width = minimumWidth
	}
	limit := maxStatusLines
	if r.status.maxLines > 0 {
		limit = r.status.maxLines
		if r.height > 0 {
			limit = max(maxStatusLines, min(limit, r.height/3))
		}
	}
	lines := strings.Split(ansi.Wrap(text, width, ""), "\n")
	if len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] = ansi.Truncate(lines[limit-1], width-1, "") + "…"
	}
	block := fitBlock(strings.Join(lines, "\n"), width)
	style := r.theme.Muted
	switch r.status.level {
	case statusSuccess:
		style = r.theme.Success
	case statusError:
		style = r.theme.Danger
	}
	return style.Render(block)
}

func (r *Root) applyProcessEvent(event awscli.ProcessEvent) {
	prefix := ""
	if event.Title != "" {
		prefix = event.Title + ": "
	}
	switch {
	case !event.Done:
		if event.Message != "" {
			r.setStatus(statusInfo, prefix+event.Message)
		}
	case event.Err != nil:
		r.setStatus(statusError, prefix+event.Err.Error())
	default:
		r.setStatus(statusInfo, prefix+"autorizado")
	}
}

// listenEvents waits for one process event; Update re-subscribes after each
// processEventMsg so the channel is drained for the program's lifetime.
func (r *Root) listenEvents() tea.Cmd {
	events := r.events
	if events == nil {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-events
		if !ok {
			return nil
		}
		return processEventMsg(event)
	}
}

func (r *Root) top() tea.Model { return r.stack[len(r.stack)-1] }

func (r *Root) push(view tea.Model) tea.Cmd {
	r.stack = append(r.stack, view)
	if r.width > 0 {
		updated, cmd := view.Update(tea.WindowSizeMsg{Width: r.width, Height: r.height})
		r.stack[len(r.stack)-1] = updated
		return tea.Batch(view.Init(), cmd)
	}
	return view.Init()
}

func (r *Root) sessionsHeight() int {
	return max(4, min(8, r.height/3))
}

func (r *Root) layoutViews() {
	panelHeight := 0
	if r.panelVisible {
		r.panel.SetSize(max(1, r.width-2), r.sessionsHeight())
		panelHeight = lipgloss.Height(r.panel.View().Content)
	}
	statusHeight := 0
	if line := r.renderStatus(); line != "" {
		statusHeight = lipgloss.Height(line)
	}
	if host, ok := r.top().(panelHost); ok {
		host.SetSize(r.width, max(1, r.height-panelHeight-statusHeight))
	}
}

func (r *Root) pop() tea.Cmd {
	if len(r.stack) == 1 {
		return tea.Quit
	}
	r.stack = r.stack[:len(r.stack)-1]
	if view, ok := r.top().(resumable); ok {
		view.Resume()
	}
	return nil
}

// resumable views reset transient state when they become the top view again.
type resumable interface{ Resume() }

func (r *Root) resizeViews(msg tea.WindowSizeMsg) {
	for index, view := range r.stack {
		updated, _ := view.Update(msg)
		r.stack[index] = updated
	}
	r.layoutViews()
}

func (r *Root) rethemeViews() {
	for _, view := range r.stack {
		if themed, ok := view.(interface{ SetTheme(theme.Theme) }); ok {
			themed.SetTheme(r.theme)
		}
	}
	r.panel.SetTheme(r.theme)
}

// panelHost views show the sessions panel below them and are resized to
// leave room for it.
type panelHost interface{ SetSize(width, height int) }

// modalView views are drawn as a dialog over the view below them.
type modalView interface{ isModal() }

// filterable views report when the user is typing a filter, so Root does not
// steal keys meant for it.
type filterable interface{ Filtering() bool }

func (r *Root) isInstanceTop() bool {
	_, ok := r.top().(*InstanceList)
	return ok
}

func (r *Root) isPanelHostTop() bool { return r.isPanelHostAt(len(r.stack) - 1) }
func (r *Root) isPanelHostAt(index int) bool {
	_, ok := r.stack[index].(panelHost)
	return ok
}

func (r *Root) topFiltering() bool {
	view, ok := r.top().(filterable)
	return ok && view.Filtering()
}

// popToPanelHost closes dialogs and pickers until a view that hosts the
// sessions panel is on top (or only the base view remains).
func (r *Root) popToPanelHost() {
	for !r.isPanelHostTop() && len(r.stack) > 1 {
		r.pop()
	}
}

// bookmarkRequests turns a bookmark into one session request per spec. Each
// tunnel is labeled "bookmark/tunnel"; a simple bookmark uses its own name.
func bookmarkRequests(bookmark appconfig.Bookmark) ([]sessionRequested, error) {
	specs, err := ssm.SpecsFromBookmark(bookmark)
	if err != nil {
		return nil, err
	}
	instance := aws.Instance{ID: bookmark.InstanceID, Name: bookmark.InstanceName}
	requests := make([]sessionRequested, 0, len(specs))
	for index, spec := range specs {
		label := bookmark.Name
		if len(bookmark.Tunnels) > 0 {
			tunnel := bookmark.Tunnels[index]
			name := tunnel.Name
			if name == "" {
				name = strconv.Itoa(tunnel.LocalPort)
			}
			label = bookmark.Name + "/" + name
		}
		requests = append(requests, sessionRequested{instance: instance, spec: spec, label: label})
	}
	return requests, nil
}

// launch starts every request in parallel. In dry-run it only shows the
// commands. A shell request takes over the terminal through tea.ExecProcess;
// a shell is always launched alone.
func (r *Root) launch(requests []sessionRequested) tea.Cmd {
	if r.dryRun {
		commands := make([]string, 0, len(requests))
		for _, request := range requests {
			command, err := awscli.SessionCommandString(request.spec)
			if err != nil {
				r.setStatus(statusError, err.Error())
				return nil
			}
			commands = append(commands, command)
		}
		r.setMultilineStatus(statusInfo, "dry-run: "+strings.Join(commands, "\n"))
		r.popToPanelHost()
		return nil
	}
	cmds := make([]tea.Cmd, 0, len(requests))
	for _, request := range requests {
		if request.spec.Type == "shell" {
			command, err := r.sessions.ShellCommand(r.ctx, request.spec)
			if err != nil {
				r.starting++
				cmds = append(cmds, func() tea.Msg {
					return sessionStarted{instance: request.instance, label: request.label, err: err}
				})
				continue
			}
			r.popToPanelHost()
			cmds = append(cmds, tea.ExecProcess(command, func(err error) tea.Msg { return shellFinished{err: err} }))
			continue
		}
		r.starting++
		r.nextID++
		id := strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.Itoa(r.nextID)
		cmds = append(cmds, func() tea.Msg {
			session, err := r.sessions.Start(r.ctx, id, request.spec)
			return sessionStarted{instance: request.instance, session: session, label: request.label, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (r *Root) killSelected() tea.Cmd {
	id := r.panel.SelectedID()
	if id == "" {
		return nil
	}
	if r.stopping[id] {
		return nil
	}
	done := r.panel.Done(id)
	r.stopping[id] = true
	r.setStatus(statusInfo, "deteniendo sesión…")
	return func() tea.Msg {
		err := r.sessions.Kill(id)
		if err != nil {
			return sessionFinished{id: id, err: err}
		}
		if done != nil {
			err = <-done
		}
		if err != nil {
			return sessionFinished{id: id, err: err}
		}
		return sessionKilled{id: id}
	}
}

// openBookmarkInput opens the modal that saves the selected panel session.
func (r *Root) openBookmarkInput() tea.Cmd {
	session, instanceName, ok := r.panel.Selected()
	if !ok {
		return nil
	}
	if r.configPath == "" {
		r.setStatus(statusError, "no hay archivo de configuración para guardar bookmarks")
		return nil
	}
	validate := func(bookmark appconfig.Bookmark) error {
		cfg := r.cfg
		cfg.Bookmarks = slices.Clone(r.cfg.Bookmarks)
		return cfg.AddBookmark(bookmark)
	}
	return r.push(NewBookmarkNameInput(r.theme, session, instanceName, validate))
}

// addBookmark records a saved bookmark in memory and shows it in the home
// view, creating the home view below the current stack if there was none.
func (r *Root) addBookmark(bookmark appconfig.Bookmark) {
	r.cfg.Bookmarks = append(slices.Clone(r.cfg.Bookmarks), bookmark)
	if home, ok := r.stack[0].(*HomeView); ok {
		home.SetBookmarks(r.cfg.Bookmarks)
		return
	}
	home := NewHomeView(r.theme, r.cfg.Bookmarks)
	if r.width > 0 {
		home.SetSize(r.width, r.height)
	}
	r.stack = append([]tea.Model{home}, r.stack...)
}

func (r *Root) changeRegion() tea.Cmd {
	return r.push(NewRegionSelect(r.ctx, r.inventory, r.theme, r.profile.Name))
}

func waitSession(session ssm.Session) tea.Cmd {
	return func() tea.Msg { return sessionFinished{id: session.ID, err: <-session.Done} }
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(now time.Time) tea.Msg { return tickMsg(now) })
}

func overlay(base, dialog string, width, height int) string {
	x := max(0, (width-lipgloss.Width(dialog))/2)
	y := max(0, (height-lipgloss.Height(dialog))/2)
	canvas := lipgloss.NewCanvas(width, height)
	canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(base), lipgloss.NewLayer(dialog).X(x).Y(y).Z(1),
	))
	return canvas.Render()
}

func displayInstance(instance aws.Instance) string {
	if instance.Name != "" {
		return instance.Name
	}
	return instance.ID
}
