package cli

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	appaws "github.com/fedhinen/mars/internal/aws"
	appconfig "github.com/fedhinen/mars/internal/config"
	appversion "github.com/fedhinen/mars/internal/version"
)

type fakeInventory struct {
	mu        sync.Mutex
	discovery []string
}

func (*fakeInventory) Profiles(context.Context) ([]appaws.Profile, error) {
	return []appaws.Profile{{Name: "dev"}, {Name: "prod", Region: "mx-central-1"}}, nil
}

func (*fakeInventory) Regions(context.Context, string) ([]string, error) {
	return []string{"mx-central-1", "us-east-1"}, nil
}

func (*fakeInventory) Instances(context.Context, string, string) ([]appaws.Instance, error) {
	return []appaws.Instance{{ID: "i-001", Name: "bastion", PrivateIP: "10.0.0.4", VPCID: "vpc-1", SSMAvailable: true}}, nil
}

func (f *fakeInventory) DiscoverRemoteResources(_ context.Context, profile, region, vpcID string) appaws.DiscoveryResult {
	f.mu.Lock()
	f.discovery = append(f.discovery, profile+"/"+region+"/"+vpcID)
	f.mu.Unlock()
	return appaws.DiscoveryResult{
		Hosts: []appaws.RemoteResource{{
			Name: "orders", Service: "RDS instance", Engine: "postgres",
			Host: "orders.internal", Port: 5432, VPCID: "vpc-1",
		}},
		Warnings: []string{"Amazon MQ: access denied (mq:ListBrokers)"},
	}
}

func TestApplicationBuildDynamicRemoteHostSession(t *testing.T) {
	t.Parallel()
	// profile 2 (prod), region 1, no filter, instance 1, action 3 (remote
	// host), discovered target 1, local port 15432.
	input := strings.NewReader("2\n1\n\n1\n3\n1\n15432\n")
	var output bytes.Buffer
	inventory := &fakeInventory{}
	app := application{inventory: inventory, prompter: NewPrompter(input, &output), out: &output}

	bookmark, err := app.buildDynamicSession(context.Background(), appconfig.Config{})
	if err != nil {
		t.Fatal(err)
	}
	want := appconfig.Bookmark{
		Type: appconfig.SessionTypeRemoteHost, Profile: "prod", Region: "mx-central-1",
		InstanceID: "i-001", InstanceName: "bastion",
		Host: "orders.internal", RemotePort: 5432, LocalPort: 15432,
	}
	if bookmark.Type != want.Type || bookmark.Profile != want.Profile || bookmark.Region != want.Region ||
		bookmark.InstanceID != want.InstanceID || bookmark.InstanceName != want.InstanceName ||
		bookmark.Host != want.Host || bookmark.RemotePort != want.RemotePort || bookmark.LocalPort != want.LocalPort {
		t.Fatalf("bookmark = %#v, want %#v", bookmark, want)
	}
	if len(inventory.discovery) != 1 || inventory.discovery[0] != "prod/mx-central-1/vpc-1" {
		t.Fatalf("discovery calls = %v, want [prod/mx-central-1/vpc-1]", inventory.discovery)
	}
	if !strings.Contains(output.String(), "Warning discovering Amazon MQ: access denied (mq:ListBrokers)") {
		t.Fatalf("output does not show the discovery warning: %q", output.String())
	}
}

func TestFilterInstances(t *testing.T) {
	t.Parallel()
	instances := []appaws.Instance{
		{ID: "i-001", Name: "api-dev", PrivateIP: "10.0.1.4"},
		{ID: "i-002", Name: "worker", PrivateIP: "10.0.2.5"},
	}
	tests := []struct {
		name   string
		filter string
		wantID string
	}{
		{name: "by name", filter: "API", wantID: "i-001"},
		{name: "by ID", filter: "002", wantID: "i-002"},
		{name: "by IP", filter: "10.0.1", wantID: "i-001"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := filterInstances(instances, tt.filter)
			if len(got) != 1 || got[0].ID != tt.wantID {
				t.Fatalf("filterInstances(%q) = %#v, want ID %s", tt.filter, got, tt.wantID)
			}
		})
	}
}

func TestIsInteractiveTerminal(t *testing.T) {
	t.Parallel()
	var input bytes.Buffer
	var output bytes.Buffer
	if isInteractiveTerminal(&input, &output) {
		t.Fatal("isInteractiveTerminal() = true for buffers, want false")
	}
}

func TestApplicationRunBookmarkDryRun(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	app := application{out: &output, dryRun: true}
	bookmark := appconfig.Bookmark{
		Name: "database", Type: appconfig.SessionTypeRemoteHost,
		Profile: "dev team", Region: "mx-central-1", InstanceID: "i-001",
		Host: "db.internal", RemotePort: 5432, LocalPort: 15432,
	}
	if err := app.runBookmark(context.Background(), bookmark); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "aws ssm start-session") || !strings.Contains(got, "'dev team'") {
		t.Fatalf("dry-run output = %q", got)
	}
}

func TestApplicationRunBookmarkGroupDryRun(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	app := application{out: &output, dryRun: true}
	bookmark := appconfig.Bookmark{
		Name: "stack", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
		Tunnels: []appconfig.Tunnel{
			{Name: "db", Type: appconfig.SessionTypeRemoteHost, Host: "db.internal", RemotePort: 5432, LocalPort: 15432},
			{Name: "redis", Type: appconfig.SessionTypeRemoteHost, Host: "redis.internal", RemotePort: 6379, LocalPort: 16379},
		},
	}
	if err := app.runBookmark(context.Background(), bookmark); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(output.String(), "aws ssm start-session"); got != 2 {
		t.Fatalf("group dry-run commands = %d, want 2: %q", got, output.String())
	}
}

func TestVersionPrintsPlainLogoWhenRedirected(t *testing.T) {
	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "\x1b") {
		t.Fatalf("redirected version has escape codes: %q", got)
	}
	for _, want := range []string{"▟█▙", "mars", "versión " + appversion.Version} {
		if !strings.Contains(got, want) {
			t.Errorf("version output missing %q:\n%s", want, got)
		}
	}
}
