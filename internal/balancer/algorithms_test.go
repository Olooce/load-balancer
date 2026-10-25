package balancer

import (
	"net/http/httptest"
	"testing"

	"load-balancer/internal/config"
	"load-balancer/internal/server"
)

func newServers(t *testing.T, weights ...int) []*server.Server {
	t.Helper()
	servers := make([]*server.Server, len(weights))
	for i, w := range weights {
		s, err := server.NewServer("http://backend"+string(rune('a'+i)), w)
		if err != nil {
			t.Fatal(err)
		}
		servers[i] = s
	}
	return servers
}

func countPicks(t *testing.T, name string, servers []*server.Server, n int) map[*server.Server]int {
	t.Helper()
	algo, err := NewAlgorithm(name)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[*server.Server]int{}
	for i := 0; i < n; i++ {
		counts[algo.Next(servers, httptest.NewRequest("GET", "/", nil))]++
	}
	return counts
}

func TestRoundRobinEven(t *testing.T) {
	servers := newServers(t, 1, 5, 1)
	counts := countPicks(t, config.RoundRobin, servers, 300)
	for _, s := range servers {
		if counts[s] != 100 {
			t.Errorf("%s: got %d picks, want 100", s.Address(), counts[s])
		}
	}
}

func TestWeightedRoundRobinProportional(t *testing.T) {
	servers := newServers(t, 1, 2, 3)
	counts := countPicks(t, config.WeightedRoundRobin, servers, 600)
	for i, want := range []int{100, 200, 300} {
		if counts[servers[i]] != want {
			t.Errorf("%s: got %d picks, want %d", servers[i].Address(), counts[servers[i]], want)
		}
	}
}

func TestWeightedRoundRobinSmooth(t *testing.T) {
	servers := newServers(t, 5, 1, 1)
	algo, _ := NewAlgorithm(config.WeightedRoundRobin)
	var seq []string
	for i := 0; i < 7; i++ {
		seq = append(seq, algo.Next(servers, nil).Address()[len("http://backend"):])
	}
	// Smooth WRR interleaves rather than sending 5 in a row: a a b a c a a
	want := []string{"a", "a", "b", "a", "c", "a", "a"}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("got sequence %v, want %v", seq, want)
		}
	}
}

func TestLeastConnectionsPicksIdle(t *testing.T) {
	servers := newServers(t, 1, 1)
	algo, _ := NewAlgorithm(config.LeastConnections)
	if got := algo.Next(servers, nil); got != servers[0] {
		t.Errorf("with equal load expected first server, got %s", got.Address())
	}
}

func TestIPHashSticky(t *testing.T) {
	servers := newServers(t, 1, 1, 1, 1)
	algo, _ := NewAlgorithm(config.IPHash)
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.7:51234"
	first := algo.Next(servers, r)
	for i := 0; i < 10; i++ {
		r.RemoteAddr = "203.0.113.7:" + string(rune('0'+i)) + "000"
		if got := algo.Next(servers, r); got != first {
			t.Fatalf("same client IP routed to different servers")
		}
	}
}

func TestRandomStaysInRange(t *testing.T) {
	servers := newServers(t, 1, 1, 1)
	counts := countPicks(t, config.Random, servers, 3000)
	for _, s := range servers {
		if counts[s] == 0 {
			t.Errorf("%s never picked", s.Address())
		}
	}
}

func TestUnknownAlgorithm(t *testing.T) {
	if _, err := NewAlgorithm("nope"); err == nil {
		t.Error("expected error for unknown algorithm")
	}
}
