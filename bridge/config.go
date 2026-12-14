package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Config struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Key            string `json:"key"`
	LocalHTTPPort  int    `json:"localHttpPort"`
	LocalHTTPSPort int    `json:"localHttpsPort"`
	ForwardHTTPS   bool   `json:"forwardHttps"`
	ExtraPorts     []int  `json:"extraPorts"`
	ConfigVersion  int    `json:"configVersion"`
}

const currentConfigVersion = 2
const legacyBridgePort = 39250

func defaultConfig() Config {
	return Config{
		Port:           39260,
		LocalHTTPPort:  39231,
		LocalHTTPSPort: 39232,
		ForwardHTTPS:   true,
		ExtraPorts:     []int{39250},
		ConfigVersion:  currentConfigVersion,
	}
}

func (c Config) Ready() bool {
	return strings.TrimSpace(c.Host) != "" && c.Port > 0 && strings.TrimSpace(c.Key) != ""
}

type ConfigStore struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func appDir() string {
	if dir := os.Getenv("LUMIA_BRIDGE_HOME"); dir != "" {
		return dir
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "LumiaBridge")
}

func LoadConfig() (*ConfigStore, error) {
	dir := appDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	store := &ConfigStore{path: filepath.Join(dir, "config.json"), cfg: defaultConfig()}
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	store.cfg.ConfigVersion = 0
	if err := json.Unmarshal(data, &store.cfg); err != nil {
		return nil, err
	}
	// 1.0 used 39250 as the bridge port, which the Stream Board Games plugin already owns.
	if store.cfg.ConfigVersion < 2 && store.cfg.Port == legacyBridgePort {
		store.cfg.Port = defaultConfig().Port
	}
	if store.cfg.ConfigVersion < currentConfigVersion {
		store.cfg.ConfigVersion = currentConfigVersion
		_ = store.Set(store.cfg)
	}
	store.cfg = sanitize(store.cfg)
	return store, nil
}

func sanitize(c Config) Config {
	d := defaultConfig()
	c.Host = strings.TrimSpace(c.Host)
	c.Key = strings.TrimSpace(c.Key)
	if c.Port <= 0 || c.Port > 65535 {
		c.Port = d.Port
	}
	if c.LocalHTTPPort <= 0 || c.LocalHTTPPort > 65535 {
		c.LocalHTTPPort = d.LocalHTTPPort
	}
	if c.LocalHTTPSPort <= 0 || c.LocalHTTPSPort > 65535 {
		c.LocalHTTPSPort = d.LocalHTTPSPort
	}
	seen := map[int]bool{c.LocalHTTPPort: true, c.LocalHTTPSPort: true}
	extras := []int{}
	for _, p := range c.ExtraPorts {
		if p > 0 && p < 65536 && !seen[p] {
			seen[p] = true
			extras = append(extras, p)
		}
	}
	c.ExtraPorts = extras
	c.ConfigVersion = currentConfigVersion
	return c
}

func (s *ConfigStore) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *ConfigStore) Set(c Config) error {
	c = sanitize(c)
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	return nil
}
