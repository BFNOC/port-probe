package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type PortRange struct {
	Start int `yaml:"start"`
	End   int `yaml:"end"`
}

type Config struct {
	ControlPort int         `yaml:"control_port"`
	BindAddress string      `yaml:"bind_address"`
	Timeout     int         `yaml:"timeout"`
	Ports       []PortRange `yaml:"ports"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if cfg.ControlPort == 0 {
		cfg.ControlPort = 9000
	}
	if cfg.BindAddress == "" {
		cfg.BindAddress = "0.0.0.0"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5
	}

	return &cfg, nil
}

func (c *Config) AllPorts() []int {
	var ports []int
	for _, r := range c.Ports {
		for p := r.Start; p <= r.End; p++ {
			ports = append(ports, p)
		}
	}
	return ports
}

func (c *Config) Validate() error {
	if c.ControlPort < 1 || c.ControlPort > 65535 {
		return fmt.Errorf("control_port must be 1-65535, got %d", c.ControlPort)
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("timeout must be > 0, got %d", c.Timeout)
	}
	if len(c.Ports) == 0 {
		return fmt.Errorf("ports list is empty")
	}
	for i, r := range c.Ports {
		if r.Start < 1 || r.Start > 65535 || r.End < 1 || r.End > 65535 {
			return fmt.Errorf("ports[%d]: port must be 1-65535", i)
		}
		if r.Start > r.End {
			return fmt.Errorf("ports[%d]: start(%d) > end(%d)", i, r.Start, r.End)
		}
	}
	return nil
}
