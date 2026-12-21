package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/cache"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/ssm"
)

func stackBookmark() appconfig.Bookmark {
	return appconfig.Bookmark{
		Name: "stack-dev", Profile: "dev", Region: "us-east-1", InstanceID: "i-001", InstanceName: "bastion",
		Tunnels: []appconfig.Tunnel{
			{Name: "db", Type: appconfig.SessionTypeRemoteHost, Host: "db.internal", RemotePort: 5432, LocalPort: 15432},
			{Name: "redis", Type: appconfig.SessionTypeRemoteHost, Host: "redis.internal", RemotePort: 6379, LocalPort: 16379},
		},
	}
}

func newBookmarkRoot(t *testing.T, dryRun bool) *Root {
	t.Helper()
	return NewRoot(context.Background(), Options{
		Inventory: fakeInventory{}, Sessions: NewTestSessionManager(),
		Cache:  cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		Output: &bytes.Buffer{}, Env: []string{"TERM=dumb"}, DryRun: dryRun,
		Config: appconfig.Config{Bookmarks: []appconfig.Bookmark{
			{Name: "api", Type: appconfig.SessionTypeShell, Profile: "dev", Region: "us-east-1", InstanceID: "i-001"},
			stackBookmark(),
		}},
	})
}

func TestBaseViewDependsOnBookmarks(t *testing.T) {
	t.Parallel()
	if _, ok := newTestRoot(t).top().(*ProfileSelect); !ok {
		t.Fatalf("without bookmarks top = %T, want *ProfileSelect", newTestRoot(t).top())
	}
	root := newBookmarkRoot(t, false)
	home, ok := root.top().(*HomeView)
	if !ok {
		t.Fatalf("with bookmarks top = %T, want *HomeView", root.top())
	}
	if got := len(home.list.Items()); got != 3 {
		t.Fatalf("home items = %d, want explore + 2 bookmarks", got)
	}
	home.SetSize(120, 30)
	content := home.View().Content
	for _, want := range []string{"Explorar perfiles AWS", "api", "stack-dev", "2 túneles"} {
		if !strings.Contains(content, want) {
			t.Errorf("home view missing %q:\n%s", want, content)
		}
	}
}

func TestExploreFromHomeAndEscReturns(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	msg, ok := cmd().(exploreRequested)
	if !ok {
		t.Fatalf("enter on explore = %T, want exploreRequested", msg)
	}
	root.Update(msg)
	if _, ok := root.top().(*ProfileSelect); !ok {
		t.Fatalf("top = %T, want *ProfileSelect", root.top())
	}
	root.Update(profilesLoaded{profiles: []aws.Profile{{Name: "prod"}}})
	_, cmd = root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("esc on nested ProfileSelect returned nil cmd")
	}
	_, cmd = root.Update(cmd())
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal("esc on nested ProfileSelect quit the program")
		}
	}
	if _, ok := root.top().(*HomeView); !ok {
		t.Fatalf("top after esc = %T, want *HomeView", root.top())
	}
}

func TestEscOnBaseProfileSelectStays(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profilesLoaded{profiles: []aws.Profile{{Name: "prod"}}})
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if _, cmd = root.Update(cmd()); cmd != nil {
		t.Fatal("esc on base ProfileSelect returned a command (quit)")
	}
	if _, ok := root.top().(*ProfileSelect); !ok || len(root.stack) != 1 {
		t.Fatalf("top = %T (stack %d), want the base *ProfileSelect", root.top(), len(root.stack))
	}
}

func TestBookmarkWithTunnelsDryRunShowsAllCommands(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, true)
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	root.Update(bookmarkRequested(stackBookmark()))
	if got := strings.Count(root.status.text, "aws ssm start-session"); got != 2 {
		t.Fatalf("status commands = %d, want 2: %q", got, root.status.text)
	}
	if root.starting != 0 {
		t.Fatalf("starting = %d after dry-run, want 0", root.starting)
	}
	view := root.render()
	if height := lipgloss.Height(view); height > 24 {
		t.Fatalf("rendered height = %d, want <= 24", height)
	}
	if got := strings.Count(view, "aws ssm start-session"); got != 2 {
		t.Fatalf("rendered commands = %d, want 2:\n%s", got, view)
	}
}

func TestBookmarkWithTunnelsStartsEachTunnelOnce(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	_, cmd := root.Update(bookmarkRequested(stackBookmark()))
	if cmd == nil || root.starting != 2 {
		t.Fatalf("starting = %d (cmd nil: %v), want 2 pending sessions", root.starting, cmd == nil)
	}
	if _, cmd := root.Update(bookmarkRequested(stackBookmark())); cmd != nil || root.starting != 2 {
		t.Fatal("a second request while starting was not ignored")
	}
	instance := aws.Instance{ID: "i-001", Name: "bastion"}
	root.Update(sessionStarted{instance: instance, label: "stack-dev/db", session: ssm.Session{ID: "a"}})
	root.Update(sessionStarted{instance: instance, label: "stack-dev/redis", session: ssm.Session{ID: "b"}})
	if root.starting != 0 || root.panel.Len() != 2 {
		t.Fatalf("starting=%d sessions=%d, want 0/2", root.starting, root.panel.Len())
	}
	root.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	view := root.render()
	for _, want := range []string{"stack-dev/db", "stack-dev/redis"} {
		if !strings.Contains(view, want) {
			t.Errorf("panel missing %q:\n%s", want, view)
		}
	}
	if _, ok := root.top().(*HomeView); !ok {
		t.Fatalf("top = %T, want *HomeView", root.top())
	}
}

func TestBookmarkRequestsLabels(t *testing.T) {
	t.Parallel()
	requests, err := bookmarkRequests(stackBookmark())
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || requests[0].label != "stack-dev/db" || requests[1].label != "stack-dev/redis" {
		t.Fatalf("requests = %+v", requests)
	}
	simple, err := bookmarkRequests(appconfig.Bookmark{
		Name: "api", Type: appconfig.SessionTypeShell, Profile: "dev", Region: "us-east-1", InstanceID: "i-001",
	})
	if err != nil || len(simple) != 1 || simple[0].label != "api" {
		t.Fatalf("simple requests = %+v, err = %v", simple, err)
	}
}

func TestHomePanelFocusAndFitsTerminal(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if strings.Contains(root.render(), "sesiones (") {
		t.Fatal("panel rendered without sessions")
	}
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if root.focus != focusSessions {
		t.Fatal("tab on home did not focus the sessions panel")
	}
	view := root.render()
	if !strings.Contains(view, "sesiones (1)") {
		t.Fatal("panel not rendered under the home view")
	}
	if height := lipgloss.Height(view); height > 24 {
		t.Fatalf("rendered height = %d, want <= 24", height)
	}
	for number, line := range strings.Split(view, "\n") {
		if width := lipgloss.Width(line); width > 80 {
			t.Fatalf("line %d width = %d", number, width)
		}
	}
}

func TestPanelKeysIgnoredWhileFiltering(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	root.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	root.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if root.stopping["s1"] {
		t.Fatal("typing x in the filter killed a session")
	}
}

func TestHomeShowsLogoOnlyWhenEveryRowFits(t *testing.T) {
	t.Parallel()
	root := newBookmarkRoot(t, false)
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := root.render()
	if !strings.Contains(view, "sesiones de AWS Systems Manager") {
		t.Fatalf("logo missing from home at 80x24:\n%s", view)
	}
	if height := lipgloss.Height(view); height > 24 {
		t.Fatalf("rendered height = %d, want <= 24", height)
	}

	home := root.top().(*HomeView)
	bookmarks := make([]appconfig.Bookmark, 15)
	for index := range bookmarks {
		bookmarks[index] = appconfig.Bookmark{
			Name: "b" + string(rune('a'+index)), Type: appconfig.SessionTypeShell,
			Profile: "dev", Region: "us-east-1", InstanceID: "i-001",
		}
	}
	home.SetBookmarks(bookmarks)
	content := home.View().Content
	if strings.Contains(content, "sesiones de AWS Systems Manager") {
		t.Fatal("logo shown although it pushes bookmarks to another page")
	}
	if !strings.Contains(content, "bo") {
		t.Fatalf("last bookmark not visible:\n%s", content)
	}
}

func TestProfileLoadingShowsLogo(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if view := root.render(); !strings.Contains(view, "sesiones de AWS Systems Manager") {
		t.Fatalf("logo missing while profiles load:\n%s", view)
	}
}
