package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/ssm"
)

func press(root *Root, code rune, text string) tea.Cmd {
	_, cmd := root.Update(tea.KeyPressMsg{Code: code, Text: text})
	return cmd
}

func instanceRoot(t *testing.T) (*Root, *InstanceList) {
	t.Helper()
	root := newTestRoot(t)
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	instances := root.top().(*InstanceList)
	instances.Update(instancesLoaded{instances: []aws.Instance{
		{ID: "i-1", Name: "web", State: "running", SSMAvailable: true},
		{ID: "i-2", Name: "worker", State: "running", SSMAvailable: true},
	}})
	return root, instances
}

func TestPlainSelectionIsVisibleWithoutColor(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	if !root.theme.Plain {
		t.Fatal("test root is expected to use the plain theme")
	}
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(root.render(), cursorGlyph+" +  "+exploreLabel) {
		t.Fatalf("selected row has no cursor glyph:\n%s", root.render())
	}
}

func TestArrowsMoveTheListWhileSessionsAreShown(t *testing.T) {
	t.Parallel()
	root, instances := instanceRoot(t)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	root.panel.Add(ssm.Session{ID: "s2"}, "worker", "")
	root.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if instances.list.Index() != 1 {
		t.Fatalf("instance index = %d, want 1: down went to the panel", instances.list.Index())
	}
	if root.panel.cursor != 1 {
		t.Fatalf("panel cursor = %d, want it untouched at the last session", root.panel.cursor)
	}
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	root.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if root.panel.cursor != 0 || instances.list.Index() != 1 {
		t.Fatalf("panel=%d list=%d, want up to move only the focused panel", root.panel.cursor, instances.list.Index())
	}
}

func TestKillOnlyWithSessionsFocused(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	press(root, 'x', "x")
	if root.stopping["s1"] {
		t.Fatal("x stopped a session while the list had the focus")
	}
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if cmd := press(root, 'x', "x"); cmd == nil || !root.stopping["s1"] {
		t.Fatal("x did not stop the focused session")
	}
}

func TestEscReturnsFocusToTheList(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if root.focus != focusList {
		t.Fatal("esc did not return the focus to the list")
	}
	if _, ok := root.top().(*InstanceList); !ok {
		t.Fatalf("esc in the panel popped the view, top = %T", root.top())
	}
}

func TestQuitAsksForConfirmationWithSessions(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	if cmd := press(root, 'q', "q"); cmd == nil {
		t.Fatal("q without sessions did not quit")
	} else if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("q without sessions did not quit")
	}
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	press(root, 'q', "q")
	if _, ok := root.top().(*Confirm); !ok {
		t.Fatalf("q with sessions: top = %T, want *Confirm", root.top())
	}
	root.Update(press(root, 'n', "n")())
	if _, ok := root.top().(*InstanceList); !ok {
		t.Fatalf("n did not close the confirmation, top = %T", root.top())
	}
	press(root, 'q', "q")
	_, cmd := root.Update(press(root, 'y', "y")())
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("y did not quit")
	}
}

func TestSecondCtrlCForcesQuit(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	root.Update(ctrlC)
	if _, ok := root.top().(*Confirm); !ok {
		t.Fatalf("ctrl+c with sessions: top = %T, want *Confirm", root.top())
	}
	_, cmd := root.Update(ctrlC)
	if cmd == nil {
		t.Fatal("second ctrl+c returned nil cmd")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("second ctrl+c did not quit")
	}
}

func TestEscWithAppliedFilterKeepsRegionPicker(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profileChosen(aws.Profile{Name: "dev"}))
	root.Update(regionsLoaded{regions: []string{"us-east-1", "eu-west-1"}})
	region := root.top().(*RegionSelect)
	region.list.SetFilterText("eu")
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil {
		root.Update(cmd())
	}
	if root.top() != region {
		t.Fatalf("esc with a filter left the picker, top = %T", root.top())
	}
	if region.list.IsFiltered() {
		t.Fatal("esc did not clear the filter")
	}
}

func TestSuccessStatusExpiresButErrorsStay(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.setStatus(statusSuccess, "sesión iniciada")
	root.Update(tickMsg(time.Now().Add(statusTTL + time.Second)))
	if root.status.text != "" {
		t.Fatalf("success status still shown: %q", root.status.text)
	}
	root.setStatus(statusError, "falló")
	root.Update(tickMsg(time.Now().Add(statusTTL + time.Second)))
	if root.status.text != "falló" {
		t.Fatal("error status expired")
	}
	root.setProgress("esperando autorización…")
	root.Update(tickMsg(time.Now().Add(statusTTL + time.Second)))
	if root.status.text == "" {
		t.Fatal("progress status expired before it was replaced")
	}
}

func TestFooterFitsAndAlwaysOffersHelp(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	for _, focus := range []focusArea{focusList, focusSessions} {
		root.setFocus(focus)
		footer := root.renderFooter(root.baseIndex())
		if width := lipgloss.Width(footer); width > 80 {
			t.Fatalf("footer width = %d at 80 columns: %q", width, footer)
		}
		if !strings.Contains(footer, "? ayuda") {
			t.Fatalf("footer does not offer the help: %q", footer)
		}
	}
	press(root, '?', "?")
	if !root.help.ShowAll || !strings.Contains(root.render(), "cerrar ayuda") {
		t.Fatal("? did not expand the help")
	}
	root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if root.help.ShowAll {
		t.Fatal("esc did not close the full help")
	}
}

func TestShellShortcutRequestsSession(t *testing.T) {
	t.Parallel()
	root, _ := instanceRoot(t)
	cmd := press(root, 's', "s")
	if cmd == nil {
		t.Fatal("s returned nil cmd")
	}
	request, ok := cmd().(sessionRequested)
	if !ok || request.spec.Type != "shell" || request.spec.InstanceID != "i-1" || request.spec.Profile != "prod" {
		t.Fatalf("s request = %#v", request)
	}
}
