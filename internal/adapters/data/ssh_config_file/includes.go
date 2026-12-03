// Copyright 2025.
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

package ssh_config_file

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Adembc/lazyssh/internal/core/domain"
	"github.com/kevinburke/ssh_config"
)

const (
	groupsDirName   = "config.d"
	maxIncludeDepth = 5
	stateFileName   = "state.json"
)

var groupNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// configSource is one SSH config file servers are read from: the main config or an included file.
type configSource struct {
	group string
	path  string
	cfg   *ssh_config.Config
}

type configSources struct {
	main *configSource
	// list holds every source in the order ssh reads their servers.
	list []*configSource
	// includePatterns holds every resolved Include glob, used to tell whether a new file is already included.
	includePatterns []string
}

// loadSources loads the main config and, recursively, every file it includes.
func (r *Repository) loadSources() (*configSources, error) {
	mainCfg, err := r.loadConfigFile(r.configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	main := &configSource{group: domain.MainGroup, path: r.configPath, cfg: mainCfg}
	srcs := &configSources{main: main}
	seen := map[string]bool{filepath.Clean(r.configPath): true}
	usedNames := map[string]bool{domain.MainGroup: true}
	r.walkSource(srcs, main, 1, seen, usedNames)
	return srcs, nil
}

// walkSource adds src and the files it includes to srcs.list in the order ssh reads them:
// an included file goes where its Include line is, and a file's own group goes where its
// first concrete Host block is (or after everything it includes, if it has none).
func (r *Repository) walkSource(srcs *configSources, src *configSource, depth int, seen, usedNames map[string]bool) {
	placed := false
	place := func() {
		if !placed {
			srcs.list = append(srcs.list, src)
			placed = true
		}
	}

	for _, host := range src.cfg.Hosts {
		if hasConcreteAlias(host) {
			place()
		}
		if depth > maxIncludeDepth {
			continue
		}
		for _, node := range host.Nodes {
			inc, ok := node.(*ssh_config.Include)
			if !ok {
				continue
			}
			for _, pattern := range r.includePatterns(inc) {
				srcs.includePatterns = append(srcs.includePatterns, pattern)
				matches, err := filepath.Glob(pattern)
				if err != nil {
					r.logger.Warnw("invalid Include pattern", "pattern", pattern, "error", err)
					continue
				}
				for _, path := range matches {
					path = filepath.Clean(path)
					if seen[path] || isLazysshArtifact(path) {
						continue
					}
					if info, err := os.Stat(path); err != nil || info.IsDir() {
						continue
					}
					seen[path] = true

					included, err := r.loadConfigFile(path)
					if err != nil {
						r.logger.Warnw("failed to load included SSH config", "path", path, "error", err)
						continue
					}
					child := &configSource{group: r.groupName(path, usedNames), path: path, cfg: included}
					r.walkSource(srcs, child, depth+1, seen, usedNames)
				}
			}
		}
	}
	place()
}

func hasConcreteAlias(host *ssh_config.Host) bool {
	if host.Implicit {
		return false
	}
	for _, pattern := range host.Patterns {
		if !strings.ContainsAny(pattern.String(), "!*?[]") {
			return true
		}
	}
	return false
}

// includePatterns extracts the resolved path globs of an Include directive. The parser keeps
// them private, so they are read back from the directive's text; quotes are stripped because
// ssh accepts quoted paths.
func (r *Repository) includePatterns(inc *ssh_config.Include) []string {
	line := strings.TrimSpace(inc.String())
	if i := strings.Index(line, "#"); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "Include"))
	line = strings.TrimSpace(strings.TrimPrefix(line, "="))

	var patterns []string
	for _, field := range strings.Fields(line) {
		if field = strings.Trim(field, `"`); field != "" {
			patterns = append(patterns, r.resolveIncludePath(field))
		}
	}
	return patterns
}

// resolveIncludePath resolves a path the way ssh does for user configs: relative paths are
// relative to the directory of the main config (~/.ssh).
func (r *Repository) resolveIncludePath(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(filepath.Dir(r.configPath), p)
}

func isLazysshArtifact(path string) bool {
	return strings.HasSuffix(path, BackupSuffix) || strings.HasSuffix(path, TempSuffix) || strings.HasSuffix(path, ".original.backup")
}

// groupName derives a short group name from an included file's path: "csb/config" becomes "csb"
// and "config.d/work.conf" becomes "work". Clashing names fall back to the relative path.
func (r *Repository) groupName(path string, used map[string]bool) string {
	rel, err := filepath.Rel(filepath.Dir(r.configPath), path)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = path
	}
	base := filepath.Base(rel)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	if name == "" {
		name = base
	}
	if name == "config" {
		if parent := filepath.Base(filepath.Dir(rel)); parent != "." && parent != string(filepath.Separator) {
			name = parent
		}
	}
	if used[name] {
		name = filepath.ToSlash(rel)
	}
	used[name] = true
	return name
}

func (s *configSources) byGroup(name string) *configSource {
	for _, src := range s.list {
		if src.group == name {
			return src
		}
	}
	return nil
}

// findHost looks up a host by alias, preferring the given file when it is set.
func (r *Repository) findHost(srcs *configSources, file, alias string) (*configSource, *ssh_config.Host) {
	if file != "" {
		for _, src := range srcs.list {
			if src.path == file {
				if host := r.findHostByAlias(src.cfg, alias); host != nil {
					return src, host
				}
			}
		}
	}
	for _, src := range srcs.list {
		if host := r.findHostByAlias(src.cfg, alias); host != nil {
			return src, host
		}
	}
	return nil, nil
}

// serversFromSources flattens all sources into servers. When an alias is defined in several
// files only the first definition is kept, as ssh uses the first value it finds.
func (r *Repository) serversFromSources(srcs *configSources) []domain.Server {
	var servers []domain.Server
	seen := make(map[string]bool)
	for _, src := range srcs.list {
		for _, server := range r.toDomainServer(src.cfg) {
			if seen[server.Alias] {
				continue
			}
			seen[server.Alias] = true
			server.Group = src.group
			server.ConfigFile = src.path
			servers = append(servers, server)
		}
	}
	return servers
}

// ensureGroup returns the source for a group, creating an empty one for a new group. Creating a
// group only prepares it in memory; the caller saves the file and then calls ensureIncluded.
func (r *Repository) ensureGroup(srcs *configSources, name string) (*configSource, bool, error) {
	if name == "" {
		name = domain.MainGroup
	}
	if src := srcs.byGroup(name); src != nil {
		return src, false, nil
	}
	if !groupNamePattern.MatchString(name) {
		return nil, false, fmt.Errorf("invalid group name '%s': use letters, numbers, dots, hyphens and underscores", name)
	}

	path := filepath.Join(filepath.Dir(r.configPath), groupsDirName, name)
	cfg, err := r.loadConfigFile(path)
	if err != nil {
		return nil, false, err
	}
	src := &configSource{group: name, path: path, cfg: cfg}
	srcs.list = append(srcs.list, src)
	return src, true, nil
}

// ensureIncluded makes sure path is pulled in by an Include directive, adding
// `Include config.d/*` at the top of the main config when nothing covers it yet.
func (r *Repository) ensureIncluded(srcs *configSources, path string) error {
	for _, pattern := range srcs.includePatterns {
		if ok, _ := filepath.Match(pattern, path); ok {
			return nil
		}
	}

	directive := groupsDirName + "/*"
	// Col 1 gives the directive no leading whitespace.
	inc, err := ssh_config.NewInclude([]string{directive}, false, ssh_config.Position{Line: 1, Col: 1}, "", false, 1)
	if err != nil {
		return fmt.Errorf("failed to create Include directive: %w", err)
	}

	main := srcs.main
	if len(main.cfg.Hosts) == 0 || !main.cfg.Hosts[0].Implicit {
		matchAll, err := ssh_config.NewPattern("*")
		if err != nil {
			return err
		}
		implicit := &ssh_config.Host{Patterns: []*ssh_config.Pattern{matchAll}, Implicit: true}
		main.cfg.Hosts = append([]*ssh_config.Host{implicit}, main.cfg.Hosts...)
	}
	// The Include must come before the first Host block; inside one it would only apply to that
	// host. It goes after any existing top-level Includes so groups keep their current order.
	implicit := main.cfg.Hosts[0]
	insertAt := 0
	for i, node := range implicit.Nodes {
		if _, ok := node.(*ssh_config.Include); ok {
			insertAt = i + 1
		}
	}
	added := []ssh_config.Node{&ssh_config.Empty{Comment: " Server groups managed by lazyssh"}, inc}
	if insertAt == 0 {
		added = append(added, &ssh_config.Empty{})
	}
	implicit.Nodes = slices.Insert(implicit.Nodes, insertAt, added...)

	if err := r.saveConfigFile(main.path, main.cfg); err != nil {
		return fmt.Errorf("failed to add Include to %s: %w", main.path, err)
	}
	srcs.includePatterns = append(srcs.includePatterns, r.resolveIncludePath(directive))
	return nil
}

func removeHost(hosts []*ssh_config.Host, target *ssh_config.Host) []*ssh_config.Host {
	return slices.DeleteFunc(hosts, func(h *ssh_config.Host) bool { return h == target })
}

type uiState struct {
	CollapsedGroups []string `json:"collapsed_groups,omitempty"`
}

func (r *Repository) statePath() string {
	return filepath.Join(r.stateDir, stateFileName)
}

func (r *Repository) loadState() (uiState, error) {
	var state uiState
	data, err := os.ReadFile(r.statePath())
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, fmt.Errorf("read state '%s': %w", r.statePath(), err)
	}
	if len(data) == 0 {
		return state, nil
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("parse state '%s': %w", r.statePath(), err)
	}
	return state, nil
}

func (r *Repository) saveState(state uiState) error {
	if err := os.MkdirAll(r.stateDir, 0o750); err != nil {
		return fmt.Errorf("mkdir '%s': %w", r.stateDir, err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(r.statePath(), data, 0o600)
}
