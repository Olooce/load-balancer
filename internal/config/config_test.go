package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `
servers:
  - address: "http://localhost:8081"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 8080 || cfg.LoadBalancingAlgorithm != RoundRobin || cfg.Servers[0].Weight != 1 {
		t.Errorf("defaults not applied: %+v", cfg)
	}
	if cfg.Scaling.Mode != ScalingHorizontal || cfg.Scaling.MinServers != 1 || cfg.Scaling.MaxServers != 1 {
		t.Errorf("scaling defaults not applied: %+v", cfg.Scaling)
	}
	if cfg.HealthCheck.Path != "/health" || cfg.HealthCheck.Interval != 10*time.Second {
		t.Errorf("health check defaults not applied: %+v", cfg.HealthCheck)
	}
}

func TestLoadConfigRepoFile(t *testing.T) {
	if _, err := LoadConfig("../../configs/load-balancer.yaml"); err != nil {
		t.Errorf("shipped config is invalid: %v", err)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	cases := map[string]string{
		"no servers":    `servers: []`,
		"bad algorithm": "servers: [{address: 'http://a'}]\nload_balancing_algorithm: magic",
		"bad mode":      "servers: [{address: 'http://a'}]\nscaling: {mode: diagonal}",
		"too many":      "servers: [{address: 'http://a'}, {address: 'http://b'}]\nscaling: {max_servers: 1}",
		"min > max":     "servers: [{address: 'http://a'}]\nscaling: {min_servers: 3, max_servers: 2}",
		"port clash":    "port: 9000\nservers: [{address: 'http://a'}]\nmonitor: {enabled: true, port: 9000}",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadConfig(writeConfig(t, content)); err == nil {
				t.Error("expected error")
			}
		})
	}

	if _, err := LoadConfig("does-not-exist.yaml"); err == nil {
		t.Error("expected error for missing file")
	}
}
