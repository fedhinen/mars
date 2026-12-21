package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/awscli"
	"github.com/fedhinen/mars/internal/cache"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/ssm"
	"github.com/fedhinen/mars/internal/theme"
)

const minimumWidth, minimumHeight = 80, 24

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

// statusTTL is how long info and success messages stay on screen. Errors and
// progress messages stay until they are replaced.
const statusTTL = 5 * time.Second

// maxMultilineStatus caps a multi-line status (several dry-run commands).
const maxMultilineStatus = 8

type status struct {
	text  string
	level statusLevel
	// maxLines overrides maxStatusLines when positive.
	maxLines int
	// at is when the status was set; sticky statuses never expire.
	at     time.Time
	sticky bool
}

type focusArea int

const (
	focusList focusArea = iota
	focusSessions
)

type Root struct {
	ctx       context.Context
	inventory aws.Inventory
	sessions  *ssm.Manager
	cache     cache.Store
	theme     theme.Theme
	env       []string
	output    io.Writer
	noColor   bool
	dryRun    bool
	width     int
	height    int
	dark      bool
	stack     []tea.Model
	profile   aws.Profile
	region    string
	panel     SessionsPanel
	focus     focusArea
	help      help.Model
	status    status
	events    <-chan awscli.ProcessEvent
	now       time.Time
	stopping  map[string]bool
	// starting counts sessions requested but not yet reported by
	// sessionStarted; new requests are ignored while it is positive.
	starting   int
	nextID     int
	cfg        appconfig.Config
	configPath string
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
	root.help = newHelp(root.theme)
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
		return r, nil
	case tea.BackgroundColorMsg:
		r.dark = value.IsDark()
		r.theme = theme.New(r.output, r.env, r.noColor, r.dark)
		r.rethemeViews()
	case tea.KeyPressMsg:
		if cmd, handled := r.handleKey(value); handled {
			return r, cmd
		}
	case quitConfirmed:
		return r, tea.Quit
	case regionChangeRequested:
		return r, r.changeRegion()
	case profileChosen:
		r.profile = aws.Profile(value)
		if r.profile.Region != "" {
			r.region = r.profile.Region
			return r, r.push(NewInstanceList(r.ctx, r.inventory, r.cache, r.theme, r.profile.Name, r.region))
		}
		return r, r.push(NewRegionSelect(r.ctx, r.inventory, r.theme, r.profile.Name))
	case regionChosen:
		r.region = string(value)
		// Replace the region picker, and the instance list of the previous
		// region when the picker was opened from it.
		if _, picker := r.top().(*RegionSelect); picker {
			r.pop()
		}
		if _, instances := r.top().(*InstanceList); instances {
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
		r.pop()
		return r, nil
	case bookmarkSaveRequested:
		r.pop()
		bookmark := appconfig.Bookmark(value)
		path := r.configPath
		r.setProgress("guardando bookmark…")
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
		started := "sesión iniciada"
		if value.label != "" {
			started += ": " + value.label
		}
		r.setStatus(statusSuccess, fmt.Sprintf("%s (PID %d)", started, value.session.PID))
		r.popToPanelHost()
		return r, waitSession(value.session)
	case sessionFinished:
		r.sessions.Forget(value.id)
		r.removeSession(value.id)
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
		r.removeSession(value.id)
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
		r.expireStatus()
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

// handleKey applies the global shortcuts and the sessions-panel keys. It
// returns handled=false for keys the top view should receive.
func (r *Root) handleKey(press tea.KeyPressMsg) (tea.Cmd, bool) {
	if press.String() == "ctrl+c" {
		// A second ctrl+c while confirming forces the exit.
		if _, confirming := r.top().(*Confirm); confirming {
			return tea.Quit, true
		}
		return r.requestQuit(), true
	}
	if _, modal := r.top().(modalView); modal || r.topFiltering() {
		return nil, false
	}
	if r.focus == focusSessions && !r.sessionsFocusable() {
		r.setFocus(focusList)
	}
	switch {
	case key.Matches(press, keyHelp):
		r.help.ShowAll = !r.help.ShowAll
		return nil, true
	case r.help.ShowAll && key.Matches(press, keyBack):
		r.help.ShowAll = false
		return nil, true
	case key.Matches(press, keyQuit):
		return r.requestQuit(), true
	case press.String() == "tab" && r.sessionsFocusable():
		if r.focus == focusSessions {
			r.setFocus(focusList)
		} else {
			r.setFocus(focusSessions)
		}
		return nil, true
	}
	if r.focus != focusSessions {
		return nil, false
	}
	switch {
	case key.Matches(press, keyKill):
		return r.killSelected(), true
	case key.Matches(press, keyMark):
		return r.openBookmarkInput(), true
	case key.Matches(press, keyBack):
		r.setFocus(focusList)
		return nil, true
	}
	// Every other key stays in the panel while it has the focus.
	r.panel, _ = r.panel.Update(press)
	return nil, true
}

// requestQuit exits at once without sessions; with sessions it asks first,
// because leaving closes them.
func (r *Root) requestQuit() tea.Cmd {
	count := r.panel.Len()
	if count == 0 {
		return tea.Quit
	}
	message := fmt.Sprintf("Hay %d sesiones activas; se cerrarán al salir.", count)
	if count == 1 {
		message = "Hay 1 sesión activa; se cerrará al salir."
	}
	return r.push(NewConfirm(r.theme, "¿Salir de mars?", message, quitConfirmed{}))
}

func (r *Root) setFocus(focus focusArea) {
	r.focus = focus
	r.panel.SetFocused(focus == focusSessions)
}

func (r *Root) removeSession(id string) {
	r.panel.Remove(id)
	if r.panel.Len() == 0 {
		r.setFocus(focusList)
	}
}

// sessionsFocusable reports whether tab can move the focus to the panel.
func (r *Root) sessionsFocusable() bool { return r.isPanelHostTop() && r.panel.Len() > 0 }

// baseIndex is the view drawn full screen: the top view, or the first view
// under the modal dialogs on top.
func (r *Root) baseIndex() int {
	index := len(r.stack) - 1
	for index > 0 {
		if _, modal := r.stack[index].(modalView); !modal {
			break
		}
		index--
	}
	return index
}

func (r *Root) showPanel(index int) bool { return r.panel.Len() > 0 && r.isPanelHostAt(index) }

func (r *Root) render() string {
	if r.width > 0 && (r.width < minimumWidth || r.height < minimumHeight) {
		message := fmt.Sprintf("Terminal demasiado pequeña: %dx%d\nmínimo %dx%d", r.width, r.height, minimumWidth, minimumHeight)
		return lipgloss.Place(r.width, r.height, lipgloss.Center, lipgloss.Center, message)
	}
	width := r.layoutWidth()
	baseIndex := r.baseIndex()
	bodyHeight := r.layoutViews()
	view := r.stack[baseIndex]
	parts := []string{
		renderHeader(r.theme, width, viewCrumbs(view), viewMeta(view)),
		renderRule(r.theme, width),
		padBlock(fitBlock(view.View().Content, width), bodyHeight),
	}
	if r.showPanel(baseIndex) {
		parts = append(parts, renderRule(r.theme, width), r.panel.View().Content)
	}
	parts = append(parts, renderRule(r.theme, width))
	if line := r.renderStatus(); line != "" {
		parts = append(parts, line)
	}
	parts = append(parts, r.renderFooter(baseIndex))
	screen := strings.Join(parts, "\n")
	if baseIndex == len(r.stack)-1 {
		return screen
	}
	// Dialogs are drawn over a dimmed copy of the screen.
	dimmed := r.theme.Dim.Render(ansi.Strip(screen))
	return overlay(dimmed, r.top().View().Content, r.width, r.height)
}

func (r *Root) layoutWidth() int {
	if r.width <= 0 {
		return minimumWidth
	}
	return r.width
}

func (r *Root) layoutHeight() int {
	if r.height <= 0 {
		return minimumHeight
	}
	return r.height
}

// renderFooter draws the help for the focused area: the view's keys (or the
// panel's), then the global ones. ? expands it to the full help.
func (r *Root) renderFooter(index int) string {
	viewKeys := []key.Binding{}
	if provider, ok := r.stack[index].(helpProvider); ok {
		viewKeys = provider.HelpKeys()
	}
	panelFocused := r.focus == focusSessions && r.showPanel(index)
	if panelFocused {
		viewKeys = r.panel.HelpKeys()
	}
	navigation := []key.Binding{keyUp, keyDown}
	if !panelFocused {
		if _, ok := r.stack[index].(filterable); ok {
			navigation = append(navigation, keyFilter)
		}
		if index > 0 {
			navigation = append(navigation, keyBack)
		}
	}
	global := []key.Binding{}
	if r.showPanel(index) {
		focus := keyFocus
		if panelFocused {
			focus = bind("tab", "lista", "tab")
		}
		global = append(global, focus)
	}
	global = append(global, keyHelp, keyQuit)

	width := r.layoutWidth()
	if r.help.ShowAll {
		global[len(global)-2] = bind("?", "cerrar ayuda", "?")
		r.help.SetWidth(width)
		return fitBlock(r.help.FullHelpView([][]key.Binding{navigation, viewKeys, global}), width)
	}
	short := append(append([]key.Binding{}, viewKeys...), global[:len(global)-2]...)
	if !panelFocused {
		if _, ok := r.stack[index].(filterable); ok {
			short = append(short, keyFilter)
		}
	}
	// "? ayuda" and "q salir" are pinned at the end so the way to the full
	// help is always visible; the view's keys get the remaining width.
	tail := renderHints(r.theme, "?", "ayuda", "q", "salir")
	separator := r.theme.Muted.Render(" · ")
	r.help.SetWidth(max(1, width-lipgloss.Width(separator+tail)))
	footer := r.help.ShortHelpView(short)
	if footer != "" {
		footer += separator
	}
	footer += tail
	return fitBlock(footer, r.layoutWidth())
}

func (r *Root) setStatus(level statusLevel, text string) {
	r.status = status{text: text, level: level, at: time.Now()}
}

// setProgress shows a status that stays until the operation reports back.
func (r *Root) setProgress(text string) {
	r.status = status{text: text, level: statusInfo, at: time.Now(), sticky: true}
}

// setMultilineStatus keeps the explicit line breaks of text and allows up to
// maxMultilineStatus lines. It does not expire, so commands can be copied.
func (r *Root) setMultilineStatus(level statusLevel, text string) {
	r.status = status{text: text, level: level, maxLines: maxMultilineStatus, at: time.Now(), sticky: true}
}

// expireStatus clears info and success messages after statusTTL.
func (r *Root) expireStatus() {
	if r.status.sticky || r.status.level == statusError || r.status.at.IsZero() {
		return
	}
	if r.now.Sub(r.status.at) >= statusTTL {
		r.status = status{}
	}
}

// renderStatus wraps the status to the terminal width, keeps at most
// maxStatusLines lines and marks it with a glyph (and a color) by level.
func (r *Root) renderStatus() string {
	text := strings.TrimSpace(r.status.text)
	if text == "" {
		return ""
	}
	width := r.layoutWidth()
	limit := maxStatusLines
	if r.status.maxLines > 0 {
		limit = r.status.maxLines
		if r.height > 0 {
			limit = max(maxStatusLines, min(limit, r.height/3))
		}
	}
	glyph, style := "•", r.theme.Muted
	switch r.status.level {
	case statusSuccess:
		glyph, style = "✓", r.theme.Success
	case statusError:
		glyph, style = "✗", r.theme.Danger
	}
	lines := strings.Split(ansi.Wrap(glyph+" "+text, width, ""), "\n")
	if len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] = ansi.Truncate(lines[limit-1], width-1, "") + "…"
	}
	return style.Render(fitBlock(strings.Join(lines, "\n"), width))
}

func (r *Root) applyProcessEvent(event awscli.ProcessEvent) {
	prefix := ""
	if event.Title != "" {
		prefix = event.Title + ": "
	}
	switch {
	case !event.Done:
		if event.Message != "" {
			r.setProgress(prefix + event.Message)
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
		r.layoutViews()
		return tea.Batch(view.Init(), cmd)
	}
	return view.Init()
}

// panelRows is how many session rows the panel shows.
func (r *Root) panelRows() int {
	return min(r.panel.Len(), max(1, min(6, r.layoutHeight()/5)))
}

// layoutViews sizes the panel and the base view's body from what the chrome
// takes, and returns the body height.
func (r *Root) layoutViews() int {
	width, height := r.layoutWidth(), r.layoutHeight()
	index := r.baseIndex()
	// Header, the rule under it and the rule above the status and footer.
	chrome := 3 + lipgloss.Height(r.renderFooter(index))
	if r.showPanel(index) {
		rows := r.panelRows()
		r.panel.SetSize(width, rows+1)
		chrome += rows + 2
	}
	if line := r.renderStatus(); line != "" {
		chrome += lipgloss.Height(line)
	}
	bodyHeight := max(1, height-chrome)
	if view, ok := r.stack[index].(sizer); ok {
		view.SetSize(width, bodyHeight)
	}
	return bodyHeight
}

func (r *Root) pop() {
	if len(r.stack) == 1 {
		// The base view stays; q (or ctrl+c) is the way out.
		return
	}
	r.stack = r.stack[:len(r.stack)-1]
	if view, ok := r.top().(resumable); ok {
		view.Resume()
	}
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
	styleHelp(&r.help, r.theme)
}

// sizer views receive the size of the body Root leaves them.
type sizer interface{ SetSize(width, height int) }

// panelHost views show the sessions panel below them.
type panelHost interface{ hostsPanel() }

// modalView views are drawn as a dialog over the view below them.
type modalView interface{ isModal() }

// filterable views report when the user is typing (a filter or a form), so
// Root does not steal keys meant for it.
type filterable interface{ Filtering() bool }

// crumbed views name their place in the header; metaProvider views add
// metadata on its right.
type crumbed interface{ Crumbs() []string }
type metaProvider interface{ Meta() string }

func viewCrumbs(view tea.Model) []string {
	if named, ok := view.(crumbed); ok {
		return named.Crumbs()
	}
	return nil
}

func viewMeta(view tea.Model) string {
	if provider, ok := view.(metaProvider); ok {
		return provider.Meta()
	}
	return ""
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
