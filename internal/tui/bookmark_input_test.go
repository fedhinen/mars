package tui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/victorruiz/ssm-manager/internal/aws"
	"github.com/victorruiz/ssm-manager/internal/cache"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
	"github.com/victorruiz/ssm-manager/internal/ssm"
)

func forwardSession() ssm.Session {
	return ssm.Session{ID: "s1", Spec: ssm.Spec{
		Type: "remote-host", Profile: "dev", Region: "us-east-1", InstanceID: "i-001",
		Host: "db.internal", RemotePort: 5432, LocalPort: 15432,
	}}
}

func newSavingRoot(t *testing.T, cfg appconfig.Config) (*Root, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("# keep this comment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := NewRoot(context.Background(), Options{
		Inventory: fakeInventory{}, Sessions: NewTestSessionManager(),
		Cache:  cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		Output: &bytes.Buffer{}, Env: []string{"TERM=dumb"},
		Config: cfg, ConfigPath: path,
	})
	root.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return root, path
}

func pressB(root *Root) tea.Cmd {
	_, cmd := root.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	return cmd
}

func TestSuggestBookmarkName(t *testing.T) {
	t.Parallel()
	got := suggestBookmarkName(bookmarkFromSession(forwardSession(), "bastion dev"))
	if got != "bastion-dev-remote-host-15432" {
		t.Fatalf("suggested name = %q", got)
	}
	if bookmark := bookmarkFromSession(forwardSession(), "i-001"); bookmark.InstanceName != "" {
		t.Fatalf("instance name = %q, want empty when it is the ID", bookmark.InstanceName)
	}
}

func TestBOpensBookmarkModalOnlyWithPanelVisible(t *testing.T) {
	t.Parallel()
	root, _ := newSavingRoot(t, appconfig.Config{Bookmarks: []appconfig.Bookmark{stackBookmark()}})
	root.panel.Add(forwardSession(), "bastion", "")
	pressB(root)
	if _, ok := root.top().(*BookmarkNameInput); ok {
		t.Fatal("b opened the modal with the panel hidden")
	}
	root.panelVisible = true
	pressB(root)
	modal, ok := root.top().(*BookmarkNameInput)
	if !ok {
		t.Fatalf("top = %T, want *BookmarkNameInput", root.top())
	}
	if got := modal.name.Value(); got != "bastion-remote-host-15432" {
		t.Fatalf("suggested name = %q", got)
	}
	view := root.render()
	if !strings.Contains(view, "Guardar sesión como bookmark") || !strings.Contains(view, "sesiones activas") {
		t.Fatalf("modal not drawn over the panel host:\n%s", view)
	}
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	root.Update(cmd())
	if _, ok := root.top().(*HomeView); !ok {
		t.Fatalf("top after esc = %T, want *HomeView", root.top())
	}
}

func TestBookmarkModalRejectsDuplicateName(t *testing.T) {
	t.Parallel()
	root, _ := newSavingRoot(t, appconfig.Config{Bookmarks: []appconfig.Bookmark{stackBookmark()}})
	root.panel.Add(forwardSession(), "bastion", "")
	root.panelVisible = true
	pressB(root)
	modal := root.top().(*BookmarkNameInput)
	modal.name.SetValue("stack-dev")
	if _, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("duplicate name was accepted")
	}
	if !strings.Contains(modal.View().Content, "already exists") {
		t.Fatalf("modal does not show the duplicate error:\n%s", modal.View().Content)
	}
}

func TestSavingBookmarkWritesConfigAndUpdatesHome(t *testing.T) {
	t.Parallel()
	root, path := newSavingRoot(t, appconfig.Config{Bookmarks: []appconfig.Bookmark{stackBookmark()}})
	root.panel.Add(forwardSession(), "bastion", "")
	root.panelVisible = true
	pressB(root)
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	request, ok := cmd().(bookmarkSaveRequested)
	if !ok {
		t.Fatal("enter did not request saving")
	}
	_, cmd = root.Update(request)
	if _, ok := root.top().(*HomeView); !ok {
		t.Fatalf("modal not closed, top = %T", root.top())
	}
	root.Update(cmd())
	if root.status.level != statusSuccess {
		t.Fatalf("status = %+v", root.status)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(contents), "# keep this comment\n") {
		t.Fatalf("config lost its comment:\n%s", contents)
	}
	cfg, err := appconfig.Load(path)
	if err != nil || len(cfg.Bookmarks) != 1 || cfg.Bookmarks[0].Name != "bastion-remote-host-15432" {
		t.Fatalf("saved config = %+v, err = %v", cfg, err)
	}
	if len(root.cfg.Bookmarks) != 2 {
		t.Fatalf("in-memory bookmarks = %d, want 2", len(root.cfg.Bookmarks))
	}
	home := root.stack[0].(*HomeView)
	if got := len(home.list.Items()); got != 3 {
		t.Fatalf("home items = %d, want explore + 2 bookmarks", got)
	}
}

func TestSavingFirstBookmarkCreatesHomeBelowStack(t *testing.T) {
	t.Parallel()
	root, _ := newSavingRoot(t, appconfig.Config{})
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	root.Update(bookmarkSaved{bookmark: appconfig.Bookmark{Name: "web", Type: appconfig.SessionTypeShell}})
	if _, ok := root.stack[0].(*HomeView); !ok {
		t.Fatalf("base = %T, want *HomeView", root.stack[0])
	}
	if _, ok := root.top().(*InstanceList); !ok {
		t.Fatalf("top = %T, want the current *InstanceList", root.top())
	}
}

func TestSaveErrorIsShown(t *testing.T) {
	t.Parallel()
	root, _ := newSavingRoot(t, appconfig.Config{})
	root.Update(bookmarkSaved{err: os.ErrPermission})
	if root.status.level != statusError || !strings.Contains(root.status.text, "no se pudo guardar") {
		t.Fatalf("status = %+v", root.status)
	}
}
