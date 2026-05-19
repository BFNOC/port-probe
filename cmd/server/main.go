package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/chaos/port-probe/internal/config"
	"github.com/chaos/port-probe/internal/server"
	"github.com/chaos/port-probe/internal/version"
)

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to config file")
	showVersion := flag.Bool("version", false, "show version info")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		os.Exit(0)
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid config: %v", err)
	}

	log.Printf("port-probe server starting (control port: %d, probe ports: %d)",
		cfg.ControlPort, len(cfg.AllPorts()))

	srv := server.New(cfg)
	if err := srv.Run(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
