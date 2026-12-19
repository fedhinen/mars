package aws

// Instance is an EC2 instance as shown by the inventory. The JSON tags are
// part of the on-disk cache format; keep them stable.
type Instance struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	PrivateIP    string `json:"private_ip"`
	Type         string `json:"type"`
	State        string `json:"state"`
	VPCID        string `json:"vpc_id"`
	SSMAvailable bool   `json:"ssm_available"`
}

// RemoteResource is a host reachable through an SSM remote-host tunnel. It is
// cached with its field names, so renaming fields breaks existing caches.
type RemoteResource struct {
	Name    string
	Service string
	Engine  string
	Host    string
	Port    int
	VPCID   string
}

// DiscoveryResult carries discovered resources plus one warning per source
// that could not be queried.
type DiscoveryResult struct {
	Hosts    []RemoteResource
	Warnings []string
}
