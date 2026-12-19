// Package aws contains AWS inventory and discovery concerns. It deliberately
// knows nothing about Bubble Tea or how SSM child processes are presented.
package aws

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"golang.org/x/sync/errgroup"
)

// fallbackRegion is used for account-wide calls when a profile has no region.
const fallbackRegion = "us-east-1"

type Profile struct {
	Name   string `json:"name"`
	Region string `json:"region,omitempty"`
}

type Inventory interface {
	Profiles(context.Context) ([]Profile, error)
	Regions(context.Context, string) ([]string, error)
	Instances(context.Context, string, string) ([]Instance, error)
	DiscoverRemoteResources(context.Context, string, string, string) DiscoveryResult
}

// LoginFunc runs an interactive SSO login for a profile (aws sso login).
type LoginFunc func(ctx context.Context, profile string) error

// Service implements Inventory with aws-sdk-go-v2. Sessions are not its
// concern: they still go through the AWS CLI and the Session Manager plugin.
type Service struct {
	configPath      string
	credentialsPath string
	login           LoginFunc
	configs         *configCache
	newClients      func(awssdk.Config) clients
	logins          ssoLogins
}

func NewService(configPath string, login LoginFunc) *Service {
	return &Service{
		configPath:      configPath,
		credentialsPath: config.DefaultSharedCredentialsFilename(),
		login:           login,
		configs:         &configCache{load: loadSDKConfig},
		newClients:      newSDKClients,
	}
}

func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".aws", "config")
}

func (s *Service) Profiles(context.Context) ([]Profile, error) {
	profiles, err := ParseProfiles(s.configPath)
	if err == nil && len(profiles) > 0 {
		return profiles, nil
	}

	// Credentials-only setups have no ~/.aws/config profiles; their section
	// names in the shared credentials file are the profile names.
	names, credErr := ParseCredentialsProfiles(s.credentialsPath)
	if credErr == nil && len(names) == 0 {
		credErr = errors.New("no AWS profiles were found")
	}
	if credErr != nil {
		if err != nil {
			return nil, errors.Join(err, credErr)
		}
		return nil, credErr
	}
	profiles = make([]Profile, 0, len(names))
	for _, name := range names {
		profiles = append(profiles, Profile{Name: name})
	}
	return profiles, nil
}

// clientsFor returns SDK clients for a profile and region. An empty region
// uses the profile's own region.
func (s *Service) clientsFor(ctx context.Context, profile, region string) (clients, awssdk.Config, error) {
	cfg, err := s.configs.get(ctx, profile, region)
	if err != nil {
		return clients{}, awssdk.Config{}, fmt.Errorf("loading AWS configuration for profile %q: %w", profile, err)
	}
	return s.newClients(cfg), cfg, nil
}

func (s *Service) Regions(ctx context.Context, profile string) ([]string, error) {
	var regions []string
	err := s.withSSORetry(ctx, profile, func() error {
		cfg, err := s.configs.get(ctx, profile, "")
		if err != nil {
			return fmt.Errorf("loading AWS configuration for profile %q: %w", profile, err)
		}
		api := s.newClients(cfg)
		if cfg.Region == "" {
			// DescribeRegions is account-wide; any enabled region can answer.
			if api, _, err = s.clientsFor(ctx, profile, fallbackRegion); err != nil {
				return err
			}
		}
		output, err := api.ec2.DescribeRegions(ctx, &ec2.DescribeRegionsInput{AllRegions: awssdk.Bool(true)})
		if err != nil {
			return fmt.Errorf("listing regions for profile %q: %w", profile, err)
		}
		regions = make([]string, 0, len(output.Regions))
		for _, item := range output.Regions {
			if awssdk.ToString(item.OptInStatus) == "not-opted-in" {
				continue
			}
			regions = append(regions, awssdk.ToString(item.RegionName))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(regions)
	return regions, nil
}

func (s *Service) Instances(ctx context.Context, profile, region string) ([]Instance, error) {
	var instances []Instance
	err := s.withSSORetry(ctx, profile, func() error {
		api, _, err := s.clientsFor(ctx, profile, region)
		if err != nil {
			return err
		}
		var managed map[string]struct{}
		group, groupCtx := errgroup.WithContext(ctx)
		group.Go(func() error {
			var err error
			managed, err = managedInstanceIDs(groupCtx, api.ssm)
			if err != nil {
				return fmt.Errorf("listing online SSM instances in %s: %w", region, err)
			}
			return nil
		})
		group.Go(func() error {
			var err error
			instances, err = describeInstances(groupCtx, api.ec2)
			if err != nil {
				return fmt.Errorf("listing instances in %s: %w", region, err)
			}
			return nil
		})
		if err := group.Wait(); err != nil {
			return err
		}
		for index := range instances {
			if _, ok := managed[instances[index].ID]; ok {
				instances[index].SSMAvailable = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(instances, func(i, j int) bool {
		return instances[i].Name < instances[j].Name
	})
	return instances, nil
}

func describeInstances(ctx context.Context, api ec2API) ([]Instance, error) {
	instances := []Instance{}
	pages := ec2.NewDescribeInstancesPaginator(api, &ec2.DescribeInstancesInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, reservation := range page.Reservations {
			for _, item := range reservation.Instances {
				instance := Instance{
					ID:        awssdk.ToString(item.InstanceId),
					Name:      nameTag(item.Tags),
					PrivateIP: awssdk.ToString(item.PrivateIpAddress),
					Type:      string(item.InstanceType),
					VPCID:     awssdk.ToString(item.VpcId),
				}
				if item.State != nil {
					instance.State = string(item.State.Name)
				}
				instances = append(instances, instance)
			}
		}
	}
	return instances, nil
}

func nameTag(tags []ec2types.Tag) string {
	for _, tag := range tags {
		if awssdk.ToString(tag.Key) == "Name" {
			return awssdk.ToString(tag.Value)
		}
	}
	return ""
}

func managedInstanceIDs(ctx context.Context, api ssmAPI) (map[string]struct{}, error) {
	managed := map[string]struct{}{}
	pages := ssm.NewDescribeInstanceInformationPaginator(api, &ssm.DescribeInstanceInformationInput{
		Filters: []ssmtypes.InstanceInformationStringFilter{
			{Key: awssdk.String("PingStatus"), Values: []string{"Online"}},
		},
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, info := range page.InstanceInformationList {
			managed[awssdk.ToString(info.InstanceId)] = struct{}{}
		}
	}
	return managed, nil
}

// ParseCredentialsProfiles returns the section names of a shared credentials
// file, in file order and without duplicates.
func ParseCredentialsProfiles(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening AWS credentials %q: %w", path, err)
	}
	defer file.Close()
	names := []string{}
	seen := map[string]struct{}{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
			continue
		}
		name := strings.TrimSpace(line[1 : len(line)-1])
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading AWS credentials %q: %w", path, err)
	}
	return names, nil
}

func ParseProfiles(path string) ([]Profile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening AWS config %q: %w", path, err)
	}
	defer file.Close()

	profiles := []Profile{}
	index := map[string]int{}
	current := ""
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]"))
			current = ""
			switch {
			case section == "default":
				current = section
			case strings.HasPrefix(section, "profile "):
				current = strings.TrimSpace(strings.TrimPrefix(section, "profile "))
			}
			if current == "" {
				continue
			}
			if _, exists := index[current]; !exists {
				index[current] = len(profiles)
				profiles = append(profiles, Profile{Name: current})
			}
			continue
		}
		if current == "" {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if found && strings.EqualFold(strings.TrimSpace(key), "region") {
			profiles[index[current]].Region = strings.TrimSpace(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading AWS config %q: %w", path, err)
	}
	sort.SliceStable(profiles, func(i, j int) bool {
		if profiles[i].Name == profiles[j].Name {
			return false
		}
		if profiles[i].Name == "default" {
			return true
		}
		if profiles[j].Name == "default" {
			return false
		}
		return profiles[i].Name < profiles[j].Name
	})
	return profiles, nil
}
