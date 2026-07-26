package choosehost

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"

	sdk "github.com/envoyproxy/envoy/source/extensions/dynamic_modules/sdk/go"
	"github.com/envoyproxy/envoy/source/extensions/dynamic_modules/sdk/go/shared"
)

const ClusterName = "auto-sni-choose-host"

type Config struct {
	HeaderName     string       `json:"header_name"`
	Default        string       `json:"default"`
	IncrementalAdd bool         `json:"incremental_add"`
	Hosts          []HostConfig `json:"hosts"`
}

type HostConfig struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Hostname string `json:"hostname"`
}

type endpoint struct {
	name     string
	address  string
	hostname string
}

func init() {
	sdk.RegisterClusterConfigFactories(map[string]shared.ClusterConfigFactory{
		ClusterName: factory{},
	})
}

type factory struct{}

func (factory) Create(raw []byte) (shared.ClusterFactory, error) {
	cfg, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}
	return &configFactory{config: cfg}, nil
}

type configFactory struct {
	shared.EmptyClusterFactory
	config parsedConfig
}

func (f configFactory) Create(handle shared.ClusterHandle) shared.Cluster {
	return &cluster{
		handle: handle,
		config: f.config,
		hosts:  make(map[string]shared.ClusterHostHandle),
	}
}

type parsedConfig struct {
	headerName     string
	defaultKey     string
	incrementalAdd bool
	hostOrder      []string
	byName         map[string]endpoint
}

type cluster struct {
	shared.EmptyCluster

	handle shared.ClusterHandle
	config parsedConfig
	hosts  map[string]shared.ClusterHostHandle
}

func (c *cluster) OnInit() {
	if c.config.incrementalAdd {
		c.addHosts(c.config.defaultKey)
	} else {
		c.addHosts(c.config.hostOrder...)
	}

	c.handle.PreInitComplete()
}

func (c *cluster) NewLoadBalancer() shared.ClusterLoadBalancer {
	return &clusterLB{config: c.config, hosts: c.hosts}
}

func (c *cluster) OnServerInitialized() {
	if c.config.incrementalAdd {
		c.addHosts(c.config.hostOrder...)
	}
}

func (c *cluster) addHosts(names ...string) {
	pendingNames := make([]string, 0, len(names))
	specs := make([]shared.ClusterHostSpec, 0, len(names))
	for _, name := range names {
		if c.hosts[name] != nil {
			continue
		}
		ep := c.config.byName[name]
		pendingNames = append(pendingNames, name)
		specs = append(specs, shared.ClusterHostSpec{
			Address:  ep.address,
			Hostname: ep.hostname,
			Weight:   1,
		})
	}
	if len(specs) == 0 {
		return
	}

	hosts, ok := c.handle.AddHosts(specs)
	if !ok {
		return
	}
	for i, host := range hosts {
		if host == nil {
			continue
		}
		c.hosts[pendingNames[i]] = host
		c.handle.UpdateHostHealth(host, shared.ClusterHostHealthy)
	}
}

type clusterLB struct {
	shared.EmptyClusterLoadBalancer

	config parsedConfig
	hosts  map[string]shared.ClusterHostHandle
}

func (lb *clusterLB) ChooseHost(ctx shared.ClusterLoadBalancerContext) shared.ClusterHostHandle {
	target := lb.config.defaultKey
	if ctx != nil {
		if value, ok := ctx.GetDownstreamHeader(lb.config.headerName); ok {
			if valueString := normalizeKey(value.ToString()); valueString != "" {
				target = valueString
			}
		}
	}

	if _, ok := lb.config.byName[target]; !ok {
		target = lb.config.defaultKey
	}

	return lb.hosts[target]
}

func parseConfig(raw []byte) (parsedConfig, error) {
	var cfg Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return parsedConfig{}, fmt.Errorf("parse cluster config: %w", err)
		}
	}

	if cfg.HeaderName == "" {
		cfg.HeaderName = "x-target-host"
	}
	if len(cfg.Hosts) == 0 {
		return parsedConfig{}, fmt.Errorf("hosts must not be empty")
	}

	hostOrder := make([]string, 0, len(cfg.Hosts))
	byName := make(map[string]endpoint, len(cfg.Hosts))
	for _, host := range cfg.Hosts {
		ep, err := parseHost(host)
		if err != nil {
			return parsedConfig{}, err
		}
		if _, exists := byName[ep.name]; !exists {
			hostOrder = append(hostOrder, ep.name)
		}
		byName[ep.name] = ep
	}

	defaultKey := normalizeKey(cfg.Default)
	if defaultKey == "" {
		defaultKey = hostOrder[0]
	}
	if _, ok := byName[defaultKey]; !ok {
		return parsedConfig{}, fmt.Errorf("default host %q is not in hosts", cfg.Default)
	}

	return parsedConfig{
		headerName:     strings.ToLower(cfg.HeaderName),
		defaultKey:     defaultKey,
		incrementalAdd: cfg.IncrementalAdd,
		hostOrder:      hostOrder,
		byName:         byName,
	}, nil
}

func parseHost(host HostConfig) (endpoint, error) {
	name := normalizeKey(host.Name)
	hostname := normalizeKey(host.Hostname)
	if name == "" {
		name = hostname
	}
	if hostname == "" {
		hostname = name
	}
	if name == "" || hostname == "" {
		return endpoint{}, fmt.Errorf("host name and hostname must not both be empty")
	}

	address := strings.TrimSpace(host.Address)
	if address == "" {
		address = net.JoinHostPort(hostname, "443")
	}
	address, err := resolveAddress(address)
	if err != nil {
		return endpoint{}, fmt.Errorf("host %q address %q must be host:port: %w", name, address, err)
	}

	return endpoint{
		name:     name,
		address:  address,
		hostname: hostname,
	}, nil
}

func normalizeKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func resolveAddress(address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", err
	}
	if net.ParseIP(host) != nil {
		return address, nil
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("no addresses for %s", host)
	}
	for _, ip := range ips {
		if ip.To4() != nil {
			return net.JoinHostPort(ip.String(), port), nil
		}
	}
	return net.JoinHostPort(ips[0].String(), port), nil
}
