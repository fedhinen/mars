package ssm

import (
	"strings"
	"testing"

	appconfig "github.com/victorruiz/ssm-manager/internal/config"
)

func TestSpecsFromBookmark(t *testing.T) {
	t.Parallel()
	base := appconfig.Bookmark{Name: "b", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001"}
	shell := base
	shell.Type = appconfig.SessionTypeShell
	forward := base
	forward.Type, forward.RemotePort, forward.LocalPort = appconfig.SessionTypeForward, 8080, 18080
	remote := base
	remote.Type, remote.Host, remote.RemotePort, remote.LocalPort = appconfig.SessionTypeRemoteHost, "db.internal", 5432, 15432
	tunnels := base
	tunnels.Tunnels = []appconfig.Tunnel{
		{Name: "db", Type: appconfig.SessionTypeRemoteHost, Host: "db.internal", RemotePort: 5432, LocalPort: 15432},
		{Name: "app", Type: appconfig.SessionTypeForward, RemotePort: 8080, LocalPort: 18080},
	}

	tests := []struct {
		name     string
		bookmark appconfig.Bookmark
		want     []Spec
	}{
		{name: "shell", bookmark: shell, want: []Spec{{Type: "shell", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001"}}},
		{name: "port-forward", bookmark: forward, want: []Spec{{
			Type: "port-forward", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
			RemotePort: 8080, LocalPort: 18080,
		}}},
		{name: "remote-host", bookmark: remote, want: []Spec{{
			Type: "remote-host", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
			Host: "db.internal", RemotePort: 5432, LocalPort: 15432,
		}}},
		{name: "tunnels", bookmark: tunnels, want: []Spec{
			{Type: "remote-host", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
				Host: "db.internal", RemotePort: 5432, LocalPort: 15432},
			{Type: "port-forward", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
				RemotePort: 8080, LocalPort: 18080},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := SpecsFromBookmark(tt.bookmark)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("SpecsFromBookmark() = %#v, want %#v", got, tt.want)
			}
			for index := range got {
				if got[index] != tt.want[index] {
					t.Errorf("spec %d = %#v, want %#v", index, got[index], tt.want[index])
				}
			}
		})
	}
}

func TestSpecsFromBookmarkRejectsRepeatedLocalPort(t *testing.T) {
	t.Parallel()
	bookmark := appconfig.Bookmark{
		Name: "stack", Profile: "dev", Region: "mx-central-1", InstanceID: "i-001",
		Tunnels: []appconfig.Tunnel{
			{Name: "a", Type: appconfig.SessionTypeForward, RemotePort: 80, LocalPort: 18080},
			{Name: "b", Type: appconfig.SessionTypeForward, RemotePort: 81, LocalPort: 18080},
		},
	}
	_, err := SpecsFromBookmark(bookmark)
	if err == nil || !strings.Contains(err.Error(), "18080") {
		t.Fatalf("SpecsFromBookmark() error = %v, want repeated port error", err)
	}
}

func TestSpecsFromBookmarkRejectsUnknownType(t *testing.T) {
	t.Parallel()
	_, err := SpecsFromBookmark(appconfig.Bookmark{Name: "x", Type: "telnet"})
	if err == nil {
		t.Fatal("SpecsFromBookmark() error = nil, want unsupported type")
	}
}
