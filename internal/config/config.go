package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v2"
)

// Supported load balancing algorithms
const (
	RoundRobin         = "round_robin"
	WeightedRoundRobin = "weighted_round_robin"
	LeastConnections   = "least_connections"
	Random             = "random"
	IPHash             = "ip_hash"
)

// Supported scaling modes
const (
	ScalingHorizontal = "horizontal"
	ScalingVertical   = "vertical"
)

// ServerConfig represents the configuration for each backend server
type ServerConfig struct {
	Address string `yaml:"address"`
	Weight  int    `yaml:"weight"`
}

// ScalingConfig represents the scaling configuration for the load balancer.
// In horizontal mode backends can be added/removed at runtime within
// [MinServers, MaxServers]. In vertical mode the backend set is fixed but
// each backend's weight can be adjusted at runtime.
type ScalingConfig struct {
	Mode       string `yaml:"mode"`
	MaxServers int    `yaml:"max_servers"`
	MinServers int    `yaml:"min_servers"`
}

// MonitorConfig represents the monitoring configuration
type MonitorConfig struct {
	Enabled bool `yaml:"enabled"`
	Port    int  `yaml:"port"`
}

// HealthCheckConfig represents the active health check configuration
type HealthCheckConfig struct {
	Enabled  bool          `yaml:"enabled"`
	Path     string        `yaml:"path"`
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`
}

// LoadBalancerConfig represents the overall configuration for the load balancer
type LoadBalancerConfig struct {
	Port                   int               `yaml:"port"`
	Servers                []ServerConfig    `yaml:"servers"`
	LoadBalancingAlgorithm string            `yaml:"load_balancing_algorithm"`
	Scaling                ScalingConfig     `yaml:"scaling"`
	HealthCheck            HealthCheckConfig `yaml:"health_check"`
	Monitor                MonitorConfig     `yaml:"monitor"`
}

// LoadConfig loads the configuration from a YAML file, applies defaults and validates it
func LoadConfig(path string) (*LoadBalancerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}

	var config LoadBalancerConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	config.ApplyDefaults()
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &config, nil
}

// ApplyDefaults fills in unset fields with sensible defaults
func (c *LoadBalancerConfig) ApplyDefaults() {
	if c.Port == 0 {
		c.Port = 8080
	}
	if c.LoadBalancingAlgorithm == "" {
		c.LoadBalancingAlgorithm = RoundRobin
	}
	for i := range c.Servers {
		if c.Servers[i].Weight <= 0 {
			c.Servers[i].Weight = 1
		}
	}
	if c.Scaling.Mode == "" {
		c.Scaling.Mode = ScalingHorizontal
	}
	if c.Scaling.MinServers == 0 {
		c.Scaling.MinServers = 1
	}
	if c.Scaling.MaxServers == 0 {
		c.Scaling.MaxServers = max(len(c.Servers), c.Scaling.MinServers)
	}
	if c.HealthCheck.Path == "" {
		c.HealthCheck.Path = "/health"
	}
	if c.HealthCheck.Interval == 0 {
		c.HealthCheck.Interval = 10 * time.Second
	}
	if c.HealthCheck.Timeout == 0 {
		c.HealthCheck.Timeout = 2 * time.Second
	}
	if c.Monitor.Port == 0 {
		c.Monitor.Port = 9090
	}
}

// Validate checks the configuration for errors
func (c *LoadBalancerConfig) Validate() error {
	if len(c.Servers) == 0 {
		return fmt.Errorf("at least one server must be configured")
	}
	for i, s := range c.Servers {
		if s.Address == "" {
			return fmt.Errorf("server %d: address is required", i)
		}
	}

	switch c.LoadBalancingAlgorithm {
	case RoundRobin, WeightedRoundRobin, LeastConnections, Random, IPHash:
	default:
		return fmt.Errorf("unknown load_balancing_algorithm %q", c.LoadBalancingAlgorithm)
	}

	switch c.Scaling.Mode {
	case ScalingHorizontal, ScalingVertical:
	default:
		return fmt.Errorf("unknown scaling mode %q", c.Scaling.Mode)
	}
	if c.Scaling.MinServers < 1 {
		return fmt.Errorf("scaling.min_servers must be at least 1")
	}
	if c.Scaling.MaxServers < c.Scaling.MinServers {
		return fmt.Errorf("scaling.max_servers (%d) must be >= min_servers (%d)", c.Scaling.MaxServers, c.Scaling.MinServers)
	}
	if n := len(c.Servers); n < c.Scaling.MinServers || n > c.Scaling.MaxServers {
		return fmt.Errorf("%d servers configured, must be between min_servers (%d) and max_servers (%d)", n, c.Scaling.MinServers, c.Scaling.MaxServers)
	}

	if c.Monitor.Enabled && c.Monitor.Port == c.Port {
		return fmt.Errorf("monitor.port must differ from port")
	}
	return nil
}
