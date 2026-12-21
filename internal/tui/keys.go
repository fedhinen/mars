package tui

import (
	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"github.com/fedhinen/mars/internal/theme"
)

// Key bindings shared by the views. Every shortcut is a lowercase letter or
// a standard key, so nothing depends on Shift.
var (
	keyUp      = bind("↑/k", "subir", "up", "k")
	keyDown    = bind("↓/j", "bajar", "down", "j")
	keyFilter  = bind("/", "filtrar", "/")
	keyBack    = bind("esc", "volver", "esc")
	keyHelp    = bind("?", "ayuda", "?")
	keyQuit    = bind("q", "salir", "q")
	keyFocus   = bind("tab", "sesiones", "tab")
	keyRefresh = bind("ctrl+r", "refrescar", "ctrl+r")
	keyShell   = bind("s", "shell", "s")
	keyForward = bind("p", "port-fwd", "p")
	keyRemote  = bind("h", "host remoto", "h")
	keyRegion  = bind("g", "región", "g")
	keyKill    = bind("x", "detener", "x")
	keyMark    = bind("b", "bookmark", "b")
)

func bind(helpKey, desc string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(helpKey, desc))
}

// enterKey is "enter" with a view-specific description.
func enterKey(desc string) key.Binding { return bind("enter", desc, "enter") }

// helpProvider views list their own shortcuts, most important first; Root
// adds navigation and global keys around them.
type helpProvider interface{ HelpKeys() []key.Binding }

// keyMap adapts a list of bindings to help.KeyMap.
type keyMap struct {
	short []key.Binding
	full  [][]key.Binding
}

func (k keyMap) ShortHelp() []key.Binding  { return k.short }
func (k keyMap) FullHelp() [][]key.Binding { return k.full }

func newHelp(t theme.Theme) help.Model {
	model := help.New()
	model.ShortSeparator = " · "
	model.FullSeparator = "    "
	styleHelp(&model, t)
	return model
}

func styleHelp(model *help.Model, t theme.Theme) {
	model.Styles = help.Styles{
		Ellipsis:       t.Muted,
		ShortKey:       t.Key,
		ShortDesc:      t.KeyDesc,
		ShortSeparator: t.Muted,
		FullKey:        t.Key,
		FullDesc:       t.KeyDesc,
		FullSeparator:  t.Muted,
	}
}
