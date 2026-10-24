package config

import (
	"fmt"
	"os"
	"sort"
	"time"

	"gopkg.in/yaml.v3"
)

const MaxConcurrency = 1000

type PortRange struct {
	Start int `yaml:"start"`
	End   int `yaml:"end"`
}

// Duration 兼容旧写法：纯整数按秒解析（timeout: 5），也接受 "300ms"、"1.5s"。
type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	// 只认 !!int 当秒数；直接 Decode 到 int 会把 1.5 静默截成 1。
	if n.Kind == yaml.ScalarNode && n.Tag == "!!int" {
		var secs int
		if err := n.Decode(&secs); err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		*d = Duration(time.Duration(secs) * time.Second)
		return nil
	}
	var s string
	if err := n.Decode(&s); err != nil {
		return fmt.Errorf("line %d: duration must be integer seconds or a string like 300ms: %w", n.Line, err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("line %d: invalid duration %q, want integer seconds (5) or with unit (300ms, 1.5s): %w", n.Line, s, err)
	}
	*d = Duration(v)
	return nil
}

type Config struct {
	ControlPort int         `yaml:"control_port"`
	BindAddress string      `yaml:"bind_address"`
	Timeout     Duration    `yaml:"timeout"`
	Concurrency int         `yaml:"concurrency"`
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
		cfg.Timeout = Duration(5 * time.Second)
	}
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 50
	}

	return &cfg, nil
}

// AllPorts 返回去重、升序的端口列表。范围重叠时同一端口会被两个 worker 同时 listen，
// 后者报 address already in use。
func (c *Config) AllPorts() []int {
	seen := make(map[int]bool)
	var ports []int
	for _, r := range c.Ports {
		for p := r.Start; p <= r.End; p++ {
			if !seen[p] {
				seen[p] = true
				ports = append(ports, p)
			}
		}
	}
	sort.Ints(ports)
	return ports
}

func (c *Config) Validate() error {
	if c.ControlPort < 1 || c.ControlPort > 65535 {
		return fmt.Errorf("control_port must be 1-65535, got %d", c.ControlPort)
	}
	// 超时按毫秒下发给 client，低于 1ms 会被截成 0。
	if time.Duration(c.Timeout) < time.Millisecond {
		return fmt.Errorf("timeout must be >= 1ms, got %s", time.Duration(c.Timeout))
	}
	if c.Concurrency < 1 || c.Concurrency > MaxConcurrency {
		return fmt.Errorf("concurrency must be 1-%d, got %d", MaxConcurrency, c.Concurrency)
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
