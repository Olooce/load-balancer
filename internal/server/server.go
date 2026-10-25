package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
)

// Server represents a single backend server behind the load balancer
type Server struct {
	address     string
	url         *url.URL
	proxy       *httputil.ReverseProxy
	weight      atomic.Int64
	alive       atomic.Bool
	activeConns atomic.Int64
	requests    atomic.Uint64
}

// NewServer creates a backend server that proxies requests to address
func NewServer(address string, weight int) (*Server, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("invalid server address %q: %w", address, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid server address %q: scheme and host are required", address)
	}
	if weight <= 0 {
		weight = 1
	}

	s := &Server{address: address, url: u}
	s.weight.Store(int64(weight))
	s.alive.Store(true)

	s.proxy = httputil.NewSingleHostReverseProxy(u)
	s.proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		// Hand the error back to HandleRequest so the caller can retry elsewhere
		if p, ok := r.Context().Value(proxyErrorKey{}).(*error); ok {
			*p = err
			return
		}
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
	}
	return s, nil
}

// Address returns the backend address
func (s *Server) Address() string { return s.address }

// URL returns the parsed backend address
func (s *Server) URL() *url.URL { return s.url }

// Weight returns the backend weight
func (s *Server) Weight() int { return int(s.weight.Load()) }

// SetWeight updates the backend weight
func (s *Server) SetWeight(weight int) {
	if weight <= 0 {
		weight = 1
	}
	s.weight.Store(int64(weight))
}

// IsAlive reports whether the backend is considered healthy
func (s *Server) IsAlive() bool { return s.alive.Load() }

// SetAlive marks the backend as healthy or unhealthy
func (s *Server) SetAlive(alive bool) { s.alive.Store(alive) }

// ActiveConnections returns the number of in-flight requests to the backend
func (s *Server) ActiveConnections() int { return int(s.activeConns.Load()) }

// TotalRequests returns the number of requests proxied to the backend
func (s *Server) TotalRequests() uint64 { return s.requests.Load() }

type proxyErrorKey struct{}

// HandleRequest proxies the request to the backend. If the backend could not be
// reached, nothing is written to w and the error is returned so the caller can
// retry on another backend or respond itself.
func (s *Server) HandleRequest(w http.ResponseWriter, r *http.Request) error {
	s.requests.Add(1)
	s.activeConns.Add(1)
	defer s.activeConns.Add(-1)

	var proxyErr error
	r = r.WithContext(context.WithValue(r.Context(), proxyErrorKey{}, &proxyErr))
	s.proxy.ServeHTTP(w, r)
	return proxyErr
}
