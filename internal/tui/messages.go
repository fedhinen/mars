package tui

import (
	"time"

	"github.com/victorruiz/ssm-manager/internal/aws"
	"github.com/victorruiz/ssm-manager/internal/awscli"
	"github.com/victorruiz/ssm-manager/internal/ssm"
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

type sessionRequested struct {
	instance aws.Instance
	spec     ssm.Spec
}

type sessionStarted struct {
	instance aws.Instance
	session  ssm.Session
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
