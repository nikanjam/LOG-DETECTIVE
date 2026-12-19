package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/nikanjam/LOG-DETECTIVE/internal/agent"
	"github.com/nikanjam/LOG-DETECTIVE/internal/config"
	"github.com/nikanjam/LOG-DETECTIVE/internal/logging"
	"github.com/nikanjam/LOG-DETECTIVE/internal/version"
)

func main() {
	configPath := flag.String("config", "/etc/logdetective/agent.yaml", "path to agent config")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Printf("logdetective-agent %s protocol %s\n", version.Agent, version.Protocol)
		return
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(2)
	}
	log := logging.New(cfg.Agent.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := agent.Run(ctx, cfg, log); err != nil {
		log.Error("agent exited", "err", err)
		os.Exit(1)
	}
}
