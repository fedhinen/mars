package aws

import (
	"context"
	"errors"
	"sync/atomic"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/docdb"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	ectypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/aws/aws-sdk-go-v2/service/mq"
	mqtypes "github.com/aws/aws-sdk-go-v2/service/mq/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/smithy-go"
)

var str = awssdk.String

func i32(value int32) *int32 { return &value }

// newTestService wires a Service to fake clients; load counts config loads.
func newTestService(api clients, loads *atomic.Int32, login LoginFunc) *Service {
	return &Service{
		login: login,
		configs: &configCache{load: func(context.Context, string, string) (awssdk.Config, error) {
			if loads != nil {
				loads.Add(1)
			}
			return awssdk.Config{Region: "us-east-1"}, nil
		}},
		newClients: func(awssdk.Config) clients { return api },
	}
}

func accessDenied(service, operation string) error {
	return &smithy.OperationError{
		ServiceID: service, OperationName: operation,
		Err: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "User is not authorized"},
	}
}

// --- EC2 ---

type fakeEC2 struct {
	regions      func() (*ec2.DescribeRegionsOutput, error)
	pages        map[string]*ec2.DescribeInstancesOutput // keyed by NextToken ("" first)
	subnets      map[string]string
	subnetCalls  atomic.Int32
	instanceCall atomic.Int32
}

func (f *fakeEC2) DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	return f.regions()
}

func (f *fakeEC2) DescribeInstances(_ context.Context, input *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.instanceCall.Add(1)
	page, ok := f.pages[awssdk.ToString(input.NextToken)]
	if !ok {
		return nil, errors.New("unexpected DescribeInstances token")
	}
	return page, nil
}

func (f *fakeEC2) DescribeSubnets(_ context.Context, input *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	f.subnetCalls.Add(1)
	output := &ec2.DescribeSubnetsOutput{}
	for _, id := range input.SubnetIds {
		if vpc, ok := f.subnets[id]; ok {
			output.Subnets = append(output.Subnets, ec2types.Subnet{SubnetId: str(id), VpcId: str(vpc)})
		}
	}
	return output, nil
}

// --- SSM ---

type fakeSSM struct {
	pages   map[string]*ssm.DescribeInstanceInformationOutput
	filters [][]ssmtypes.InstanceInformationStringFilter
}

func (f *fakeSSM) DescribeInstanceInformation(_ context.Context, input *ssm.DescribeInstanceInformationInput, _ ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	f.filters = append(f.filters, input.Filters)
	page, ok := f.pages[awssdk.ToString(input.NextToken)]
	if !ok {
		return nil, errors.New("unexpected DescribeInstanceInformation token")
	}
	return page, nil
}

// --- RDS ---

type fakeRDS struct {
	instances []rdstypes.DBInstance
	clusters  []rdstypes.DBCluster
	groups    []rdstypes.DBSubnetGroup
	err       error
}

func (f *fakeRDS) DescribeDBInstances(context.Context, *rds.DescribeDBInstancesInput, ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &rds.DescribeDBInstancesOutput{DBInstances: f.instances}, nil
}

func (f *fakeRDS) DescribeDBClusters(context.Context, *rds.DescribeDBClustersInput, ...func(*rds.Options)) (*rds.DescribeDBClustersOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &rds.DescribeDBClustersOutput{DBClusters: f.clusters}, nil
}

func (f *fakeRDS) DescribeDBSubnetGroups(context.Context, *rds.DescribeDBSubnetGroupsInput, ...func(*rds.Options)) (*rds.DescribeDBSubnetGroupsOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &rds.DescribeDBSubnetGroupsOutput{DBSubnetGroups: f.groups}, nil
}

// --- DocumentDB ---

type fakeDocDB struct {
	instances []docdbtypes.DBInstance
	clusters  []docdbtypes.DBCluster
	groups    []docdbtypes.DBSubnetGroup
}

func (f *fakeDocDB) DescribeDBInstances(context.Context, *docdb.DescribeDBInstancesInput, ...func(*docdb.Options)) (*docdb.DescribeDBInstancesOutput, error) {
	return &docdb.DescribeDBInstancesOutput{DBInstances: f.instances}, nil
}

func (f *fakeDocDB) DescribeDBClusters(context.Context, *docdb.DescribeDBClustersInput, ...func(*docdb.Options)) (*docdb.DescribeDBClustersOutput, error) {
	return &docdb.DescribeDBClustersOutput{DBClusters: f.clusters}, nil
}

func (f *fakeDocDB) DescribeDBSubnetGroups(context.Context, *docdb.DescribeDBSubnetGroupsInput, ...func(*docdb.Options)) (*docdb.DescribeDBSubnetGroupsOutput, error) {
	return &docdb.DescribeDBSubnetGroupsOutput{DBSubnetGroups: f.groups}, nil
}

// --- ElastiCache ---

type fakeElastiCache struct {
	clusters []ectypes.CacheCluster
	groups   []ectypes.CacheSubnetGroup
	showNode *bool
}

func (f *fakeElastiCache) DescribeCacheClusters(_ context.Context, input *elasticache.DescribeCacheClustersInput, _ ...func(*elasticache.Options)) (*elasticache.DescribeCacheClustersOutput, error) {
	f.showNode = input.ShowCacheNodeInfo
	return &elasticache.DescribeCacheClustersOutput{CacheClusters: f.clusters}, nil
}

func (f *fakeElastiCache) DescribeCacheSubnetGroups(context.Context, *elasticache.DescribeCacheSubnetGroupsInput, ...func(*elasticache.Options)) (*elasticache.DescribeCacheSubnetGroupsOutput, error) {
	return &elasticache.DescribeCacheSubnetGroupsOutput{CacheSubnetGroups: f.groups}, nil
}

// --- Amazon MQ ---

type fakeMQ struct {
	brokers []mqtypes.BrokerSummary
	details map[string]*mq.DescribeBrokerOutput
	err     error
}

func (f *fakeMQ) ListBrokers(context.Context, *mq.ListBrokersInput, ...func(*mq.Options)) (*mq.ListBrokersOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &mq.ListBrokersOutput{BrokerSummaries: f.brokers}, nil
}

func (f *fakeMQ) DescribeBroker(_ context.Context, input *mq.DescribeBrokerInput, _ ...func(*mq.Options)) (*mq.DescribeBrokerOutput, error) {
	detail, ok := f.details[awssdk.ToString(input.BrokerId)]
	if !ok {
		return nil, errors.New("unknown broker")
	}
	return detail, nil
}

type awssdkConfig = awssdk.Config
