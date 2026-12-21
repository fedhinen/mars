package awscli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClient_ShellExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		exitCode  string
		wantError bool
	}{
		{name: "session plugin closes with one", exitCode: "1", wantError: false},
		{name: "unexpected failure", exitCode: "2", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client := newScriptClient(t, "#!/bin/sh\nexit "+tt.exitCode+"\n")
			err := client.Shell(context.Background(), "dev", "us-east-1", "i-001")
			if (err != nil) != tt.wantError {
				t.Errorf("Shell() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}

func TestClient_StartBackgroundReportsCompletion(t *testing.T) {
	t.Parallel()
	client := newScriptClient(t, "#!/bin/sh\nexit 0\n")
	session, err := client.StartBackground(context.Background(), SessionSpec{
		Type: "port-forward", Profile: "dev", Region: "us-east-1",
		InstanceID: "i-001", RemotePort: 8080, LocalPort: 8080,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-session.Done:
		if err != nil {
			t.Fatalf("background completion: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("background process did not report completion")
	}
}

func TestClient_StopBackgroundReportsCompletion(t *testing.T) {
	t.Parallel()
	client := newScriptClient(t, "#!/bin/sh\nexec sleep 10\n")
	session, err := client.StartBackground(context.Background(), SessionSpec{
		Type: "port-forward", Profile: "", Region: "us-east-1", InstanceID: "i-001",
		RemotePort: 8080, LocalPort: 8080,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-session.Done:
		if err != nil {
			t.Fatalf("stopped background process reported error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stopped background process did not report completion")
	}
}

func TestClient_StartBackgroundReportsFailureOutput(t *testing.T) {
	t.Parallel()
	client := newScriptClient(t, "#!/bin/sh\necho 'bind: address already in use' >&2\nexit 1\n")
	session, err := client.StartBackground(context.Background(), SessionSpec{
		Type: "port-forward", Profile: "", Region: "us-east-1", InstanceID: "i-001",
		RemotePort: 5432, LocalPort: 5432,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-session.Done:
		if err == nil || !strings.Contains(err.Error(), "bind: address already in use") {
			t.Fatalf("background failure error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("failed background process did not report completion")
	}
}

func TestTailBufferKeepsLastLines(t *testing.T) {
	t.Parallel()
	tail := &tailBuffer{}
	_, _ = tail.Write([]byte(strings.Repeat("x", 2*tailBufferLimit) + "\n"))
	_, _ = tail.Write([]byte("one\n\ntwo\nthree\n  four  \n"))
	if got := len(tail.data); got > tailBufferLimit {
		t.Fatalf("tail retained %d bytes, limit %d", got, tailBufferLimit)
	}
	if got := tail.lastLines(3); got != "two | three | four" {
		t.Fatalf("lastLines(3) = %q", got)
	}
}

func TestClient_ExpiredSSOSessionRequestsLoginAndRetries(t *testing.T) {
	t.Parallel()
	statePath := filepath.Join(t.TempDir(), "authorized")
	script := `#!/bin/sh
if [ "$1 $2" = "sso login" ]; then
  touch "` + statePath + `"
  exit 0
fi
if [ ! -f "` + statePath + `" ]; then
  echo "The SSO session associated with this profile has expired or is otherwise invalid." >&2
  exit 1
fi
echo '{"Account":"123"}'
`
	client := newScriptClient(t, script)

	output, err := client.output(context.Background(), "sts", "get-caller-identity", "--profile", "dev-sso")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(output), `"Account"`) {
		t.Fatalf("output() = %q, want the retried response", output)
	}
}

func TestClient_NonSSOAuthErrorDoesNotRequestLogin(t *testing.T) {
	t.Parallel()
	client := newScriptClient(t, "#!/bin/sh\necho 'Unable to locate credentials' >&2\nexit 1\n")

	_, err := client.output(context.Background(), "sts", "get-caller-identity", "--profile", "dev")
	if err == nil || !strings.Contains(err.Error(), "Unable to locate credentials") {
		t.Fatalf("output() error = %v, want original credential error", err)
	}
}

func TestClient_SessionCommandAuthorizesExpiredSSOBookmark(t *testing.T) {
	t.Parallel()
	statePath := filepath.Join(t.TempDir(), "authorized")
	script := `#!/bin/sh
case "$1 $2 $3" in
  "configure get sso_session") echo "my-sso"; exit 0 ;;
  "sso login --profile") touch "` + statePath + `"; exit 0 ;;
  "sts get-caller-identity")
    if [ ! -f "` + statePath + `" ]; then echo "SSO session expired" >&2; exit 1; fi
    echo '{}'; exit 0 ;;
esac
exit 0
`
	client := newScriptClient(t, script)
	if _, err := client.SessionCommand(context.Background(), SessionSpec{Type: "shell", Profile: "dev-sso", Region: "us-east-1", InstanceID: "i-001"}); err != nil {
		t.Fatal(err)
	}
}

func TestSessionCommandString(t *testing.T) {
	t.Parallel()
	command, err := SessionCommandString(SessionSpec{
		Type: "remote-host", Profile: "dev team", Region: "mx-central-1",
		InstanceID: "i-001", Host: "db.internal", RemotePort: 5432, LocalPort: 15432,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"aws ssm start-session", "--document-name AWS-StartPortForwardingSessionToRemoteHost", "'dev team'", "localPortNumber"} {
		if !strings.Contains(command, expected) {
			t.Errorf("SessionCommandString() = %q, want %q", command, expected)
		}
	}
}

func TestClient_SSOLoginPublishesProcessOutput(t *testing.T) {
	t.Parallel()
	client := newScriptClient(t, "#!/bin/sh\necho 'browser login URL'\n")
	client.events = make(chan ProcessEvent, 4)
	var stdout bytes.Buffer
	client.Stdout = &stdout
	if err := client.SSOLogin(context.Background(), "dev"); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("SSOLogin wrote raw output to TUI writer: %q", stdout.String())
	}
	started := <-client.events
	output := <-client.events
	done := <-client.events
	if !strings.Contains(started.Message, "navegador") || output.Message != "browser login URL" || !done.Done {
		t.Fatalf("unexpected process events: %#v %#v %#v", started, output, done)
	}
}

func newScriptClient(t *testing.T, script string) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-aws")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Client{
		AWSPath: path,
		Stdin:   nil,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
}
