package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tecnobrat/t3code-operator/internal/environment"
)

type toolFlags struct {
	servers, marketplaces, plugins []string
}

func (f *toolFlags) register(fs *flag.FlagSet) {
	// Defer validation so flag errors never echo a URL containing credentials.
	collect := func(dst *[]string) func(string) error {
		return func(value string) error {
			*dst = append(*dst, value)
			return nil
		}
	}
	fs.Func("mcp-server", "name=https://host/path MCP server for every environment, repeatable", collect(&f.servers))
	fs.Func("plugin-marketplace", "name=https://host/repo.git plugin marketplace for every environment, repeatable", collect(&f.marketplaces))
	fs.Func("plugin", "plugin@marketplace to enable in every environment, repeatable", collect(&f.plugins))
}

const pluginPart = `[a-z0-9][a-z0-9_-]{0,63}`

var (
	mcpName         = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
	marketplaceName = regexp.MustCompile("^" + pluginPart + "$")
	pluginID        = regexp.MustCompile("^" + pluginPart + "@" + pluginPart + "$")
)

func validEndpoint(endpoint string, repository bool) bool {
	u, err := url.ParseRequestURI(endpoint)
	if err != nil || !strings.HasPrefix(endpoint, "https://") || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(endpoint, " #{}\\") || utf8.RuneCountInString(endpoint) > 2048 {
		return false
	}
	if repository && (len(u.EscapedPath()) < 2 || strings.Contains(endpoint, "?")) {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	return true
}

func (f toolFlags) apply(cfg *environment.Config) error {
	cfg.MCPServers = make(map[string]string, len(f.servers))
	for _, v := range f.servers {
		name, endpoint, _ := strings.Cut(v, "=")
		if !mcpName.MatchString(name) || name == "t3-code" || name == "t3-code-direct" || !validEndpoint(endpoint, false) {
			return errors.New("--mcp-server expects name=https://host/path with an unreserved server name and no credentials or fragments")
		}
		if _, exists := cfg.MCPServers[name]; exists {
			return fmt.Errorf("duplicate --mcp-server name %q", name)
		}
		cfg.MCPServers[name] = endpoint
	}
	cfg.PluginMarketplaces = make(map[string]string, len(f.marketplaces))
	for _, v := range f.marketplaces {
		name, repo, _ := strings.Cut(v, "=")
		if !marketplaceName.MatchString(name) || !validEndpoint(repo, true) {
			return errors.New("--plugin-marketplace expects name=https://host/repo.git without credentials, query or fragment")
		}
		if _, exists := cfg.PluginMarketplaces[name]; exists {
			return fmt.Errorf("duplicate --plugin-marketplace name %q", name)
		}
		cfg.PluginMarketplaces[name] = repo
	}
	for _, id := range f.plugins {
		if !pluginID.MatchString(id) {
			return errors.New("--plugin expects plugin@marketplace")
		}
	}
	cfg.Plugins = f.plugins
	return nil
}
