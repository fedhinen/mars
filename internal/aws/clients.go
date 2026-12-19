package aws

import (
	"context"
	"sync"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/docdb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/mq"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// Minimal per-service interfaces: only the operations this package calls, so
// tests can substitute fakes. Each one satisfies the SDK paginator interfaces.

type ec2API interface {
	DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error)
	DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error)
	DescribeSubnets(context.Context, *ec2.DescribeSubnetsInput, ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error)
}

type ssmAPI interface {
	DescribeInstanceInformation(context.Context, *ssm.DescribeInstanceInformationInput, ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error)
}

type rdsAPI interface {
	DescribeDBInstances(context.Context, *rds.DescribeDBInstancesInput, ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error)
	DescribeDBClusters(context.Context, *rds.DescribeDBClustersInput, ...func(*rds.Options)) (*rds.DescribeDBClustersOutput, error)
	DescribeDBSubnetGroups(context.Context, *rds.DescribeDBSubnetGroupsInput, ...func(*rds.Options)) (*rds.DescribeDBSubnetGroupsOutput, error)
}

type docdbAPI interface {
	DescribeDBInstances(context.Context, *docdb.DescribeDBInstancesInput, ...func(*docdb.Options)) (*docdb.DescribeDBInstancesOutput, error)
	DescribeDBClusters(context.Context, *docdb.DescribeDBClustersInput, ...func(*docdb.Options)) (*docdb.DescribeDBClustersOutput, error)
	DescribeDBSubnetGroups(context.Context, *docdb.DescribeDBSubnetGroupsInput, ...func(*docdb.Options)) (*docdb.DescribeDBSubnetGroupsOutput, error)
}

type elasticacheAPI interface {
	DescribeCacheClusters(context.Context, *elasticache.DescribeCacheClustersInput, ...func(*elasticache.Options)) (*elasticache.DescribeCacheClustersOutput, error)
	DescribeCacheSubnetGroups(context.Context, *elasticache.DescribeCacheSubnetGroupsInput, ...func(*elasticache.Options)) (*elasticache.DescribeCacheSubnetGroupsOutput, error)
}

type mqAPI interface {
	ListBrokers(context.Context, *mq.ListBrokersInput, ...func(*mq.Options)) (*mq.ListBrokersOutput, error)
	DescribeBroker(context.Context, *mq.DescribeBrokerInput, ...func(*mq.Options)) (*mq.DescribeBrokerOutput, error)
}

type clients struct {
	ec2         ec2API
	ssm         ssmAPI
	rds         rdsAPI
	docdb       docdbAPI
	elasticache elasticacheAPI
	mq          mqAPI
}

func newSDKClients(cfg awssdk.Config) clients {
	return clients{
		ec2:         ec2.NewFromConfig(cfg),
		ssm:         ssm.NewFromConfig(cfg),
		rds:         rds.NewFromConfig(cfg),
		docdb:       docdb.NewFromConfig(cfg),
		elasticache: elasticache.NewFromConfig(cfg),
		mq:          mq.NewFromConfig(cfg),
	}
}

func loadSDKConfig(ctx context.Context, profile, region string) (awssdk.Config, error) {
	options := []func(*config.LoadOptions) error{}
	if profile != "" {
		options = append(options, config.WithSharedConfigProfile(profile))
	}
	if region != "" {
		options = append(options, config.WithRegion(region))
	}
	return config.LoadDefaultConfig(ctx, options...)
}

type configKey struct{ profile, region string }

// configCache memoizes loaded SDK configurations per (profile, region) so the
// credential cache inside each config is reused across calls.
type configCache struct {
	load    func(context.Context, string, string) (awssdk.Config, error)
	entries sync.Map // configKey -> awssdk.Config
}

func (c *configCache) get(ctx context.Context, profile, region string) (awssdk.Config, error) {
	key := configKey{profile: profile, region: region}
	if cached, ok := c.entries.Load(key); ok {
		return cached.(awssdk.Config), nil
	}
	cfg, err := c.load(ctx, profile, region)
	if err != nil {
		return awssdk.Config{}, err
	}
	actual, _ := c.entries.LoadOrStore(key, cfg)
	return actual.(awssdk.Config), nil
}

// forget drops every memoized config of a profile, so the next call re-reads
// the refreshed SSO token from disk.
func (c *configCache) forget(profile string) {
	c.entries.Range(func(key, _ any) bool {
		if key.(configKey).profile == profile {
			c.entries.Delete(key)
		}
		return true
	})
}
