package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/victorruiz/ssm-manager/internal/aws"
	"github.com/victorruiz/ssm-manager/internal/cache"
	appconfig "github.com/victorruiz/ssm-manager/internal/config"
)

func typeText(model tea.Model, text string) {
	for _, r := range text {
		model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func newTargetScan(t *testing.T) *RemoteResourceScan {
	t.Helper()
	scan := NewRemoteResourceScan(
		context.Background(), fakeInventory{}, cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		newTestRoot(t).theme, aws.Instance{ID: "i-1", Name: "web", VPCID: "vpc-1"}, "prod", "us-east-1",
		[]appconfig.Target{{Name: "orders", Host: "orders.internal", RemotePort: 5432}},
	)
	scan.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	scan.Update(resourcesLoaded{result: aws.DiscoveryResult{Hosts: []aws.RemoteResource{
		{Name: "cache", Service: "ElastiCache", Engine: "redis", Host: "cache.internal", Port: 6379},
	}}})
	return scan
}

func TestRemoteScanListsTargetsAndOtherHost(t *testing.T) {
	t.Parallel()
	scan := newTargetScan(t)
	items := scan.list.Items()
	if len(items) != 3 {
		t.Fatalf("items = %d, want discovered + target + other", len(items))
	}
	target := items[1].(resourceItem)
	if target.resource.Service != configuredService || target.resource.Host != "orders.internal" {
		t.Fatalf("second item = %+v, want configured target", target)
	}
	if !items[2].(resourceItem).other {
		t.Fatal("last item is not \"Otro host…\"")
	}
	content := scan.View().Content
	for _, want := range []string{"cache.internal", "configurado", "orders.internal", otherHostLabel} {
		if !strings.Contains(content, want) {
			t.Errorf("scan view missing %q:\n%s", want, content)
		}
	}
}

func TestRemoteScanTargetUsesItsPort(t *testing.T) {
	t.Parallel()
	scan := newTargetScan(t)
	scan.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd := scan.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	request, ok := cmd().(sessionRequested)
	if !ok {
		t.Fatal("enter on target did not request a session")
	}
	if request.spec.Host != "orders.internal" || request.spec.RemotePort != 5432 || request.spec.LocalPort != 5432 {
		t.Fatalf("spec = %+v", request.spec)
	}
}

func TestRemoteScanOtherHostForm(t *testing.T) {
	t.Parallel()
	scan := newTargetScan(t)
	scan.list.Select(2)
	scan.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !scan.otherForm {
		t.Fatal("enter on \"Otro host…\" did not open the form")
	}
	if _, cmd := scan.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || scan.err == "" {
		t.Fatal("empty host was accepted")
	}
	typeText(scan, "mq.internal")
	scan.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	typeText(scan, "5671")
	_, cmd := scan.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("valid form returned nil cmd, err = %q", scan.err)
	}
	request := cmd().(sessionRequested)
	if request.spec.Type != "remote-host" || request.spec.Host != "mq.internal" ||
		request.spec.RemotePort != 5671 || request.spec.LocalPort != 5671 {
		t.Fatalf("spec = %+v, want mq.internal:5671 with local = remote", request.spec)
	}

	scan.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	typeText(scan, "15671")
	request = func() sessionRequested {
		_, cmd := scan.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		return cmd().(sessionRequested)
	}()
	if request.spec.LocalPort != 15671 {
		t.Fatalf("local port = %d, want 15671", request.spec.LocalPort)
	}

	scan.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if scan.otherForm {
		t.Fatal("esc did not close the form")
	}
	if _, cmd := scan.Update(tea.KeyPressMsg{Code: tea.KeyEscape}); cmd == nil {
		t.Fatal("second esc did not leave the scan")
	}
}

func TestRootPassesMatchingTargetsToScan(t *testing.T) {
	t.Parallel()
	root := NewRoot(context.Background(), Options{
		Inventory: fakeInventory{}, Sessions: NewTestSessionManager(),
		Cache:  cache.Store{Dir: t.TempDir(), TTL: time.Minute},
		Output: &bytes.Buffer{}, Env: []string{"TERM=dumb"},
		Config: appconfig.Config{Targets: []appconfig.Target{
			{Name: "prod-db", Profile: "prod", Host: "prod.internal", RemotePort: 5432},
			{Name: "dev-db", Profile: "dev", Host: "dev.internal", RemotePort: 5432},
		}},
	})
	root.Update(profileChosen(aws.Profile{Name: "prod", Region: "us-east-1"}))
	root.Update(remoteScanRequested(aws.Instance{ID: "i-1", SSMAvailable: true}))
	scan, ok := root.top().(*RemoteResourceScan)
	if !ok {
		t.Fatalf("top = %T, want *RemoteResourceScan", root.top())
	}
	if len(scan.targets) != 1 || scan.targets[0].Name != "prod-db" {
		t.Fatalf("scan targets = %+v, want only prod-db", scan.targets)
	}
}
