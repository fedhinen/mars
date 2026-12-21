package tui

import (
	"time"

	"github.com/fedhinen/mars/internal/aws"
	"github.com/fedhinen/mars/internal/awscli"
	appconfig "github.com/fedhinen/mars/internal/config"
	"github.com/fedhinen/mars/internal/ssm"
)

type profilesLoaded struct {
	profiles []aws.Profile
	err      error
}

type regionsLoaded struct {
	regions []string
	err     error
}

type instancesLoaded struct {
	instances []aws.Instance
	cached    bool
	warning   string
	err       error
}

type resourcesLoaded struct {
	result aws.DiscoveryResult
	cached bool
}

type profileChosen aws.Profile
type regionChosen string
type actionsRequested aws.Instance
type localForwardRequested aws.Instance
type remoteScanRequested aws.Instance
type popRequested struct{}

// regionChangeRequested opens the region picker for the current profile.
type regionChangeRequested struct{}

// exploreRequested opens the AWS profile explorer from the home view.
type exploreRequested struct{}

// bookmarkRequested launches every session of a configured bookmark.
type bookmarkRequested appconfig.Bookmark

// sessionRequested asks Root to start one session. label, when set, names
// the session in the panel instead of the instance (e.g. "stack/db").
// bookmarkSaveRequested asks Root to append a named bookmark to the config.
type bookmarkSaveRequested appconfig.Bookmark

// bookmarkSaved reports the result of writing a bookmark to the config file.
type bookmarkSaved struct {
	bookmark appconfig.Bookmark
	err      error
}

type sessionRequested struct {
	instance aws.Instance
	spec     ssm.Spec
	label    string
}

type sessionStarted struct {
	instance aws.Instance
	session  ssm.Session
	label    string
	err      error
}

// sessionStartFailed is forwarded to the top view when a session could not
// start, so the view that requested it can show the error and allow a retry.
type sessionStartFailed struct{ err error }

type sessionFinished struct {
	id  string
	err error
}

type sessionKilled struct{ id string }

type shellFinished struct{ err error }
type tickMsg time.Time

// processEventMsg carries external-process lifecycle output, such as AWS SSO
// login progress, into the status line.
type processEventMsg awscli.ProcessEvent
