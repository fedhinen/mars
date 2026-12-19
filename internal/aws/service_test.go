package aws

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/smithy-go"
)

func TestParseProfiles(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config")
	contents := []byte(`[default]
region = us-east-1

[profile prod-admin]
region=us-west-2

[profile dev]
output = json

[sso-session company]
sso_region = us-east-1
`)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	profiles, err := ParseProfiles(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{
		{Name: "default", Region: "us-east-1"},
		{Name: "dev"},
		{Name: "prod-admin", Region: "us-west-2"},
	}
	if len(profiles) != len(want) {
		t.Fatalf("ParseProfiles() = %#v, want %#v", profiles, want)
	}
	for index := range want {
		if profiles[index] != want[index] {
			t.Errorf("profile %d = %#v, want %#v", index, profiles[index], want[index])
		}
	}
}

func TestService_InstancesFollowsPagination(t *testing.T) {
	t.Parallel()
	running := &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning}
	fakeEC2 := &fakeEC2{pages: map[string]*ec2.DescribeInstancesOutput{
		"": {
			NextToken: str("page-2"),
			Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
				{InstanceId: str("i-002"), State: running, InstanceType: ec2types.InstanceTypeT3Micro,
					PrivateIpAddress: str("10.0.0.2"), VpcId: str("vpc-1"),
					Tags: []ec2types.Tag{{Key: str("Env"), Value: str("dev")}, {Key: str("Name"), Value: str("worker")}}},
			}}},
		},
		"page-2": {
			Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
				{InstanceId: str("i-001"), State: running, VpcId: str("vpc-1"),
					Tags: []ec2types.Tag{{Key: str("Name"), Value: str("api")}}},
				{InstanceId: str("i-003"), State: &ec2types.InstanceState{Name: ec2types.InstanceStateNameStopped}},
			}}},
		},
	}}
	fakeSSM := &fakeSSM{pages: map[string]*ssm.DescribeInstanceInformationOutput{
		"":     {NextToken: str("next"), InstanceInformationList: []ssmtypes.InstanceInformation{{InstanceId: str("i-001")}}},
		"next": {InstanceInformationList: []ssmtypes.InstanceInformation{{InstanceId: str("i-002")}}},
	}}
	service := newTestService(clients{ec2: fakeEC2, ssm: fakeSSM}, nil, nil)

	instances, err := service.Instances(context.Background(), "dev", "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []Instance{
		{ID: "i-003", State: "stopped"},
		{ID: "i-001", Name: "api", State: "running", VPCID: "vpc-1", SSMAvailable: true},
		{ID: "i-002", Name: "worker", PrivateIP: "10.0.0.2", Type: "t3.micro", State: "running", VPCID: "vpc-1", SSMAvailable: true},
	}
	if len(instances) != len(want) {
		t.Fatalf("Instances() = %#v, want %#v", instances, want)
	}
	for index := range want {
		if instances[index] != want[index] {
			t.Errorf("instance %d = %#v, want %#v", index, instances[index], want[index])
		}
	}
	if got := fakeEC2.instanceCall.Load(); got != 2 {
		t.Errorf("DescribeInstances calls = %d, want 2 pages", got)
	}
	filters := fakeSSM.filters[0]
	if len(filters) != 1 || *filters[0].Key != "PingStatus" || filters[0].Values[0] != "Online" {
		t.Errorf("DescribeInstanceInformation filters = %#v, want PingStatus=Online", filters)
	}
}

func TestService_RegionsSkipsNotOptedIn(t *testing.T) {
	t.Parallel()
	fakeEC2 := &fakeEC2{regions: func() (*ec2.DescribeRegionsOutput, error) {
		return &ec2.DescribeRegionsOutput{Regions: []ec2types.Region{
			{RegionName: str("us-east-1"), OptInStatus: str("opt-in-not-required")},
			{RegionName: str("af-south-1"), OptInStatus: str("not-opted-in")},
			{RegionName: str("mx-central-1"), OptInStatus: str("opted-in")},
		}}, nil
	}}
	service := newTestService(clients{ec2: fakeEC2}, nil, nil)

	regions, err := service.Regions(context.Background(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(regions, ",") != "mx-central-1,us-east-1" {
		t.Fatalf("Regions() = %v", regions)
	}
}

func TestService_ExpiredSSOLogsInOnceAndRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		expired error
	}{
		{name: "legacy sso_start_url profile", expired: &ssocreds.InvalidTokenError{}},
		{name: "sso_session profile", expired: &smithy.OperationError{
			ServiceID: "EC2", OperationName: "DescribeRegions",
			Err: fmt.Errorf("get identity: get credentials: %w", &smithy.OperationError{
				ServiceID: "SSO", OperationName: "GetRoleCredentials",
				Err: &smithy.GenericAPIError{Code: "UnauthorizedException", Message: "Session token not found or invalid"},
			}),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var loggedIn atomic.Bool
			var logins, loads atomic.Int32
			fakeEC2 := &fakeEC2{regions: func() (*ec2.DescribeRegionsOutput, error) {
				if !loggedIn.Load() {
					return nil, tt.expired
				}
				return &ec2.DescribeRegionsOutput{Regions: []ec2types.Region{{RegionName: str("mx-central-1")}}}, nil
			}}
			login := func(_ context.Context, profile string) error {
				if profile != "dev-sso" {
					t.Errorf("login profile = %q", profile)
				}
				logins.Add(1)
				loggedIn.Store(true)
				return nil
			}
			service := newTestService(clients{ec2: fakeEC2}, &loads, login)

			regions, err := service.Regions(context.Background(), "dev-sso")
			if err != nil {
				t.Fatal(err)
			}
			if len(regions) != 1 || regions[0] != "mx-central-1" {
				t.Fatalf("Regions() = %v", regions)
			}
			if got := logins.Load(); got != 1 {
				t.Errorf("logins = %d, want 1", got)
			}
			// One load before the login and one after forgetting the config.
			if got := loads.Load(); got != 2 {
				t.Errorf("config loads = %d, want 2 (memoized config must be dropped)", got)
			}
		})
	}
}

func TestService_ExpiredSSOWithFailedLoginRetriesOnlyOnce(t *testing.T) {
	t.Parallel()
	var calls, logins atomic.Int32
	fakeEC2 := &fakeEC2{regions: func() (*ec2.DescribeRegionsOutput, error) {
		calls.Add(1)
		return nil, &ssocreds.InvalidTokenError{}
	}}
	login := func(context.Context, string) error { logins.Add(1); return nil }
	service := newTestService(clients{ec2: fakeEC2}, nil, login)

	if _, err := service.Regions(context.Background(), "dev-sso"); err == nil {
		t.Fatal("Regions() error = nil, want the still-expired session error")
	}
	if calls.Load() != 2 || logins.Load() != 1 {
		t.Fatalf("calls = %d, logins = %d, want 2 and 1", calls.Load(), logins.Load())
	}
}

func TestService_NonSSOErrorDoesNotRequestLogin(t *testing.T) {
	t.Parallel()
	var logins atomic.Int32
	fakeEC2 := &fakeEC2{regions: func() (*ec2.DescribeRegionsOutput, error) {
		return nil, accessDenied("EC2", "DescribeRegions")
	}}
	login := func(context.Context, string) error { logins.Add(1); return nil }
	service := newTestService(clients{ec2: fakeEC2}, nil, login)

	_, err := service.Regions(context.Background(), "dev")
	if err == nil || !strings.Contains(err.Error(), "listing regions") {
		t.Fatalf("Regions() error = %v, want the original error", err)
	}
	if logins.Load() != 0 {
		t.Fatalf("logins = %d, want 0", logins.Load())
	}
}

func TestService_DiscoveryLogsInOnceForAllServices(t *testing.T) {
	t.Parallel()
	var logins atomic.Int32
	service := newTestService(discoveryFixture(), nil, func(context.Context, string) error {
		logins.Add(1)
		return nil
	})
	// The credential check fails once with an expired token.
	var failed atomic.Bool
	service.configs = &configCache{load: func(context.Context, string, string) (awssdkConfig, error) {
		if failed.CompareAndSwap(false, true) {
			return awssdkConfig{}, &ssocreds.InvalidTokenError{}
		}
		return awssdkConfig{Region: "us-east-1"}, nil
	}}

	result := service.DiscoverRemoteResources(context.Background(), "dev-sso", "us-east-1", "vpc-1")
	if len(result.Warnings) != 0 || len(result.Hosts) != 9 {
		t.Fatalf("result = %+v, want 9 hosts and no warnings", result)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins = %d, want 1", logins.Load())
	}
}

func TestIsSSOExpired(t *testing.T) {
	t.Parallel()
	mqUnauthorized := &smithy.OperationError{
		ServiceID: "mq", OperationName: "ListBrokers",
		Err: &smithy.GenericAPIError{Code: "UnauthorizedException", Message: "not authorized"},
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "invalid token", err: fmt.Errorf("wrapped: %w", &ssocreds.InvalidTokenError{}), want: true},
		{name: "oidc invalid grant", err: &smithy.OperationError{ServiceID: "SSO OIDC", OperationName: "CreateToken",
			Err: &smithy.GenericAPIError{Code: "InvalidGrantException"}}, want: true},
		{name: "token provider message", err: errors.New("refresh cached SSO token failed, unable to refresh SSO token, cached SSO token is expired"), want: true},
		{name: "mq unauthorized is a permission error", err: mqUnauthorized, want: false},
		{name: "access denied", err: accessDenied("RDS", "DescribeDBInstances"), want: false},
		{name: "no credentials", err: errors.New("failed to refresh cached credentials, no EC2 IMDS role found"), want: false},
	}
	for _, tt := range tests {
		if got := isSSOExpired(tt.err); got != tt.want {
			t.Errorf("%s: isSSOExpired() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestService_ProfilesFallsBackToCredentialsFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	credentials := filepath.Join(dir, "credentials")
	contents := []byte("[default]\naws_access_key_id = x\n\n[ci]\naws_access_key_id = y\n[default]\n")
	if err := os.WriteFile(credentials, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &Service{configPath: filepath.Join(dir, "missing-config"), credentialsPath: credentials}

	profiles, err := service.Profiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 || profiles[0].Name != "default" || profiles[1].Name != "ci" {
		t.Fatalf("Profiles() = %#v, want default and ci", profiles)
	}
}
