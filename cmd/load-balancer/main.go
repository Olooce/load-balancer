package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"load-balancer/internal/balancer"
	"load-balancer/internal/config"
	"load-balancer/internal/monitor"
)

func main() {
	configPath := flag.String("config", "configs/load-balancer.yaml", "path to the configuration file")
	flag.Parse()

	// Load configuration
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Initialize the load balancer
	lb, err := balancer.NewLoadBalancer(cfg)
	if err != nil {
		log.Fatalf("Failed to create load balancer: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.Monitor.Enabled {
		go func() {
			if err := monitor.Start(ctx, cfg.Monitor.Port, lb); err != nil {
				log.Printf("Monitor stopped: %v", err)
			}
		}()
	}

	if err := lb.Run(ctx); err != nil {
		log.Fatalf("Load balancer stopped: %v", err)
	}
	log.Println("Load balancer shut down")
}
