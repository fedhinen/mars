package awscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Client struct {
	AWSPath string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	events  chan ProcessEvent
}

// ProcessEvent describes lifecycle output from an external process. Consumers
// can render these events without mixing subprocess logs with structured data.
type ProcessEvent struct {
	Title   string
	Message string
	Done    bool
	Err     error
}

func New() (*Client, error) {
	awsPath, err := exec.LookPath("aws")
	if err != nil {
		return nil, errors.New("AWS CLI is not installed or is not in PATH")
	}
	if _, err := exec.LookPath("session-manager-plugin"); err != nil {
		return nil, errors.New("Session Manager Plugin is not installed or is not in PATH")
	}
	return &Client{
		AWSPath: awsPath,
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		events:  make(chan ProcessEvent, 32),
	}, nil
}

// ProcessEvents returns external-process lifecycle events. The channel remains
// open for the lifetime of the client.
func (c *Client) ProcessEvents() <-chan ProcessEvent {
	if c.events == nil {
		c.events = make(chan ProcessEvent, 32)
	}
	return c.events
}

func (c *Client) emit(event ProcessEvent) {
	if c.events == nil {
		return
	}
	select {
	case c.events <- event:
	default:
	}
}

func (c *Client) Shell(ctx context.Context, profile, region, instanceID string) error {
	return c.runSession(ctx, profile, region, instanceID, "", nil)
}

type SessionSpec struct {
	Type       string
	Profile    string
	Region     string
	InstanceID string
	Host       string
	RemotePort int
	LocalPort  int
}

type BackgroundSession struct {
	PID       int
	StartedAt time.Time
	Done      <-chan error
	stop      func() error
}

func (s *BackgroundSession) Stop() error { return s.stop() }

// NewBackgroundSession builds a process handle for alternate launchers and
// tests without exposing the stop callback as mutable state.
func NewBackgroundSession(
	pid int,
	startedAt time.Time,
	done <-chan error,
	stop func() error,
) *BackgroundSession {
	return &BackgroundSession{PID: pid, StartedAt: startedAt, Done: done, stop: stop}
}

func (c *Client) SessionCommand(ctx context.Context, spec SessionSpec) (*exec.Cmd, error) {
	if err := c.authorizeSSOProfile(ctx, spec.Profile); err != nil {
		return nil, err
	}
	args, err := SessionArguments(spec)
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, c.AWSPath, args...), nil
}

// SessionArguments returns the exact AWS CLI arguments for a session.
func SessionArguments(spec SessionSpec) ([]string, error) {
	args := []string{"ssm", "start-session", "--profile", spec.Profile, "--region", spec.Region, "--target", spec.InstanceID}
	var document string
	var parameters map[string][]string
	switch spec.Type {
	case "shell":
	case "port-forward":
		document = "AWS-StartPortForwardingSession"
		parameters = map[string][]string{"portNumber": {strconv.Itoa(spec.RemotePort)}, "localPortNumber": {strconv.Itoa(spec.LocalPort)}}
	case "remote-host":
		document = "AWS-StartPortForwardingSessionToRemoteHost"
		parameters = map[string][]string{"host": {spec.Host}, "portNumber": {strconv.Itoa(spec.RemotePort)}, "localPortNumber": {strconv.Itoa(spec.LocalPort)}}
	default:
		return nil, fmt.Errorf("unsupported session type %q", spec.Type)
	}
	if document != "" {
		encoded, err := json.Marshal(parameters)
		if err != nil {
			return nil, fmt.Errorf("encoding session parameters: %w", err)
		}
		args = append(args, "--document-name", document, "--parameters", string(encoded))
	}
	return args, nil
}

// SessionCommandString returns a shell-safe, copyable equivalent command.
func SessionCommandString(spec SessionSpec) (string, error) {
	args, err := SessionArguments(spec)
	if err != nil {
		return "", err
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, "aws")
	for _, arg := range args {
		quoted = append(quoted, shellQuote(arg))
	}
	return strings.Join(quoted, " "), nil
}

func (c *Client) authorizeSSOProfile(ctx context.Context, profile string) error {
	if profile == "" {
		return nil
	}
	for _, key := range []string{"sso_session", "sso_start_url"} {
		output, err := c.runOutput(ctx, "configure", "get", key, "--profile", profile)
		if err == nil && strings.TrimSpace(string(output)) != "" {
			_, err = c.output(ctx, "sts", "get-caller-identity", "--profile", profile, "--output", "json")
			return err
		}
	}
	return nil
}

func (c *Client) StartBackground(ctx context.Context, spec SessionSpec) (*BackgroundSession, error) {
	// The caller decides whether this session outlives its parent operation.
	// The ssm.Manager passes a detached parent with an individual cancel branch.
	sessionCtx, cancel := context.WithCancel(ctx)
	cmd, err := c.SessionCommand(sessionCtx, spec)
	if err != nil {
		cancel()
		return nil, err
	}
	tail := &tailBuffer{}
	cmd.Stdin = nil
	cmd.Stdout = tail
	cmd.Stderr = tail
	configureDetached(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("starting session: %w", err)
	}
	var stopped atomic.Bool
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		// A tunnel we stopped ourselves (Stop, or cancellation of its context by
		// Kill/Forget/Close or app shutdown) is not a failure, whatever its exit
		// code. The context is checked before our own cancel() below.
		if stopped.Load() || sessionCtx.Err() != nil {
			err = nil
		} else if err != nil {
			if detail := tail.lastLines(3); detail != "" {
				err = fmt.Errorf("%w: %s", err, detail)
			}
		}
		done <- err
		close(done)
		cancel()
	}()
	var once sync.Once
	return &BackgroundSession{PID: cmd.Process.Pid, StartedAt: time.Now(), Done: done, stop: func() error {
		var stopErr error
		once.Do(func() {
			stopped.Store(true)
			stopErr = stopProcess(cmd)
			if stopErr != nil {
				return
			}
			// aws may leave the session-manager-plugin child alive after the
			// interrupt. Give the whole process group a short grace period,
			// then terminate it so the Done event cannot remain pending forever.
			go func() {
				time.Sleep(750 * time.Millisecond)
				forceKillProcess(cmd)
			}()
		})
		return stopErr
	}}, nil
}

func (c *Client) Forward(
	ctx context.Context,
	profile string,
	region string,
	instanceID string,
	remotePort int,
	localPort int,
) error {
	parameters := map[string][]string{
		"portNumber":      {strconv.Itoa(remotePort)},
		"localPortNumber": {strconv.Itoa(localPort)},
	}
	return c.runSession(
		ctx,
		profile,
		region,
		instanceID,
		"AWS-StartPortForwardingSession",
		parameters,
	)
}

func (c *Client) ForwardHost(
	ctx context.Context,
	profile string,
	region string,
	instanceID string,
	host string,
	remotePort int,
	localPort int,
) error {
	parameters := map[string][]string{
		"host":            {host},
		"portNumber":      {strconv.Itoa(remotePort)},
		"localPortNumber": {strconv.Itoa(localPort)},
	}
	return c.runSession(
		ctx,
		profile,
		region,
		instanceID,
		"AWS-StartPortForwardingSessionToRemoteHost",
		parameters,
	)
}

func (c *Client) runSession(
	ctx context.Context,
	profile string,
	region string,
	instanceID string,
	document string,
	parameters map[string][]string,
) error {
	spec := SessionSpec{Type: "shell", Profile: profile, Region: region, InstanceID: instanceID}
	if document == "AWS-StartPortForwardingSession" {
		spec.Type = "port-forward"
	}
	if document == "AWS-StartPortForwardingSessionToRemoteHost" {
		spec.Type = "remote-host"
	}
	if values := parameters["host"]; len(values) > 0 {
		spec.Host = values[0]
	}
	if values := parameters["portNumber"]; len(values) > 0 {
		spec.RemotePort, _ = strconv.Atoi(values[0])
	}
	if values := parameters["localPortNumber"]; len(values) > 0 {
		spec.LocalPort, _ = strconv.Atoi(values[0])
	}
	cmd, err := c.SessionCommand(ctx, spec)
	if err != nil {
		return err
	}
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting session: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	interrupted := false
	for {
		select {
		case <-interrupts:
			interrupted = true
		case err := <-done:
			if interrupted {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isNormalSessionExit(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("session ended: %w", err)
			}
			return nil
		}
	}
}

func isNormalSessionExit(err error) bool {
	if err == nil {
		return true
	}
	exitError, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	return exitError.ExitCode() == 1 || exitError.ExitCode() == 130
}

// IsNormalSessionExit reports the exit statuses emitted by the Session Manager
// plugin when a user closes an otherwise healthy session.
func IsNormalSessionExit(err error) bool { return isNormalSessionExit(err) }

func (c *Client) output(ctx context.Context, args ...string) ([]byte, error) {
	output, err := c.runOutput(ctx, args...)
	if err == nil || !isExpiredSSOSession(err.Error()) {
		return output, err
	}

	profile := argumentValue(args, "--profile")
	if profile == "" {
		return nil, err
	}
	if loginErr := c.SSOLogin(ctx, profile); loginErr != nil {
		return nil, fmt.Errorf("authorizing SSO profile %q: %w", profile, loginErr)
	}
	return c.runOutput(ctx, args...)
}

func (c *Client) runOutput(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.AWSPath, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return nil, errors.New(message)
	}
	return stdout.Bytes(), nil
}

func (c *Client) SSOLogin(ctx context.Context, profile string) error {
	cmd := exec.CommandContext(ctx, c.AWSPath, "sso", "login", "--profile", profile)
	cmd.Stdin = c.Stdin
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	c.emit(ProcessEvent{Title: "Autorización AWS SSO", Message: "Esperando autorización SSO en el navegador…"})
	err := cmd.Run()
	log := strings.TrimSpace(output.String())
	if log != "" {
		c.emit(ProcessEvent{Title: "Autorización AWS SSO", Message: log})
	}
	c.emit(ProcessEvent{Title: "Autorización AWS SSO", Done: true, Err: err})
	if err != nil {
		return fmt.Errorf("aws sso login: %w", err)
	}
	return nil
}

func shellQuote(value string) string {
	if value != "" && !strings.ContainsAny(value, " \t\n'\"\\$`()<>|;&*?![]{}") {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\\"'\\\"'") + "'"
}

func isExpiredSSOSession(message string) bool {
	message = strings.ToLower(message)
	if !strings.Contains(message, "sso") {
		return false
	}
	return strings.Contains(message, "expired") ||
		strings.Contains(message, "invalid") ||
		strings.Contains(message, "error loading sso token") ||
		strings.Contains(message, "token does not exist")
}

func argumentValue(args []string, name string) string {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == name {
			return args[index+1]
		}
	}
	return ""
}
