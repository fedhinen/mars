package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/smithy-go"
)

// ssoLogins serializes interactive logins per profile. Concurrent operations
// that hit the same expired token share one browser login: generation counts
// completed logins so a waiter that arrives after one finished only retries.
type ssoLogins struct {
	mu          sync.Mutex
	profiles    map[string]*sync.Mutex
	generations map[string]int
}

func (l *ssoLogins) lockFor(profile string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.profiles == nil {
		l.profiles = map[string]*sync.Mutex{}
		l.generations = map[string]int{}
	}
	lock, ok := l.profiles[profile]
	if !ok {
		lock = &sync.Mutex{}
		l.profiles[profile] = lock
	}
	return lock
}

func (l *ssoLogins) generation(profile string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generations[profile]
}

func (l *ssoLogins) bump(profile string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generations[profile]++
}

// withSSORetry runs fn and, if it failed because the profile's SSO token is
// expired or missing, runs the injected login once, drops the memoized config
// and retries fn a single time.
func (s *Service) withSSORetry(ctx context.Context, profile string, fn func() error) error {
	before := s.logins.generation(profile)
	err := fn()
	if err == nil || profile == "" || s.login == nil || !isSSOExpired(err) {
		return err
	}
	lock := s.logins.lockFor(profile)
	lock.Lock()
	if s.logins.generation(profile) == before {
		if loginErr := s.login(ctx, profile); loginErr != nil {
			lock.Unlock()
			return fmt.Errorf("authorizing SSO profile %q: %w", profile, loginErr)
		}
		s.logins.bump(profile)
	}
	s.configs.forget(profile)
	lock.Unlock()
	return fn()
}

// isSSOExpired reports whether err means the SSO session must be renewed with
// an interactive login. Legacy sso_start_url profiles fail with
// ssocreds.InvalidTokenError; sso_session profiles fail in the token provider
// (ssooidc) or in sso:GetRoleCredentials.
func isSSOExpired(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*ssocreds.InvalidTokenError](err); ok {
		return true
	}
	if ssoErr := ssoOperationError(err); ssoErr != nil {
		// Only trust these codes from the SSO services: Amazon MQ, for one, also
		// answers a permission problem with UnauthorizedException.
		if apiErr, ok := errors.AsType[smithy.APIError](ssoErr); ok {
			switch code := apiErr.ErrorCode(); {
			case code == "UnauthorizedException",
				strings.HasPrefix(code, "ExpiredToken"),
				strings.HasPrefix(code, "InvalidGrant"):
				return true
			}
		}
	}
	message := strings.ToLower(err.Error())
	if !strings.Contains(message, "sso") {
		return false
	}
	return strings.Contains(message, "expired") ||
		strings.Contains(message, "invalid") ||
		strings.Contains(message, "cannot be refreshed") ||
		strings.Contains(message, "error loading sso token") ||
		strings.Contains(message, "token does not exist")
}

// ssoOperationError returns the first error in err's tree raised by the SSO or
// SSO OIDC services, which is where sso_session credential refreshes fail.
func ssoOperationError(err error) error {
	if err == nil {
		return nil
	}
	if opErr, ok := err.(*smithy.OperationError); ok {
		if opErr.ServiceID == "SSO" || opErr.ServiceID == "SSO OIDC" {
			return opErr
		}
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() error }:
		return ssoOperationError(wrapped.Unwrap())
	case interface{ Unwrap() []error }:
		for _, inner := range wrapped.Unwrap() {
			if found := ssoOperationError(inner); found != nil {
				return found
			}
		}
	}
	return nil
}
