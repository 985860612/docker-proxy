package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config represents the YAML configuration file structure.
type Config struct {
	Proxy    string   `yaml:"proxy"`
	Username string   `yaml:"username"`
	Password string   `yaml:"password"`
	Domains  []string `yaml:"domains"`
	DNS      string   `yaml:"dns"`
	Addr     string   `yaml:"addr"`
	MTU      *int     `yaml:"mtu"`
	Verbose  *bool    `yaml:"verbose"`
	Daemon   *bool    `yaml:"daemon"`
	Log      string   `yaml:"log"`
	Pid      string   `yaml:"pid"`
}

// loadConfig reads a YAML config file and applies values to flags
// that were not explicitly set on the command line.
func loadConfig(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}

	explicit := explicitFlags()

	if cfg.Proxy != "" && !explicit["proxy"] {
		*flagProxy = cfg.Proxy
	}
	if len(cfg.Domains) > 0 && !explicit["domains"] {
		*flagDomains = strings.Join(cfg.Domains, ",")
	}
	if cfg.DNS != "" && !explicit["dns"] {
		*flagDNS = cfg.DNS
	}
	if cfg.Addr != "" && !explicit["addr"] {
		*flagTunAddr = cfg.Addr
	}
	if cfg.MTU != nil && !explicit["mtu"] {
		*flagMTU = *cfg.MTU
	}
	if cfg.Verbose != nil && !explicit["v"] {
		*flagVerbose = *cfg.Verbose
	}
	if cfg.Daemon != nil && !explicit["d"] {
		*flagDaemon = *cfg.Daemon
	}
	if cfg.Log != "" && !explicit["log"] {
		*flagLogFile = cfg.Log
	}
	if cfg.Pid != "" && !explicit["pid"] {
		*flagPidFile = cfg.Pid
	}
	if cfg.Username != "" && !explicit["username"] {
		*flagUsername = cfg.Username
	}
	if cfg.Password != "" && !explicit["password"] {
		*flagPassword = cfg.Password
	}

	return nil
}

// explicitFlags returns the set of flag names that were explicitly set on the command line.
func explicitFlags() map[string]bool {
	set := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		set[f.Name] = true
	})
	return set
}
