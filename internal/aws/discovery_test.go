package aws

import (
	"context"
	"strings"
	"testing"

	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
	ectypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/aws/aws-sdk-go-v2/service/mq"
	mqtypes "github.com/aws/aws-sdk-go-v2/service/mq/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
)

// discoveryFixture mirrors the scenario of the former awscli
// TestClient_DiscoverRemoteHosts script.
func discoveryFixture() clients {
	return clients{
		ec2: &fakeEC2{subnets: map[string]string{"subnet-1": "vpc-1"}},
		rds: &fakeRDS{
			instances: []rdstypes.DBInstance{
				{DBInstanceIdentifier: str("orders"), Engine: str("postgres"),
					Endpoint:      &rdstypes.Endpoint{Address: str("orders.internal"), Port: i32(5432)},
					DBSubnetGroup: &rdstypes.DBSubnetGroup{VpcId: str("vpc-1")}},
				{DBInstanceIdentifier: str("other"), Engine: str("mysql"),
					Endpoint:      &rdstypes.Endpoint{Address: str("other.internal"), Port: i32(3306)},
					DBSubnetGroup: &rdstypes.DBSubnetGroup{VpcId: str("vpc-2")}},
				// Still creating: no endpoint yet.
				{DBInstanceIdentifier: str("pending"), Engine: str("postgres"),
					DBSubnetGroup: &rdstypes.DBSubnetGroup{VpcId: str("vpc-1")}},
			},
			groups: []rdstypes.DBSubnetGroup{{DBSubnetGroupName: str("rds-vpc-1"), VpcId: str("vpc-1")}},
			clusters: []rdstypes.DBCluster{
				{DBClusterIdentifier: str("orders-cluster"), Engine: str("aurora-postgresql"),
					Endpoint: str("orders-w.internal"), ReaderEndpoint: str("orders-r.internal"),
					Port: i32(5432), DBSubnetGroup: str("rds-vpc-1")},
			},
		},
		docdb: &fakeDocDB{
			instances: []docdbtypes.DBInstance{
				{DBInstanceIdentifier: str("documents"), Engine: str("docdb"),
					Endpoint:      &docdbtypes.Endpoint{Address: str("documents.internal"), Port: i32(27017)},
					DBSubnetGroup: &docdbtypes.DBSubnetGroup{VpcId: str("vpc-1")}},
				{DBInstanceIdentifier: str("wrong-aurora"), Engine: str("aurora-postgresql"),
					Endpoint:      &docdbtypes.Endpoint{Address: str("wrong.internal"), Port: i32(5432)},
					DBSubnetGroup: &docdbtypes.DBSubnetGroup{VpcId: str("vpc-1")}},
			},
			groups: []docdbtypes.DBSubnetGroup{{DBSubnetGroupName: str("docdb-vpc-1"), VpcId: str("vpc-1")}},
			clusters: []docdbtypes.DBCluster{
				{DBClusterIdentifier: str("documents-cluster"), Engine: str("docdb"),
					Endpoint: str("documents-w.internal"), ReaderEndpoint: str("documents-r.internal"),
					Port: i32(27017), DBSubnetGroup: str("docdb-vpc-1")},
				{DBClusterIdentifier: str("wrong-cluster"), Engine: str("aurora-postgresql"),
					Endpoint: str("wrong-w.internal"), ReaderEndpoint: str("wrong-r.internal"),
					Port: i32(5432), DBSubnetGroup: str("docdb-vpc-1")},
			},
		},
		elasticache: &fakeElastiCache{
			groups: []ectypes.CacheSubnetGroup{{CacheSubnetGroupName: str("cache-vpc-1"), VpcId: str("vpc-1")}},
			clusters: []ectypes.CacheCluster{
				{CacheClusterId: str("redis-main"), Engine: str("redis"), CacheSubnetGroupName: str("cache-vpc-1"),
					CacheNodes: []ectypes.CacheNode{{Endpoint: &ectypes.Endpoint{Address: str("redis.internal"), Port: i32(6379)}}}},
			},
		},
		mq: &fakeMQ{
			brokers: []mqtypes.BrokerSummary{{BrokerId: str("broker-1"), BrokerName: str("events"), EngineType: mqtypes.EngineTypeRabbitmq}},
			details: map[string]*mq.DescribeBrokerOutput{
				"broker-1": {
					BrokerInstances: []mqtypes.BrokerInstance{{
						ConsoleURL: str("https://events.mq.internal"),
						Endpoints:  []string{"amqps://events.mq.internal:5671"},
					}},
					SubnetIds: []string{"subnet-1"},
				},
			},
		},
	}
}

func TestService_DiscoverRemoteResources(t *testing.T) {
	t.Parallel()
	api := discoveryFixture()
	service := newTestService(api, nil, nil)

	result := service.DiscoverRemoteResources(context.Background(), "dev", "us-east-1", "vpc-1")
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", result.Warnings)
	}
	if len(result.Hosts) != 9 {
		t.Fatalf("hosts = %#v, want 9", result.Hosts)
	}
	if got := api.elasticache.(*fakeElastiCache).showNode; got == nil || !*got {
		t.Error("DescribeCacheClusters did not request ShowCacheNodeInfo")
	}
	foundServices := map[string]bool{}
	foundNames := map[string]bool{}
	ports := map[string]int{}
	for _, host := range result.Hosts {
		foundServices[host.Service] = true
		foundNames[host.Name] = true
		ports[host.Service] = host.Port
		if host.VPCID != "vpc-1" {
			t.Errorf("host %q VPC = %q, want vpc-1", host.Name, host.VPCID)
		}
		isDocumentDB := host.Service == "DocumentDB" || host.Service == "DocumentDB cluster"
		if isDocumentDB && host.Engine != "docdb" {
			t.Errorf("DocumentDB host %q has engine %q, want docdb", host.Name, host.Engine)
		}
	}
	for _, name := range []string{"orders-cluster (W)", "orders-cluster (R1)", "documents-cluster (W)", "redis-main"} {
		if !foundNames[name] {
			t.Errorf("missing host %q", name)
		}
	}
	for _, service := range []string{"RDS instance", "Aurora cluster", "DocumentDB", "ElastiCache", "Amazon MQ", "Amazon MQ console"} {
		if !foundServices[service] {
			t.Errorf("missing service %q", service)
		}
	}
	if ports["Amazon MQ console"] != 15671 {
		t.Errorf("RabbitMQ console port = %d, want 15671", ports["Amazon MQ console"])
	}
	if ports["Amazon MQ"] != 5671 {
		t.Errorf("RabbitMQ AMQPS port = %d, want 5671", ports["Amazon MQ"])
	}
	for index := 1; index < len(result.Hosts); index++ {
		previous, current := result.Hosts[index-1], result.Hosts[index]
		if previous.Service > current.Service || (previous.Service == current.Service && previous.Name > current.Name) {
			t.Fatalf("hosts not sorted by service and name: %v before %v", previous, current)
		}
	}
}

func TestService_DiscoverRemoteResourcesAccessDeniedIsOneWarning(t *testing.T) {
	t.Parallel()
	api := discoveryFixture()
	api.rds = &fakeRDS{err: accessDenied("RDS", "DescribeDBInstances")}
	service := newTestService(api, nil, nil)

	result := service.DiscoverRemoteResources(context.Background(), "dev", "us-east-1", "vpc-1")
	if len(result.Warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", result.Warnings)
	}
	if want := "RDS/Aurora: access denied (rds:DescribeDBInstances)"; result.Warnings[0] != want {
		t.Errorf("warning = %q, want %q", result.Warnings[0], want)
	}
	// RDS contributed 3 hosts in the full fixture; the other services remain.
	if len(result.Hosts) != 6 {
		t.Fatalf("hosts = %#v, want 6 from the other services", result.Hosts)
	}
	for _, host := range result.Hosts {
		if strings.HasPrefix(host.Service, "RDS") || strings.HasPrefix(host.Service, "Aurora") {
			t.Errorf("unexpected RDS host %q after access denied", host.Name)
		}
	}
}

func TestService_DiscoverRemoteResourcesWarningOrderIsStable(t *testing.T) {
	t.Parallel()
	api := discoveryFixture()
	api.rds = &fakeRDS{err: accessDenied("RDS", "DescribeDBInstances")}
	api.mq = &fakeMQ{err: accessDenied("mq", "ListBrokers")}
	service := newTestService(api, nil, nil)

	for range 20 {
		result := service.DiscoverRemoteResources(context.Background(), "dev", "us-east-1", "")
		if len(result.Warnings) != 2 ||
			!strings.HasPrefix(result.Warnings[0], "RDS/Aurora:") ||
			result.Warnings[1] != "Amazon MQ: access denied (mq:ListBrokers)" {
			t.Fatalf("warnings = %v, want RDS then Amazon MQ", result.Warnings)
		}
	}
}

func TestService_DiscoverRemoteResourcesFiltersBrokersOutsideVPC(t *testing.T) {
	t.Parallel()
	api := discoveryFixture()
	api.ec2 = &fakeEC2{subnets: map[string]string{"subnet-1": "vpc-9"}}
	service := newTestService(api, nil, nil)

	result := service.DiscoverRemoteResources(context.Background(), "dev", "us-east-1", "vpc-1")
	for _, host := range result.Hosts {
		if strings.HasPrefix(host.Service, "Amazon MQ") {
			t.Fatalf("broker in another VPC was returned: %#v", host)
		}
	}
}

func TestParseRemoteEndpoint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		endpoint string
		host     string
		port     int
		ok       bool
	}{
		{endpoint: "amqps://b.mq.internal:5671", host: "b.mq.internal", port: 5671, ok: true},
		{endpoint: "https://console.internal", host: "console.internal", port: 443, ok: true},
		{endpoint: "stomp+ssl://b.mq.internal", ok: false},
		{endpoint: "", ok: false},
	}
	for _, tt := range tests {
		got, ok := parseRemoteEndpoint(tt.endpoint)
		if ok != tt.ok || got.Host != tt.host || got.Port != tt.port {
			t.Errorf("parseRemoteEndpoint(%q) = %#v, %v", tt.endpoint, got, ok)
		}
	}
}
