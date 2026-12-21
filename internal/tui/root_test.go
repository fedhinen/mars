package tui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/awscli"
	"github.com/fedhinen/mars/internal/cache"
	"github.com/fedhinen/mars/internal/ssm"
)

type fakeInventory struct{}

func (fakeInventory) Profiles(context.Context) ([]aws.Profile, error) {
	return []aws.Profile{{Name: "prod", Region: "us-east-1"}}, nil
}
func (fakeInventory) Regions(context.Context, string) ([]string, error) {
	return []string{"us-east-1"}, nil
}
func (fakeInventory) Instances(context.Context, string, string) ([]aws.Instance, error) {
	return []aws.Instance{{ID: "i-1", Name: "web", State: "running", SSMAvailable: true}}, nil
}
func (fakeInventory) DiscoverRemoteResources(context.Context, string, string, string) aws.DiscoveryResult {
	return aws.DiscoveryResult{Hosts: []aws.RemoteResource{}}
}

func newTestRoot(t *testing.T) *Root {
	t.Helper()
	return NewRoot(context.Background(), Options{
		Inventory: fakeInventory{}, Sessions: NewTestSessionManager(),
		Cache:  cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		Output: &bytes.Buffer{}, Env: []string{"TERM=dumb"},
	})
}

func NewTestSessionManager() *ssm.Manager { return ssm.NewManager(nil) }

func TestRootUsesViewStackAndSkipsDefaultRegionStep(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	if len(root.stack) != 1 {
		t.Fatalf("initial stack length = %d", len(root.stack))
	}
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	if len(root.stack) != 2 {
		t.Fatalf("stack length = %d, want 2", len(root.stack))
	}
	if _, ok := root.top().(*InstanceList); !ok {
		t.Fatalf("top = %T, want *InstanceList", root.top())
	}
	root.Update(popRequested{})
	if len(root.stack) != 1 {
		t.Fatalf("stack length after pop = %d", len(root.stack))
	}
}

func TestRootPushesRegionWhenProfileHasNoDefault(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profileChosen(aws.Profile{Name: "dev"}))
	if _, ok := root.top().(*RegionSelect); !ok {
		t.Fatalf("top = %T, want *RegionSelect", root.top())
	}
}

func TestTabMovesFocusToSessionsWithoutChangingStack(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	before := len(root.stack)
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if root.focus != focusList {
		t.Fatal("tab focused the sessions panel without sessions")
	}
	root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if root.focus != focusSessions || len(root.stack) != before {
		t.Fatalf("focus=%v stack=%d, want sessions and %d", root.focus, len(root.stack), before)
	}
	root.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if root.focus != focusList {
		t.Fatal("second tab did not return the focus to the list")
	}
}

func TestInstanceFilterStartsWithSlash(t *testing.T) {
	t.Parallel()
	view := NewInstanceList(
		context.Background(), fakeInventory{}, cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		newTestRoot(t).theme, "prod", "us-east-1",
	)
	view.Update(instancesLoaded{instances: []aws.Instance{
		{ID: "i-1", Name: "web", SSMAvailable: true}, {ID: "i-2", Name: "worker", SSMAvailable: true},
	}})
	view.Update(tea.KeyPressMsg{Code: '/'})
	if !view.list.SettingFilter() {
		t.Fatal("slash did not activate fuzzy filtering")
	}
	if strings.Contains(view.View().Content, "Filtro:") {
		t.Fatal("instance list still renders a duplicate custom filter")
	}
}

func TestRegionShortcutReplacesInstanceListAndForcesRefresh(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	_, cmd := root.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	if cmd == nil {
		t.Fatal("g on the instance list returned nil cmd")
	}
	root.Update(cmd())
	if _, ok := root.top().(*RegionSelect); !ok {
		t.Fatalf("top = %T, want *RegionSelect", root.top())
	}
	root.Update(regionChosen("eu-west-1"))
	instances, ok := root.top().(*InstanceList)
	if !ok {
		t.Fatalf("top = %T, want *InstanceList", root.top())
	}
	if root.region != "eu-west-1" || !instances.refreshOnInit {
		t.Fatalf("region=%q refreshOnInit=%v, want eu-west-1/true", root.region, instances.refreshOnInit)
	}
}

func TestKilledSessionIsRemovedFromPanelImmediately(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.panel.Add(ssm.Session{ID: "session-1"}, "web", "")
	root.Update(sessionKilled{id: "session-1"})
	if got := root.panel.SelectedID(); got != "" {
		t.Fatalf("selected session = %q, want no selected session", got)
	}
}

func TestProfileAndRegionSelectorsUseTheWholeBody(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profilesLoaded{profiles: []aws.Profile{{Name: "prod"}, {Name: "staging"}}})
	root.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	body := root.layoutViews()
	if body < 30 {
		t.Fatalf("body height = %d, want most of the 40 lines", body)
	}
	profile := root.top().(*ProfileSelect)
	if profile.list.Width() != 120 || profile.list.Height() != body {
		t.Fatalf("profile list size = %dx%d, want 120x%d", profile.list.Width(), profile.list.Height(), body)
	}
	root.Update(profileChosen(aws.Profile{Name: "prod"}))
	root.Update(regionsLoaded{regions: []string{"us-east-1", "eu-west-1", "mx-central-1"}})
	region := root.top().(*RegionSelect)
	if region.list.Width() != 120 || region.list.Height() != body {
		t.Fatalf("region list size = %dx%d, want 120x%d", region.list.Width(), region.list.Height(), body)
	}
}

func TestResponsiveLayoutsStayWithinTerminalWidth(t *testing.T) {
	t.Parallel()
	for _, size := range []struct {
		width  int
		height int
	}{{width: 80, height: 24}, {width: 120, height: 40}, {width: 200, height: 60}} {
		root := newTestRoot(t)
		root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
		root.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		instances := root.top().(*InstanceList)
		instances.Update(instancesLoaded{instances: []aws.Instance{{
			ID: "i-0123456789", Name: "a-very-long-production-instance-name",
			Type: "t3.medium", State: "running", SSMAvailable: true,
		}}})
		root.panel.Add(ssm.Session{ID: "s1"}, "web", "")
		for _, statusText := range []string{"", strings.Repeat("puerto local ocupado: bind: address already in use ", 8)} {
			root.setStatus(statusError, statusText)
			view := root.render()
			if height := lipgloss.Height(view); height > size.height {
				t.Fatalf("%dx%d status %d rendered height = %d", size.width, size.height, len(statusText), height)
			}
			for lineNumber, line := range strings.Split(view, "\n") {
				if width := lipgloss.Width(line); width > size.width {
					t.Fatalf("%dx%d line %d width = %d", size.width, size.height, lineNumber, width)
				}
			}
			if statusText != "" && !strings.Contains(view, "puerto local ocupado") {
				t.Fatalf("%dx%d long status not rendered", size.width, size.height)
			}
		}
	}
}

func TestProcessEventUpdatesStatus(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	events := make(chan awscli.ProcessEvent, 1)
	root.events = events
	_, cmd := root.Update(processEventMsg{Title: "Autorización AWS SSO", Message: "Esperando autorización SSO en el navegador…"})
	if !strings.Contains(root.status.text, "Esperando autorización SSO") || root.status.level != statusInfo {
		t.Fatalf("status after progress event = %#v", root.status)
	}
	if cmd == nil {
		t.Fatal("processEventMsg did not re-subscribe to events")
	}
	events <- awscli.ProcessEvent{Title: "Autorización AWS SSO", Done: true, Err: errors.New("login cancelado")}
	msg, ok := cmd().(processEventMsg)
	if !ok {
		t.Fatal("listener did not produce processEventMsg")
	}
	root.Update(msg)
	if root.status.level != statusError || !strings.Contains(root.status.text, "login cancelado") {
		t.Fatalf("status after failed event = %#v", root.status)
	}
}

func TestSessionFinishedWithErrorUsesErrorLevel(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	root.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	root.Update(sessionFinished{id: "x", err: errors.New("exit status 1: bind: address already in use")})
	if root.status.level != statusError {
		t.Fatalf("status level = %v, want error", root.status.level)
	}
	if !strings.Contains(root.render(), "bind: address already in use") {
		t.Fatal("error status not rendered")
	}
}

// profileInventory returns different instances per profile and counts calls.
type profileInventory struct {
	fakeInventory
	instanceCalls  atomic.Int32
	discoveryCalls atomic.Int32
}

func (f *profileInventory) Instances(_ context.Context, profile, _ string) ([]aws.Instance, error) {
	f.instanceCalls.Add(1)
	return []aws.Instance{{ID: "i-" + profile, Name: profile, State: "running", SSMAvailable: true}}, nil
}

func (f *profileInventory) DiscoverRemoteResources(context.Context, string, string, string) aws.DiscoveryResult {
	f.discoveryCalls.Add(1)
	return aws.DiscoveryResult{Hosts: []aws.RemoteResource{}, Warnings: []string{}}
}

func loadInstances(t *testing.T, view *InstanceList) instancesLoaded {
	t.Helper()
	msg, ok := view.load(false)().(instancesLoaded)
	if !ok {
		t.Fatal("load did not return instancesLoaded")
	}
	return msg
}

func TestInstanceCacheIsolatedByProfile(t *testing.T) {
	t.Parallel()
	inventory := &profileInventory{}
	store := cache.Store{Dir: t.TempDir(), TTL: time.Minute}
	palette := newTestRoot(t).theme

	prod := loadInstances(t, NewInstanceList(context.Background(), inventory, store, palette, "prod", "us-east-1"))
	if prod.err != nil || prod.cached || len(prod.instances) != 1 || prod.instances[0].ID != "i-prod" {
		t.Fatalf("prod load = %+v", prod)
	}
	dev := loadInstances(t, NewInstanceList(context.Background(), inventory, store, palette, "dev", "us-east-1"))
	if dev.err != nil || dev.cached {
		t.Fatalf("dev load = %+v, want fresh (not cached)", dev)
	}
	for _, instance := range dev.instances {
		if instance.ID == "i-prod" {
			t.Fatalf("dev received prod instances: %+v", dev.instances)
		}
	}
	again := loadInstances(t, NewInstanceList(context.Background(), inventory, store, palette, "prod", "us-east-1"))
	if !again.cached || len(again.instances) != 1 || again.instances[0].ID != "i-prod" {
		t.Fatalf("second prod load = %+v, want cached prod instances", again)
	}
	if calls := inventory.instanceCalls.Load(); calls != 2 {
		t.Fatalf("Instances calls = %d, want 2", calls)
	}
}

func TestCorruptInstanceCacheFallsBackToAWS(t *testing.T) {
	t.Parallel()
	inventory := &profileInventory{}
	dir := t.TempDir()
	store := cache.Store{Dir: dir, TTL: time.Minute}
	path := filepath.Join(dir, cache.Key("instances", "prod", "us-east-1")+".json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	view := NewInstanceList(context.Background(), inventory, store, newTestRoot(t).theme, "prod", "us-east-1")
	msg := loadInstances(t, view)
	if inventory.instanceCalls.Load() != 1 {
		t.Fatal("corrupt cache did not fall back to inventory.Instances")
	}
	if msg.err != nil || msg.cached || msg.warning == "" || len(msg.instances) != 1 {
		t.Fatalf("load = %+v, want fresh instances with a cache warning", msg)
	}
	view.SetSize(400, 30)
	view.Update(msg)
	if !strings.Contains(view.View().Content, "cache inválida") {
		t.Fatal("view does not show the cache warning")
	}
}

func TestCorruptResourceCacheFallsBackToAWS(t *testing.T) {
	t.Parallel()
	inventory := &profileInventory{}
	dir := t.TempDir()
	store := cache.Store{Dir: dir, TTL: time.Minute}
	path := filepath.Join(dir, cache.Key("resources", "prod", "us-east-1", "vpc-1")+".json")
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	instance := aws.Instance{ID: "i-1", VPCID: "vpc-1", SSMAvailable: true}
	scan := NewRemoteResourceScan(context.Background(), inventory, store, newTestRoot(t).theme, instance, "prod", "us-east-1", nil)
	msg, ok := scan.load(false)().(resourcesLoaded)
	if !ok {
		t.Fatal("load did not return resourcesLoaded")
	}
	if inventory.discoveryCalls.Load() != 1 || msg.cached || len(msg.result.Warnings) != 1 {
		t.Fatalf("calls=%d load=%+v, want fresh discovery with one cache warning",
			inventory.discoveryCalls.Load(), msg)
	}
}

func openActionMenu(t *testing.T, root *Root) *ActionMenu {
	t.Helper()
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	root.Update(actionsRequested(aws.Instance{ID: "i-123", Name: "web"}))
	menu, ok := root.top().(*ActionMenu)
	if !ok {
		t.Fatalf("top = %T, want *ActionMenu", root.top())
	}
	return menu
}

func TestActionMenuResumesAfterRemoteScanPop(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	menu := openActionMenu(t, root)
	menu.list.Select(2)
	_, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on remote host returned nil cmd")
	}
	msg, ok := cmd().(remoteScanRequested)
	if !ok {
		t.Fatalf("cmd msg = %T, want remoteScanRequested", msg)
	}
	root.Update(msg)
	if _, ok := root.top().(*RemoteResourceScan); !ok {
		t.Fatalf("top = %T, want *RemoteResourceScan", root.top())
	}
	root.Update(popRequested{})
	if root.top() != menu {
		t.Fatalf("top after pop = %T, want the action menu", root.top())
	}
	if menu.pending {
		t.Fatal("menu still pending after returning from remote scan")
	}
	if _, cmd := root.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("enter after resume returned nil cmd")
	}
}

func TestActionMenuRecoversFromSessionStartError(t *testing.T) {
	t.Parallel()
	root := newTestRoot(t)
	menu := openActionMenu(t, root)
	menu.pending = true
	root.starting = 1
	root.Update(sessionStarted{err: errors.New("boom")})
	if menu.pending {
		t.Fatal("menu still pending after session start error")
	}
	if root.starting != 0 {
		t.Fatal("root still starting after session start error")
	}
	if !strings.Contains(menu.View().Content, "boom") {
		t.Fatalf("menu view does not show error:\n%s", menu.View().Content)
	}
}
