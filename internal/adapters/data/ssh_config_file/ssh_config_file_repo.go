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
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/Adembc/lazyssh/internal/core/domain"
	"github.com/Adembc/lazyssh/internal/core/ports"
	"github.com/kevinburke/ssh_config"
	"go.uber.org/zap"
)

// Repository implements ServerRepository interface for SSH config file operations.
type Repository struct {
	configPath      string
	stateDir        string
	fileSystem      FileSystem
	metadataManager *metadataManager
	logger          *zap.SugaredLogger
}

// NewRepository creates a new SSH config repository.
func NewRepository(logger *zap.SugaredLogger, configPath, metaDataPath string) ports.ServerRepository {
	return NewRepositoryWithFS(logger, configPath, metaDataPath, DefaultFileSystem{})
}

// NewRepositoryWithFS creates a new SSH config repository with a custom filesystem.
func NewRepositoryWithFS(logger *zap.SugaredLogger, configPath string, metaDataPath string, fs FileSystem) ports.ServerRepository {
	return &Repository{
		logger:          logger,
		configPath:      configPath,
		stateDir:        filepath.Dir(metaDataPath),
		fileSystem:      fs,
		metadataManager: newMetadataManager(metaDataPath, logger),
	}
}

// ListServers returns all servers matching the query pattern, across the main config and
// every included file. Empty query returns all servers.
func (r *Repository) ListServers(query string) ([]domain.Server, error) {
	srcs, err := r.loadSources()
	if err != nil {
		return nil, err
	}

	servers := r.serversFromSources(srcs)
	metadata, err := r.metadataManager.loadForServers(servers)
	if err != nil {
		r.logger.Warnf("Failed to load metadata: %v", err)
		metadata = make(map[string]ServerMetadata)
	}
	servers = r.mergeMetadata(servers, metadata)
	if query == "" {
		return servers, nil
	}

	return r.filterServers(servers, query), nil
}

// ListGroups returns the main config group followed by one group per included file.
func (r *Repository) ListGroups() ([]domain.Group, error) {
	srcs, err := r.loadSources()
	if err != nil {
		return nil, err
	}
	groups := make([]domain.Group, 0, len(srcs.list))
	for _, src := range srcs.list {
		groups = append(groups, domain.Group{Name: src.group, File: src.path})
	}
	return groups, nil
}

// AddServer adds a new server to the config file of its group, creating the group's file
// (and the Include that pulls it in) when the group is new.
func (r *Repository) AddServer(server domain.Server) error {
	srcs, err := r.loadSources()
	if err != nil {
		return err
	}

	if _, existing := r.findHost(srcs, "", server.Alias); existing != nil {
		return fmt.Errorf("server with alias '%s' already exists", server.Alias)
	}

	target, created, err := r.ensureGroup(srcs, server.Group)
	if err != nil {
		return err
	}
	host := r.createHostFromServer(server)
	setIndent(host, configIndent(target.cfg))
	target.cfg.Hosts = append(target.cfg.Hosts, host)

	if err := r.saveConfigFile(target.path, target.cfg); err != nil {
		r.logger.Warnf("Failed to save config while adding new server: %v", err)
		return fmt.Errorf("failed to save config: %w", err)
	}
	if created {
		if err := r.ensureIncluded(srcs, target.path); err != nil {
			return err
		}
	}
	return r.metadataManager.updateServer(server, server.Alias)
}

// UpdateServer updates an existing server in place, moving it to another group's file when
// its group changed.
func (r *Repository) UpdateServer(server domain.Server, newServer domain.Server) error {
	srcs, err := r.loadSources()
	if err != nil {
		return err
	}

	src, host := r.findHost(srcs, server.ConfigFile, server.Alias)
	if host == nil {
		return fmt.Errorf("server with alias '%s' not found", server.Alias)
	}

	if server.Alias != newServer.Alias {
		if _, existing := r.findHost(srcs, "", newServer.Alias); existing != nil {
			return fmt.Errorf("server with alias '%s' already exists", newServer.Alias)
		}

		newPatterns := make([]*ssh_config.Pattern, 0, len(host.Patterns))
		for _, pattern := range host.Patterns {
			if pattern.Str == server.Alias {
				newPatterns = append(newPatterns, &ssh_config.Pattern{Str: newServer.Alias})
			} else {
				newPatterns = append(newPatterns, pattern)
			}
		}

		host.Patterns = newPatterns

	}

	r.updateHostNodes(host, newServer)

	targetGroup := newServer.Group
	if targetGroup == "" {
		targetGroup = src.group
	}
	if targetGroup == src.group {
		if err := r.saveConfigFile(src.path, src.cfg); err != nil {
			r.logger.Warnf("Failed to save config while updating server: %v", err)
			return fmt.Errorf("failed to save config: %w", err)
		}
	} else if err := r.moveHost(srcs, src, host, targetGroup); err != nil {
		return err
	}
	// Update metadata; pass old alias to allow inline migration
	return r.metadataManager.updateServer(newServer, server.Alias)
}

// moveHost moves a host block to another group's file. The target is written first, so a
// failure part-way leaves the server duplicated rather than lost.
func (r *Repository) moveHost(srcs *configSources, from *configSource, host *ssh_config.Host, group string) error {
	target, created, err := r.ensureGroup(srcs, group)
	if err != nil {
		return err
	}
	target.cfg.Hosts = append(target.cfg.Hosts, host)
	if err := r.saveConfigFile(target.path, target.cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	if created {
		if err := r.ensureIncluded(srcs, target.path); err != nil {
			return err
		}
	}

	from.cfg.Hosts = removeHost(from.cfg.Hosts, host)
	if err := r.saveConfigFile(from.path, from.cfg); err != nil {
		return fmt.Errorf("failed to remove server from %s: %w", from.path, err)
	}
	return nil
}

// DeleteServer removes a server from the config file it is defined in.
func (r *Repository) DeleteServer(server domain.Server) error {
	srcs, err := r.loadSources()
	if err != nil {
		return err
	}

	src, host := r.findHost(srcs, server.ConfigFile, server.Alias)
	if host == nil {
		return fmt.Errorf("server with alias '%s' not found", server.Alias)
	}
	src.cfg.Hosts = removeHost(src.cfg.Hosts, host)

	if err := r.saveConfigFile(src.path, src.cfg); err != nil {
		r.logger.Warnf("Failed to save config while deleting server: %v", err)
		return fmt.Errorf("failed to save config: %w", err)
	}
	return r.metadataManager.deleteServer(server.Alias)
}

// SetPinned sets or unsets the pinned status of a server.
func (r *Repository) SetPinned(alias string, pinned bool) error {
	return r.metadataManager.setPinned(alias, pinned)
}

// CollapsedGroups returns the names of groups collapsed in the server list.
func (r *Repository) CollapsedGroups() ([]string, error) {
	state, err := r.loadState()
	return state.CollapsedGroups, err
}

// SetGroupCollapsed remembers whether a group is collapsed in the server list.
func (r *Repository) SetGroupCollapsed(group string, collapsed bool) error {
	state, err := r.loadState()
	if err != nil {
		return err
	}
	state.CollapsedGroups = slices.DeleteFunc(state.CollapsedGroups, func(g string) bool { return g == group })
	if collapsed {
		state.CollapsedGroups = append(state.CollapsedGroups, group)
	}
	return r.saveState(state)
}

// SetOrder stores the manual display order of servers, in the order the aliases are given.
func (r *Repository) SetOrder(aliases []string) error {
	return r.metadataManager.setOrder(aliases)
}

// RecordSSH records a completed SSH session: access count, last seen, session time and history.
func (r *Repository) RecordSSH(alias string, session time.Duration) error {
	return r.metadataManager.recordSSH(alias, session)
}

// RecordSSHFailure records a connection attempt that ssh itself could not complete.
func (r *Repository) RecordSSHFailure(alias, reason string) error {
	return r.metadataManager.recordSSHFailure(alias, reason)
}

// RecordPing records the result of a reachability check.
func (r *Repository) RecordPing(alias string, up bool, latency time.Duration) error {
	return r.metadataManager.recordPing(alias, up, latency)
}

// RecordForward counts a started port forward and remembers its settings.
func (r *Repository) RecordForward(alias string, settings domain.ForwardSettings) error {
	return r.metadataManager.recordForward(alias, settings)
}
