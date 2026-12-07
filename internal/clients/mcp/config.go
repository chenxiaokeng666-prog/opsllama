// Copyright 2026 Thiago Gonzaga
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package mcp manages Model Context Protocol (MCP) client connections over
// Streamable HTTP and local stdio transports.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	validServerNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	envVarRefRE       = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
)

// ServerConfig configures a single MCP server entry loaded from mcp.json/yaml.
// Exactly one of URL (Streamable HTTP) or Command (stdio subprocess) must be set.
type ServerConfig struct {
	Name          string            `json:"-" yaml:"-"`
	URL           string            `json:"url,omitempty" yaml:"url,omitempty"`
	Headers       map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Command       string            `json:"command,omitempty" yaml:"command,omitempty"`
	Args          []string          `json:"args,omitempty" yaml:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	AllowMutating bool              `json:"allowMutating,omitempty" yaml:"allowMutating,omitempty"`
}

type configFile struct {
	MCPServers map[string]ServerConfig `json:"mcpServers" yaml:"mcpServers"`
}

// DefaultConfigPaths returns candidate paths checked when --enable-mcp is set
// without an explicit --mcp-config path.
func DefaultConfigPaths() []string {
	paths := []string{filepath.Join(".opsllama", "mcp.json")}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, ".config", "opsllama", "mcp.json"))
	}
	return paths
}

// ResolveConfigPath returns explicitPath if non-empty, or the first existing
// path in DefaultConfigPaths(). Returns ("", nil) when no default config exists.
func ResolveConfigPath(explicitPath string) (string, error) {
	if strings.TrimSpace(explicitPath) != "" {
		return explicitPath, nil
	}
	for _, p := range DefaultConfigPaths() {
		if _, err := os.Stat(p); err == nil { //nolint:gosec // G304: fixed default candidate paths
			return p, nil
		}
	}
	return "", nil
}

// LoadConfig reads and validates an MCP configuration file (JSON or YAML).
func LoadConfig(path string) ([]ServerConfig, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: operator-configured MCP config path
	if err != nil {
		return nil, fmt.Errorf("read mcp config %s: %w", path, err)
	}

	var parsed configFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		if yerr := yaml.Unmarshal(data, &parsed); yerr != nil {
			return nil, fmt.Errorf("parse mcp config %s: %w", path, err)
		}
	}
	if len(parsed.MCPServers) == 0 {
		return nil, fmt.Errorf("mcp config %s defines no mcpServers entries", path)
	}

	names := make([]string, 0, len(parsed.MCPServers))
	for name := range parsed.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)

	servers := make([]ServerConfig, 0, len(names))
	for _, name := range names {
		srv := parsed.MCPServers[name]
		srv.Name = name
		if err := expandServerEnv(&srv); err != nil {
			return nil, err
		}
		if err := validateServerConfig(srv); err != nil {
			return nil, err
		}
		servers = append(servers, srv)
	}
	return servers, nil
}

func expandServerEnv(srv *ServerConfig) error {
	for k, v := range srv.Headers {
		expanded, err := expandEnvStrict(v, srv.Name)
		if err != nil {
			return err
		}
		srv.Headers[k] = expanded
	}
	for k, v := range srv.Env {
		expanded, err := expandEnvStrict(v, srv.Name)
		if err != nil {
			return err
		}
		srv.Env[k] = expanded
	}
	for i, a := range srv.Args {
		expanded, err := expandEnvStrict(a, srv.Name)
		if err != nil {
			return err
		}
		srv.Args[i] = expanded
	}
	return nil
}

func expandEnvStrict(raw, serverName string) (string, error) {
	if !strings.Contains(raw, "${") {
		return raw, nil
	}
	var missingErr error
	out := envVarRefRE.ReplaceAllStringFunc(raw, func(match string) string {
		if missingErr != nil {
			return ""
		}
		sub := envVarRefRE.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		val, ok := os.LookupEnv(sub[1])
		if !ok {
			missingErr = fmt.Errorf("mcp server %q: environment variable %q is not set", serverName, sub[1])
			return ""
		}
		return val
	})
	if missingErr != nil {
		return "", missingErr
	}
	return out, nil
}

func validateServerConfig(srv ServerConfig) error {
	if !validServerNameRE.MatchString(srv.Name) {
		return fmt.Errorf("invalid mcp server name %q: must match %s", srv.Name, validServerNameRE.String())
	}
	hasURL := strings.TrimSpace(srv.URL) != ""
	hasCmd := strings.TrimSpace(srv.Command) != ""
	if hasURL == hasCmd {
		return fmt.Errorf("mcp server %q must specify either url or command (not both)", srv.Name)
	}
	if hasURL {
		u, err := url.Parse(srv.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("mcp server %q has invalid url %q: expected http(s) URL", srv.Name, srv.URL)
		}
	}
	if hasCmd && strings.TrimSpace(srv.Command) == "" {
		return errors.New("mcp server command must not be blank")
	}
	return nil
}
