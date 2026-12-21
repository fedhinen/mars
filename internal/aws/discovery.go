package aws

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/docdb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/mq"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/smithy-go"
	"golang.org/x/sync/errgroup"
)

// mqDescribeLimit bounds concurrent DescribeBroker calls.
const mqDescribeLimit = 4

type discoverer struct {
	name string
	fn   func(context.Context, clients, string) ([]RemoteResource, error)
}

var discoverers = []discoverer{
	{name: "RDS/Aurora", fn: discoverRDS},
	{name: "DocumentDB", fn: discoverDocumentDB},
	{name: "ElastiCache", fn: discoverElastiCache},
	{name: "Amazon MQ", fn: discoverMQ},
}

// DiscoverRemoteResources queries every supported service in parallel. A
// failing service becomes a warning; the others still contribute hosts.
func (s *Service) DiscoverRemoteResources(
	ctx context.Context,
	profile string,
	region string,
	vpcID string,
) DiscoveryResult {
	result := DiscoveryResult{Hosts: []RemoteResource{}, Warnings: []string{}}

	// Resolve credentials once up front, so an expired SSO session triggers a
	// single login instead of one per service.
	var api clients
	err := s.withSSORetry(ctx, profile, func() error {
		var cfg awssdk.Config
		var err error
		api, cfg, err = s.clientsFor(ctx, profile, region)
		if err != nil {
			return err
		}
		if cfg.Credentials == nil {
			return nil
		}
		if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
			return fmt.Errorf("resolving credentials for profile %q: %w", profile, err)
		}
		return nil
	})
	if err != nil {
		result.Warnings = append(result.Warnings, err.Error())
		return result
	}

	hosts := make([][]RemoteResource, len(discoverers))
	failures := make([]error, len(discoverers))
	var wait sync.WaitGroup
	for index, source := range discoverers {
		wait.Go(func() {
			hosts[index], failures[index] = source.fn(ctx, api, vpcID)
		})
	}
	wait.Wait()

	for index, source := range discoverers {
		if failures[index] != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s: %s", source.name, describeAPIError(failures[index])))
			continue
		}
		result.Hosts = append(result.Hosts, hosts[index]...)
	}
	sort.SliceStable(result.Hosts, func(i, j int) bool {
		if result.Hosts[i].Service == result.Hosts[j].Service {
			return result.Hosts[i].Name < result.Hosts[j].Name
		}
		return result.Hosts[i].Service < result.Hosts[j].Service
	})
	return result
}

// describeAPIError shortens permission failures to the denied IAM action and
// other API failures to the operation and service message.
func describeAPIError(err error) string {
	opErr, isOperation := errors.AsType[*smithy.OperationError](err)
	apiErr, isAPI := errors.AsType[smithy.APIError](err)
	if !isAPI {
		return err.Error()
	}
	action := ""
	if isOperation {
		action = strings.ToLower(opErr.Service()) + ":" + opErr.Operation()
	}
	code := apiErr.ErrorCode()
	if strings.HasPrefix(code, "AccessDenied") || code == "UnauthorizedOperation" {
		if action == "" {
			return "access denied"
		}
		return "access denied (" + action + ")"
	}
	message := apiErr.ErrorMessage()
	if message == "" {
		message = code
	}
	if action == "" {
		return message
	}
	return action + ": " + message
}

func discoverRDS(ctx context.Context, api clients, vpcID string) ([]RemoteResource, error) {
	var instances, clusters []RemoteResource
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		var err error
		instances, err = rdsInstances(groupCtx, api.rds, vpcID)
		return err
	})
	group.Go(func() error {
		var err error
		clusters, err = rdsClusters(groupCtx, api.rds, vpcID)
		return err
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}
	for index := range instances {
		instances[index].Service = databaseServiceLabel(instances[index].Engine, false)
	}
	for index := range clusters {
		clusters[index].Service = databaseServiceLabel(clusters[index].Engine, true)
	}
	return append(instances, clusters...), nil
}

func rdsInstances(ctx context.Context, api rdsAPI, vpcID string) ([]RemoteResource, error) {
	hosts := []RemoteResource{}
	pages := rds.NewDescribeDBInstancesPaginator(api, &rds.DescribeDBInstancesInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.DBInstances {
			var host string
			var port int
			if item.Endpoint != nil {
				host = awssdk.ToString(item.Endpoint.Address)
				port = int(awssdk.ToInt32(item.Endpoint.Port))
			}
			hostVPC := ""
			if item.DBSubnetGroup != nil {
				hostVPC = awssdk.ToString(item.DBSubnetGroup.VpcId)
			}
			if resource, ok := databaseInstance(awssdk.ToString(item.DBInstanceIdentifier), "RDS",
				awssdk.ToString(item.Engine), host, port, hostVPC, vpcID); ok {
				hosts = append(hosts, resource)
			}
		}
	}
	return hosts, nil
}

func rdsClusters(ctx context.Context, api rdsAPI, vpcID string) ([]RemoteResource, error) {
	subnetVPCs := map[string]string{}
	groups := rds.NewDescribeDBSubnetGroupsPaginator(api, &rds.DescribeDBSubnetGroupsInput{})
	for groups.HasMorePages() {
		page, err := groups.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, group := range page.DBSubnetGroups {
			subnetVPCs[awssdk.ToString(group.DBSubnetGroupName)] = awssdk.ToString(group.VpcId)
		}
	}
	hosts := []RemoteResource{}
	pages := rds.NewDescribeDBClustersPaginator(api, &rds.DescribeDBClustersInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.DBClusters {
			hosts = append(hosts, clusterEndpoints(
				awssdk.ToString(item.DBClusterIdentifier), "RDS/Aurora", awssdk.ToString(item.Engine),
				awssdk.ToString(item.Endpoint), awssdk.ToString(item.ReaderEndpoint),
				int(awssdk.ToInt32(item.Port)), subnetVPCs[awssdk.ToString(item.DBSubnetGroup)], vpcID,
			)...)
		}
	}
	return hosts, nil
}

func discoverDocumentDB(ctx context.Context, api clients, vpcID string) ([]RemoteResource, error) {
	var instances, clusters []RemoteResource
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		var err error
		instances, err = docdbInstances(groupCtx, api.docdb, vpcID)
		return err
	})
	group.Go(func() error {
		var err error
		clusters, err = docdbClusters(groupCtx, api.docdb, vpcID)
		return err
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}
	// The DocumentDB API shares its backend with RDS and also lists RDS
	// engines; keep only DocumentDB resources.
	instances = filterHostsByEngine(instances, "docdb")
	clusters = filterHostsByEngine(clusters, "docdb")
	return append(instances, clusters...), nil
}

func docdbInstances(ctx context.Context, api docdbAPI, vpcID string) ([]RemoteResource, error) {
	hosts := []RemoteResource{}
	pages := docdb.NewDescribeDBInstancesPaginator(api, &docdb.DescribeDBInstancesInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.DBInstances {
			var host string
			var port int
			if item.Endpoint != nil {
				host = awssdk.ToString(item.Endpoint.Address)
				port = int(awssdk.ToInt32(item.Endpoint.Port))
			}
			hostVPC := ""
			if item.DBSubnetGroup != nil {
				hostVPC = awssdk.ToString(item.DBSubnetGroup.VpcId)
			}
			if resource, ok := databaseInstance(awssdk.ToString(item.DBInstanceIdentifier), "DocumentDB",
				awssdk.ToString(item.Engine), host, port, hostVPC, vpcID); ok {
				hosts = append(hosts, resource)
			}
		}
	}
	return hosts, nil
}

func docdbClusters(ctx context.Context, api docdbAPI, vpcID string) ([]RemoteResource, error) {
	subnetVPCs := map[string]string{}
	groups := docdb.NewDescribeDBSubnetGroupsPaginator(api, &docdb.DescribeDBSubnetGroupsInput{})
	for groups.HasMorePages() {
		page, err := groups.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, group := range page.DBSubnetGroups {
			subnetVPCs[awssdk.ToString(group.DBSubnetGroupName)] = awssdk.ToString(group.VpcId)
		}
	}
	hosts := []RemoteResource{}
	pages := docdb.NewDescribeDBClustersPaginator(api, &docdb.DescribeDBClustersInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.DBClusters {
			hosts = append(hosts, clusterEndpoints(
				awssdk.ToString(item.DBClusterIdentifier), "DocumentDB cluster", awssdk.ToString(item.Engine),
				awssdk.ToString(item.Endpoint), awssdk.ToString(item.ReaderEndpoint),
				int(awssdk.ToInt32(item.Port)), subnetVPCs[awssdk.ToString(item.DBSubnetGroup)], vpcID,
			)...)
		}
	}
	return hosts, nil
}

// databaseInstance builds a DB instance resource, skipping ones without an
// endpoint yet (creating) and ones outside the requested VPC.
func databaseInstance(name, label, engine, host string, port int, hostVPC, vpcID string) (RemoteResource, bool) {
	if host == "" || port == 0 {
		return RemoteResource{}, false
	}
	if vpcID != "" && hostVPC != vpcID {
		return RemoteResource{}, false
	}
	return RemoteResource{Name: name, Service: label, Engine: engine, Host: host, Port: port, VPCID: hostVPC}, true
}

// clusterEndpoints returns the writer (W) and reader (R1) endpoints of a
// cluster inside the requested VPC.
func clusterEndpoints(name, label, engine, writer, reader string, port int, hostVPC, vpcID string) []RemoteResource {
	if port == 0 {
		return nil
	}
	if vpcID != "" && hostVPC != vpcID {
		return nil
	}
	hosts := []RemoteResource{}
	endpoints := []struct{ suffix, host string }{{" (W)", writer}, {" (R1)", reader}}
	for _, endpoint := range endpoints {
		if endpoint.host == "" {
			continue
		}
		hosts = append(hosts, RemoteResource{
			Name: name + endpoint.suffix, Service: label, Engine: engine,
			Host: endpoint.host, Port: port, VPCID: hostVPC,
		})
	}
	return hosts
}

func discoverElastiCache(ctx context.Context, api clients, vpcID string) ([]RemoteResource, error) {
	subnetVPCs := map[string]string{}
	groups := elasticache.NewDescribeCacheSubnetGroupsPaginator(api.elasticache, &elasticache.DescribeCacheSubnetGroupsInput{})
	for groups.HasMorePages() {
		page, err := groups.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, group := range page.CacheSubnetGroups {
			subnetVPCs[awssdk.ToString(group.CacheSubnetGroupName)] = awssdk.ToString(group.VpcId)
		}
	}
	hosts := []RemoteResource{}
	pages := elasticache.NewDescribeCacheClustersPaginator(api.elasticache, &elasticache.DescribeCacheClustersInput{
		ShowCacheNodeInfo: awssdk.Bool(true),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.CacheClusters {
			hostVPC := subnetVPCs[awssdk.ToString(item.CacheSubnetGroupName)]
			if vpcID != "" && hostVPC != vpcID {
				continue
			}
			var host string
			var port int
			if item.ConfigurationEndpoint != nil {
				host = awssdk.ToString(item.ConfigurationEndpoint.Address)
				port = int(awssdk.ToInt32(item.ConfigurationEndpoint.Port))
			}
			if host == "" && len(item.CacheNodes) > 0 && item.CacheNodes[0].Endpoint != nil {
				host = awssdk.ToString(item.CacheNodes[0].Endpoint.Address)
				port = int(awssdk.ToInt32(item.CacheNodes[0].Endpoint.Port))
			}
			if host == "" || port == 0 {
				continue
			}
			hosts = append(hosts, RemoteResource{
				Name: awssdk.ToString(item.CacheClusterId), Service: "ElastiCache",
				Engine: awssdk.ToString(item.Engine), Host: host, Port: port, VPCID: hostVPC,
			})
		}
	}
	return hosts, nil
}

func discoverMQ(ctx context.Context, api clients, vpcID string) ([]RemoteResource, error) {
	type summary struct{ id, name, engine string }
	brokers := []summary{}
	pages := mq.NewListBrokersPaginator(api.mq, &mq.ListBrokersInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range page.BrokerSummaries {
			brokers = append(brokers, summary{
				id: awssdk.ToString(item.BrokerId), name: awssdk.ToString(item.BrokerName),
				engine: string(item.EngineType),
			})
		}
	}

	subnets := &subnetVPCs{api: api.ec2, vpcs: map[string]string{}}
	results := make([][]RemoteResource, len(brokers))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(mqDescribeLimit)
	for index, broker := range brokers {
		group.Go(func() error {
			hosts, err := describeMQBroker(groupCtx, api.mq, subnets, vpcID, broker.id, broker.name, broker.engine)
			results[index] = hosts
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	hosts := []RemoteResource{}
	for _, brokerHosts := range results {
		hosts = append(hosts, brokerHosts...)
	}
	return hosts, nil
}

func describeMQBroker(
	ctx context.Context,
	api mqAPI,
	subnets *subnetVPCs,
	vpcID string,
	brokerID string,
	name string,
	engine string,
) ([]RemoteResource, error) {
	broker, err := api.DescribeBroker(ctx, &mq.DescribeBrokerInput{BrokerId: awssdk.String(brokerID)})
	if err != nil {
		return nil, err
	}
	brokerVPC := ""
	if len(broker.SubnetIds) > 0 {
		brokerVPC, err = subnets.lookup(ctx, broker.SubnetIds[0])
		if err != nil {
			return nil, err
		}
		if vpcID != "" && brokerVPC != vpcID {
			return []RemoteResource{}, nil
		}
	}
	hosts := []RemoteResource{}
	seen := map[string]struct{}{}
	for _, instance := range broker.BrokerInstances {
		if console, ok := parseRemoteEndpoint(awssdk.ToString(instance.ConsoleURL)); ok {
			if strings.EqualFold(engine, "RabbitMQ") {
				console.Port = 15671
			}
			key := console.Host + ":" + strconv.Itoa(console.Port)
			if _, exists := seen[key]; !exists {
				seen[key] = struct{}{}
				console.Name = name
				console.Service = "Amazon MQ console"
				console.Engine = engine + "/web-console"
				console.VPCID = brokerVPC
				hosts = append(hosts, console)
			}
		}
		for _, endpoint := range instance.Endpoints {
			remote, ok := parseRemoteEndpoint(endpoint)
			if !ok {
				continue
			}
			key := remote.Host + ":" + strconv.Itoa(remote.Port)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			parsed, _ := url.Parse(endpoint)
			remote.Name = name
			remote.Service = "Amazon MQ"
			remote.Engine = engine + "/" + parsed.Scheme
			remote.VPCID = brokerVPC
			hosts = append(hosts, remote)
		}
	}
	return hosts, nil
}

// subnetVPCs memoizes subnet-to-VPC lookups shared by concurrent brokers.
type subnetVPCs struct {
	api  ec2API
	mu   sync.Mutex
	vpcs map[string]string
}

func (s *subnetVPCs) lookup(ctx context.Context, subnetID string) (string, error) {
	s.mu.Lock()
	vpc, ok := s.vpcs[subnetID]
	s.mu.Unlock()
	if ok {
		return vpc, nil
	}
	output, err := s.api.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{subnetID}})
	if err != nil {
		return "", err
	}
	if len(output.Subnets) > 0 {
		vpc = awssdk.ToString(output.Subnets[0].VpcId)
	}
	s.mu.Lock()
	s.vpcs[subnetID] = vpc
	s.mu.Unlock()
	return vpc, nil
}

func databaseServiceLabel(engine string, cluster bool) string {
	product := "RDS"
	if strings.HasPrefix(strings.ToLower(engine), "aurora") {
		product = "Aurora"
	}
	resourceType := "instance"
	if cluster {
		resourceType = "cluster"
	}
	return product + " " + resourceType
}

func parseRemoteEndpoint(endpoint string) (RemoteResource, bool) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Hostname() == "" {
		return RemoteResource{}, false
	}
	portText := parsed.Port()
	if portText == "" {
		switch strings.ToLower(parsed.Scheme) {
		case "https":
			portText = "443"
		case "http":
			portText = "80"
		default:
			return RemoteResource{}, false
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return RemoteResource{}, false
	}
	return RemoteResource{Host: parsed.Hostname(), Port: port}, true
}

func filterHostsByEngine(hosts []RemoteResource, engine string) []RemoteResource {
	filtered := make([]RemoteResource, 0, len(hosts))
	for _, host := range hosts {
		if strings.EqualFold(host.Engine, engine) {
			filtered = append(filtered, host)
		}
	}
	return filtered
}
