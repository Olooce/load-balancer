package tests

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"load-balancer/internal/balancer"
	"load-balancer/internal/config"
	"load-balancer/internal/monitor"
)

// newBackend starts a mock backend that echoes its name and the request path
func newBackend(t *testing.T, name string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			return
		}
		io.WriteString(w, name+" "+r.URL.RequestURI())
	}))
	t.Cleanup(s.Close)
	return s
}

// newLoadBalancer starts a load balancer in front of backends
func newLoadBalancer(t *testing.T, algorithm, mode string, backends ...*httptest.Server) (*balancer.LoadBalancer, *httptest.Server) {
	t.Helper()
	cfg := &config.LoadBalancerConfig{
		LoadBalancingAlgorithm: algorithm,
		Scaling:                config.ScalingConfig{Mode: mode, MaxServers: 3},
		HealthCheck:            config.HealthCheckConfig{Enabled: true}, // probes only run via CheckHealth in tests
	}
	for _, b := range backends {
		cfg.Servers = append(cfg.Servers, config.ServerConfig{Address: b.URL, Weight: 1})
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("invalid config: %v", err)
	}

	lb, err := balancer.NewLoadBalancer(cfg)
	if err != nil {
		t.Fatalf("NewLoadBalancer: %v", err)
	}
	front := httptest.NewServer(lb)
	t.Cleanup(front.Close)
	return lb, front
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestRoundRobin checks that requests alternate between backends
func TestRoundRobin(t *testing.T) {
	b1, b2 := newBackend(t, "server1"), newBackend(t, "server2")
	_, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1, b2)

	for i := 0; i < 4; i++ {
		_, body := get(t, front.URL+"/")
		expected := "server1 /"
		if i%2 != 0 {
			expected = "server2 /"
		}
		if body != expected {
			t.Errorf("request %d: expected %q but got %q", i, expected, body)
		}
	}
}

// TestPathAndQueryForwarded checks that the request path and query reach the backend
func TestPathAndQueryForwarded(t *testing.T) {
	b1 := newBackend(t, "server1")
	_, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1)

	if _, body := get(t, front.URL+"/api/items?id=42"); body != "server1 /api/items?id=42" {
		t.Errorf("unexpected body %q", body)
	}
}

// TestUnhealthyBackendSkipped checks that health checks remove a dead backend from rotation
func TestUnhealthyBackendSkipped(t *testing.T) {
	b1, b2 := newBackend(t, "server1"), newBackend(t, "server2")
	lb, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1, b2)

	b2.Close()
	lb.CheckHealth(context.Background())

	for i := 0; i < 4; i++ {
		if status, body := get(t, front.URL+"/"); status != http.StatusOK || body != "server1 /" {
			t.Errorf("request %d: got %d %q, want 200 from server1", i, status, body)
		}
	}

	b1.Close()
	lb.CheckHealth(context.Background())
	if status, _ := get(t, front.URL+"/"); status != http.StatusServiceUnavailable {
		t.Errorf("expected 503 with no healthy backends, got %d", status)
	}
}

// TestFailoverWithoutHealthCheck checks that a dead backend is detected on use and safe requests are retried
func TestFailoverWithoutHealthCheck(t *testing.T) {
	b1, b2 := newBackend(t, "server1"), newBackend(t, "server2")
	lb, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1, b2)
	b2.Close()

	for i := 0; i < 4; i++ {
		if status, body := get(t, front.URL+"/"); status != http.StatusOK || body != "server1 /" {
			t.Errorf("request %d: got %d %q, want 200 from server1", i, status, body)
		}
	}
	for _, s := range lb.Servers() {
		if s.Address == b2.URL && s.Alive {
			t.Error("expected dead backend to be marked unhealthy")
		}
	}

	// Recovery: a health check brings a backend back once it responds again
	lb.CheckHealth(context.Background())
	for _, s := range lb.Servers() {
		if s.Address == b1.URL && !s.Alive {
			t.Error("expected live backend to stay healthy")
		}
	}
}

// TestNoRetryForRequestBody checks that requests with a body are not replayed on another backend
func TestNoRetryForRequestBody(t *testing.T) {
	b1 := newBackend(t, "server1")
	_, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1)
	b1.Close()

	resp, err := http.Post(front.URL+"/", "text/plain", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("got status %d, want 502", resp.StatusCode)
	}
}

// TestHorizontalScalingAPI checks adding and removing backends through the monitor API
func TestHorizontalScalingAPI(t *testing.T) {
	b1, b2 := newBackend(t, "server1"), newBackend(t, "server2")
	lb, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1)
	admin := httptest.NewServer(monitor.NewHandler(lb))
	defer admin.Close()

	resp, err := http.Post(admin.URL+"/api/servers", "application/json",
		strings.NewReader(`{"address":"`+b2.URL+`","weight":1}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add server: got status %d", resp.StatusCode)
	}

	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		_, body := get(t, front.URL+"/")
		seen[body] = true
	}
	if !seen["server1 /"] || !seen["server2 /"] {
		t.Errorf("expected both backends to receive traffic, saw %v", seen)
	}

	// Removing below min_servers must fail, removing above it must succeed
	del := func(address string) int {
		req, _ := http.NewRequest(http.MethodDelete, admin.URL+"/api/servers?address="+address, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if status := del(b2.URL); status != http.StatusOK {
		t.Errorf("remove server: got status %d", status)
	}
	if status := del(b1.URL); status != http.StatusConflict {
		t.Errorf("remove last server: got status %d, want 409", status)
	}
	if status := del("http://unknown:1"); status != http.StatusNotFound {
		t.Errorf("remove unknown server: got status %d, want 404", status)
	}
}

// TestVerticalScalingAPI checks updating weights through the monitor API
func TestVerticalScalingAPI(t *testing.T) {
	b1 := newBackend(t, "server1")
	lb, _ := newLoadBalancer(t, config.WeightedRoundRobin, config.ScalingVertical, b1)
	admin := httptest.NewServer(monitor.NewHandler(lb))
	defer admin.Close()

	req, _ := http.NewRequest(http.MethodPatch, admin.URL+"/api/servers",
		strings.NewReader(`{"address":"`+b1.URL+`","weight":5}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set weight: got status %d", resp.StatusCode)
	}

	var servers []monitor.BackendStatus
	if err := json.NewDecoder(resp.Body).Decode(&servers); err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Weight != 5 {
		t.Errorf("unexpected servers %+v", servers)
	}

	// Adding servers is not allowed in vertical mode
	resp2, err := http.Post(admin.URL+"/api/servers", "application/json",
		strings.NewReader(`{"address":"http://localhost:9999"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Errorf("add server in vertical mode: got status %d, want 400", resp2.StatusCode)
	}
}

// TestMonitorPage checks the HTML monitoring page renders backend status
func TestMonitorPage(t *testing.T) {
	b1 := newBackend(t, "server1")
	lb, front := newLoadBalancer(t, config.RoundRobin, config.ScalingHorizontal, b1)
	get(t, front.URL+"/")

	admin := httptest.NewServer(monitor.NewHandler(lb))
	defer admin.Close()

	status, body := get(t, admin.URL+"/monitor")
	if status != http.StatusOK || !strings.Contains(body, b1.URL) || !strings.Contains(body, "UP") {
		t.Errorf("unexpected monitor page (%d): %s", status, body)
	}
	if status, body := get(t, admin.URL+"/metrics"); status != http.StatusOK || !strings.Contains(body, "load_balancer_requests_total") {
		t.Errorf("metrics endpoint missing request counter (%d)", status)
	}
}
