package ssm

import (
	"fmt"

	appconfig "github.com/victorruiz/ssm-manager/internal/config"
)

// SpecsFromBookmark turns a bookmark into the session specs needed to launch
// it: one spec for a simple bookmark, or one per tunnel for a multi-tunnel
// bookmark. Tunnels inherit the bookmark's profile, region and instance, and
// may not share a local port.
func SpecsFromBookmark(bookmark appconfig.Bookmark) ([]Spec, error) {
	if len(bookmark.Tunnels) == 0 {
		switch bookmark.Type {
		case appconfig.SessionTypeShell, appconfig.SessionTypeForward, appconfig.SessionTypeRemoteHost:
		default:
			return nil, fmt.Errorf("unsupported session type %q", bookmark.Type)
		}
		return []Spec{{
			Type: string(bookmark.Type), Profile: bookmark.Profile, Region: bookmark.Region,
			InstanceID: bookmark.InstanceID, Host: bookmark.Host,
			RemotePort: bookmark.RemotePort, LocalPort: bookmark.LocalPort,
		}}, nil
	}
	specs := make([]Spec, 0, len(bookmark.Tunnels))
	seenPorts := map[int]struct{}{}
	for _, tunnel := range bookmark.Tunnels {
		if _, duplicate := seenPorts[tunnel.LocalPort]; duplicate {
			return nil, fmt.Errorf("local port %d is repeated in bookmark %q", tunnel.LocalPort, bookmark.Name)
		}
		seenPorts[tunnel.LocalPort] = struct{}{}
		specs = append(specs, Spec{
			Type: string(tunnel.Type), Profile: bookmark.Profile, Region: bookmark.Region,
			InstanceID: bookmark.InstanceID, Host: tunnel.Host,
			RemotePort: tunnel.RemotePort, LocalPort: tunnel.LocalPort,
		})
	}
	return specs, nil
}
