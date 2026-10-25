package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Errors returned by a Pool, mapped to HTTP status codes by the admin API
var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// BackendStatus describes the current state of a backend server
type BackendStatus struct {
	Address           string `json:"address"`
	Weight            int    `json:"weight"`
	Alive             bool   `json:"alive"`
	ActiveConnections int    `json:"active_connections"`
	TotalRequests     uint64 `json:"total_requests"`
}

// Pool is the set of backends the monitor reports on and manages
type Pool interface {
	Servers() []BackendStatus
	AddServer(address string, weight int) error
	RemoveServer(address string) error
	SetWeight(address string, weight int) error
}

var pageTemplate = template.Must(template.New("monitor").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <meta http-equiv="refresh" content="5">
    <title>Load Balancer Monitoring</title>
    <style>
        body { font-family: Arial, sans-serif; margin: 20px; }
        table { width: 100%; border-collapse: collapse; margin: 20px 0; }
        th, td { padding: 10px; border: 1px solid #ddd; text-align: left; }
        th { background-color: #f4f4f4; }
        .up { color: #1a7f37; font-weight: bold; }
        .down { color: #cf222e; font-weight: bold; }
    </style>
</head>
<body>
    <h1>Load Balancer Monitoring</h1>
    <p>Auto-refreshes every 5 seconds. Raw metrics: <a href="/metrics">/metrics</a> &middot; JSON: <a href="/api/servers">/api/servers</a></p>
    <h2>Backends</h2>
    <table>
        <thead>
            <tr>
                <th>Server</th>
                <th>Status</th>
                <th>Weight</th>
                <th>Active Connections</th>
                <th>Total Requests</th>
            </tr>
        </thead>
        <tbody>
            {{range .}}
            <tr>
                <td>{{.Address}}</td>
                <td>{{if .Alive}}<span class="up">UP</span>{{else}}<span class="down">DOWN</span>{{end}}</td>
                <td>{{.Weight}}</td>
                <td>{{.ActiveConnections}}</td>
                <td>{{.TotalRequests}}</td>
            </tr>
            {{end}}
        </tbody>
    </table>
</body>
</html>
`))

// NewHandler returns the monitoring and admin HTTP handler for pool
func NewHandler(pool Pool) http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /metrics", promhttp.Handler())

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/monitor", http.StatusFound)
	})

	mux.HandleFunc("GET /monitor", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := pageTemplate.Execute(w, pool.Servers()); err != nil {
			log.Printf("Rendering monitor page: %v", err)
		}
	})

	mux.HandleFunc("GET /api/servers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, pool.Servers())
	})

	// Horizontal scaling: add a backend
	mux.HandleFunc("POST /api/servers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Address string `json:"address"`
			Weight  int    `json:"weight"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, fmt.Errorf("%w: %v", ErrInvalid, err))
			return
		}
		if err := pool.AddServer(req.Address, req.Weight); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, pool.Servers())
	})

	// Horizontal scaling: remove a backend
	mux.HandleFunc("DELETE /api/servers", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.RemoveServer(r.URL.Query().Get("address")); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pool.Servers())
	})

	// Vertical scaling: change a backend's weight
	mux.HandleFunc("PATCH /api/servers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Address string `json:"address"`
			Weight  int    `json:"weight"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, fmt.Errorf("%w: %v", ErrInvalid, err))
			return
		}
		if err := pool.SetWeight(req.Address, req.Weight); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pool.Servers())
	})

	return mux
}

// Start serves the monitoring interface on port until ctx is cancelled
func Start(ctx context.Context, port int, pool Pool) error {
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           NewHandler(pool),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Printf("Monitor listening on %s (/monitor, /metrics, /api/servers)", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
