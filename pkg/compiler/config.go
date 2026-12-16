package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config represents gwan.json at the root of a gwan project.
type Config struct {
	Module  string   `json:"module"`
	OutDir  string   `json:"outDir"`
	Addr    string   `json:"addr"`
	Plugins []string `json:"plugins"`
}

// LoadConfig reads gwan.json from projectDir and applies defaults.
func LoadConfig(projectDir string) (Config, error) {
	cfgPath := filepath.Join(projectDir, "gwan.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", cfgPath, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", cfgPath, err)
	}
	if strings.TrimSpace(cfg.Module) == "" {
		return Config{}, fmt.Errorf("%s: \"module\" is required", cfgPath)
	}
	if strings.TrimSpace(cfg.OutDir) == "" {
		cfg.OutDir = "internal/gen"
	}
	cfg.OutDir = filepath.ToSlash(filepath.Clean(cfg.OutDir))
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = ":8080"
	}
	if len(cfg.Plugins) == 0 {
		cfg.Plugins = []string{"httpstd", "memstore", "openapi"}
	}
	return cfg, nil
}
