package balancer

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"

	"load-balancer/internal/config"
	"load-balancer/internal/server"
)

// Algorithm selects a backend for a request from the set of healthy servers.
// servers is never empty when Next is called.
type Algorithm interface {
	Next(servers []*server.Server, r *http.Request) *server.Server
}

// NewAlgorithm returns the algorithm registered under name
func NewAlgorithm(name string) (Algorithm, error) {
	switch name {
	case config.RoundRobin, "":
		return &roundRobin{}, nil
	case config.WeightedRoundRobin:
		return &weightedRoundRobin{}, nil
	case config.LeastConnections:
		return leastConnections{}, nil
	case config.Random:
		return random{}, nil
	case config.IPHash:
		return ipHash{}, nil
	default:
		return nil, fmt.Errorf("unknown load balancing algorithm %q", name)
	}
}

// roundRobin cycles through servers in order
type roundRobin struct {
	counter atomic.Uint64
}

func (a *roundRobin) Next(servers []*server.Server, _ *http.Request) *server.Server {
	n := a.counter.Add(1) - 1
	return servers[n%uint64(len(servers))]
}

// weightedRoundRobin implements nginx-style smooth weighted round-robin,
// which spreads picks evenly instead of sending bursts to heavy servers.
type weightedRoundRobin struct {
	mu      sync.Mutex
	current map[*server.Server]int
}

func (a *weightedRoundRobin) Next(servers []*server.Server, _ *http.Request) *server.Server {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current == nil {
		a.current = make(map[*server.Server]int)
	}

	var best *server.Server
	total := 0
	for _, s := range servers {
		w := s.Weight()
		total += w
		a.current[s] += w
		if best == nil || a.current[s] > a.current[best] {
			best = s
		}
	}
	a.current[best] -= total

	// Forget servers that are no longer in the pool
	if len(a.current) > len(servers) {
		present := make(map[*server.Server]bool, len(servers))
		for _, s := range servers {
			present[s] = true
		}
		for s := range a.current {
			if !present[s] {
				delete(a.current, s)
			}
		}
	}
	return best
}

// leastConnections picks the server with the fewest in-flight requests
type leastConnections struct{}

func (leastConnections) Next(servers []*server.Server, _ *http.Request) *server.Server {
	best := servers[0]
	for _, s := range servers[1:] {
		if s.ActiveConnections() < best.ActiveConnections() {
			best = s
		}
	}
	return best
}

// random picks a server uniformly at random
type random struct{}

func (random) Next(servers []*server.Server, _ *http.Request) *server.Server {
	return servers[rand.IntN(len(servers))]
}

// ipHash consistently maps a client IP to the same server while the server set is unchanged
type ipHash struct{}

func (ipHash) Next(servers []*server.Server, r *http.Request) *server.Server {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	h := fnv.New32a()
	h.Write([]byte(ip))
	return servers[h.Sum32()%uint32(len(servers))]
}
