package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/chaos/port-probe/internal/client"
	"github.com/chaos/port-probe/internal/version"
)

func main() {
	host := flag.String("host", "127.0.0.1", "server host")
	port := flag.Int("port", 9000, "server control port")
	timeout := flag.Int("timeout", 5, "fallback probe timeout in seconds, used only if server does not send one")
	showVersion := flag.Bool("version", false, "show version info")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		os.Exit(0)
	}

	if *timeout <= 0 {
		log.Fatalf("timeout must be > 0, got %d", *timeout)
	}
	if *port < 1 || *port > 65535 {
		log.Fatalf("port must be 1-65535, got %d", *port)
	}

	addr := net.JoinHostPort(*host, fmt.Sprintf("%d", *port))
	c := client.New(addr, time.Duration(*timeout)*time.Second)

	log.Printf("port-probe client connecting to %s", addr)
	if err := c.Run(); err != nil {
		log.Fatalf("client error: %v", err)
	}
}
