package balancer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"load-balancer/internal/config"
	"load-balancer/internal/monitor"
	"load-balancer/internal/server"
)

type LoadBalancer struct {
	config    *config.LoadBalancerConfig
	algorithm Algorithm
	client    *http.Client // used for health checks

	mu      sync.RWMutex
	servers []*server.Server
}

func NewLoadBalancer(cfg *config.LoadBalancerConfig) (*LoadBalancer, error) {
	algorithm, err := NewAlgorithm(cfg.LoadBalancingAlgorithm)
	if err != nil {
		return nil, err
	}

	lb := &LoadBalancer{
		config:    cfg,
		algorithm: algorithm,
		client:    &http.Client{Timeout: cfg.HealthCheck.Timeout},
	}
	for _, srvCfg := range cfg.Servers {
		srv, err := server.NewServer(srvCfg.Address, srvCfg.Weight)
		if err != nil {
			return nil, err
		}
		if lb.find(srv.Address()) != nil {
			return nil, fmt.Errorf("duplicate server address %q", srv.Address())
		}
		lb.servers = append(lb.servers, srv)
		monitor.SetBackendUp(srv.Address(), true)
	}
	return lb, nil
}

// Run serves traffic on the configured port and runs health checks until ctx is cancelled
func (lb *LoadBalancer) Run(ctx context.Context) error {
	if lb.config.HealthCheck.Enabled {
		go lb.runHealthChecks(ctx)
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", lb.config.Port),
		Handler:           lb,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Printf("Load balancer listening on %s using %s", srv.Addr, lb.config.LoadBalancingAlgorithm)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ServeHTTP forwards the request to a healthy backend chosen by the configured algorithm.
// If a backend cannot be reached it is marked unhealthy (when health checks are
// enabled, so it can recover) and requests that are safe to replay are retried
// on another backend.
func (lb *LoadBalancer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tried := map[*server.Server]bool{}
	for {
		srv := lb.next(r, tried)
		if srv == nil {
			if len(tried) > 0 {
				http.Error(w, "Bad Gateway", http.StatusBadGateway)
				return
			}
			monitor.RecordNoBackend()
			http.Error(w, "No healthy backend available", http.StatusServiceUnavailable)
			return
		}
		tried[srv] = true

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		err := srv.HandleRequest(rec, r)
		if err == nil {
			monitor.RecordRequest(srv.Address(), rec.status, time.Since(start))
			return
		}

		log.Printf("Backend %s failed: %v", srv.Address(), err)
		monitor.RecordRequest(srv.Address(), http.StatusBadGateway, time.Since(start))
		if lb.config.HealthCheck.Enabled {
			lb.markDown(srv)
		}
		if !isRetryable(r) {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
	}
}

// isRetryable reports whether r can be safely replayed on another backend
func isRetryable(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return r.ContentLength == 0
	}
	return false
}

func (lb *LoadBalancer) markDown(s *server.Server) {
	if s.IsAlive() {
		log.Printf("Backend %s is now unhealthy", s.Address())
	}
	s.SetAlive(false)
	monitor.SetBackendUp(s.Address(), false)
}

// next returns the backend for r, skipping those in exclude, or nil if no backend is available
func (lb *LoadBalancer) next(r *http.Request, exclude map[*server.Server]bool) *server.Server {
	lb.mu.RLock()
	healthy := make([]*server.Server, 0, len(lb.servers))
	for _, s := range lb.servers {
		if s.IsAlive() && !exclude[s] {
			healthy = append(healthy, s)
		}
	}
	lb.mu.RUnlock()

	if len(healthy) == 0 {
		return nil
	}
	return lb.algorithm.Next(healthy, r)
}

func (lb *LoadBalancer) snapshot() []*server.Server {
	lb.mu.RLock()
	defer lb.mu.RUnlock()
	return slices.Clone(lb.servers)
}

// find returns the server with the given address; callers must hold lb.mu
func (lb *LoadBalancer) find(address string) *server.Server {
	for _, s := range lb.servers {
		if s.Address() == address {
			return s
		}
	}
	return nil
}

func (lb *LoadBalancer) runHealthChecks(ctx context.Context) {
	ticker := time.NewTicker(lb.config.HealthCheck.Interval)
	defer ticker.Stop()

	lb.CheckHealth(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lb.CheckHealth(ctx)
		}
	}
}

// CheckHealth probes every backend once and updates its health state
func (lb *LoadBalancer) CheckHealth(ctx context.Context) {
	var wg sync.WaitGroup
	for _, s := range lb.snapshot() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			alive := lb.probe(ctx, s)
			if alive != s.IsAlive() {
				log.Printf("Backend %s is now %s", s.Address(), healthLabel(alive))
			}
			s.SetAlive(alive)
			monitor.SetBackendUp(s.Address(), alive)
		}()
	}
	wg.Wait()
}

func (lb *LoadBalancer) probe(ctx context.Context, s *server.Server) bool {
	target := s.URL().JoinPath(lb.config.HealthCheck.Path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false
	}
	resp, err := lb.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < http.StatusInternalServerError
}

func healthLabel(alive bool) string {
	if alive {
		return "healthy"
	}
	return "unhealthy"
}

// Servers returns the current status of every backend
func (lb *LoadBalancer) Servers() []monitor.BackendStatus {
	servers := lb.snapshot()
	statuses := make([]monitor.BackendStatus, len(servers))
	for i, s := range servers {
		statuses[i] = monitor.BackendStatus{
			Address:           s.Address(),
			Weight:            s.Weight(),
			Alive:             s.IsAlive(),
			ActiveConnections: s.ActiveConnections(),
			TotalRequests:     s.TotalRequests(),
		}
	}
	return statuses
}

// AddServer adds a backend to the pool (horizontal scaling only)
func (lb *LoadBalancer) AddServer(address string, weight int) error {
	if lb.config.Scaling.Mode != config.ScalingHorizontal {
		return fmt.Errorf("%w: adding servers requires horizontal scaling mode", monitor.ErrInvalid)
	}
	srv, err := server.NewServer(address, weight)
	if err != nil {
		return fmt.Errorf("%w: %v", monitor.ErrInvalid, err)
	}

	lb.mu.Lock()
	defer lb.mu.Unlock()
	if lb.find(address) != nil {
		return fmt.Errorf("%w: server %q already exists", monitor.ErrConflict, address)
	}
	if len(lb.servers) >= lb.config.Scaling.MaxServers {
		return fmt.Errorf("%w: max_servers (%d) reached", monitor.ErrConflict, lb.config.Scaling.MaxServers)
	}
	lb.servers = append(lb.servers, srv)
	monitor.SetBackendUp(address, true)
	log.Printf("Added backend %s (weight %d)", address, srv.Weight())
	return nil
}

// RemoveServer removes a backend from the pool (horizontal scaling only)
func (lb *LoadBalancer) RemoveServer(address string) error {
	if lb.config.Scaling.Mode != config.ScalingHorizontal {
		return fmt.Errorf("%w: removing servers requires horizontal scaling mode", monitor.ErrInvalid)
	}

	lb.mu.Lock()
	defer lb.mu.Unlock()
	i := slices.IndexFunc(lb.servers, func(s *server.Server) bool { return s.Address() == address })
	if i < 0 {
		return fmt.Errorf("%w: server %q", monitor.ErrNotFound, address)
	}
	if len(lb.servers) <= lb.config.Scaling.MinServers {
		return fmt.Errorf("%w: min_servers (%d) reached", monitor.ErrConflict, lb.config.Scaling.MinServers)
	}
	lb.servers = slices.Delete(lb.servers, i, i+1)
	monitor.RemoveBackend(address)
	log.Printf("Removed backend %s", address)
	return nil
}

// SetWeight changes a backend's weight (vertical scaling only)
func (lb *LoadBalancer) SetWeight(address string, weight int) error {
	if lb.config.Scaling.Mode != config.ScalingVertical {
		return fmt.Errorf("%w: changing weights requires vertical scaling mode", monitor.ErrInvalid)
	}
	if weight <= 0 {
		return fmt.Errorf("%w: weight must be positive", monitor.ErrInvalid)
	}

	lb.mu.RLock()
	srv := lb.find(address)
	lb.mu.RUnlock()
	if srv == nil {
		return fmt.Errorf("%w: server %q", monitor.ErrNotFound, address)
	}
	srv.SetWeight(weight)
	log.Printf("Set weight of backend %s to %d", address, weight)
	return nil
}

// statusRecorder captures the status code written by the proxy
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer (e.g. for flushing)
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
