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
	"sync"
	"time"

	"github.com/Adembc/lazyssh/internal/core/domain"
	"go.uber.org/zap"
)

type ServerMetadata struct {
	Tags     []string `json:"tags,omitempty"`
	LastSeen string   `json:"last_seen,omitempty"`
	PinnedAt string   `json:"pinned_at,omitempty"`
	SSHCount int      `json:"ssh_count,omitempty"`
	Order    int      `json:"order,omitempty"`

	AddedAt             string   `json:"added_at,omitempty"`
	TotalSessionSeconds int64    `json:"total_session_seconds,omitempty"`
	LastSessionSeconds  int64    `json:"last_session_seconds,omitempty"`
	History             []string `json:"history,omitempty"`

	FailCount         int    `json:"fail_count,omitempty"`
	LastFailureAt     string `json:"last_failure_at,omitempty"`
	LastFailureReason string `json:"last_failure_reason,omitempty"`

	LastPingAt string `json:"last_ping_at,omitempty"`
	LastPingUp bool   `json:"last_ping_up,omitempty"`
	LastPingMs int64  `json:"last_ping_ms,omitempty"`
	LastUpAt   string `json:"last_up_at,omitempty"`

	ForwardCount int              `json:"forward_count,omitempty"`
	LastForward  *ForwardMetadata `json:"last_forward,omitempty"`
}

type ForwardMetadata struct {
	Type        string `json:"type,omitempty"`
	Port        string `json:"port,omitempty"`
	Host        string `json:"host,omitempty"`
	HostPort    string `json:"host_port,omitempty"`
	BindAddress string `json:"bind_address,omitempty"`
	Mode        string `json:"mode,omitempty"`
}

type metadataManager struct {
	filePath string
	logger   *zap.SugaredLogger
	// mu serializes read-modify-write cycles; pings record results from background goroutines.
	mu sync.Mutex
}

func newMetadataManager(filePath string, logger *zap.SugaredLogger) *metadataManager {
	return &metadataManager{filePath: filePath, logger: logger}
}

func (m *metadataManager) loadAll() (map[string]ServerMetadata, error) {
	metadata := make(map[string]ServerMetadata)

	if _, err := os.Stat(m.filePath); os.IsNotExist(err) {
		return metadata, nil
	}

	data, err := os.ReadFile(m.filePath)
	if err != nil {
		return nil, fmt.Errorf("read metadata '%s': %w", m.filePath, err)
	}

	if len(data) == 0 {
		return metadata, nil
	}

	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("parse metadata JSON '%s': %w", m.filePath, err)
	}

	return metadata, nil
}

func (m *metadataManager) saveAll(metadata map[string]ServerMetadata) error {
	if err := m.ensureDirectory(); err != nil {
		m.logger.Errorw("failed to ensure metadata directory", "path", m.filePath, "error", err)

		return fmt.Errorf("ensure metadata directory for '%s': %w", m.filePath, err)
	}

	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		m.logger.Errorw("failed to marshal metadata", "path", m.filePath, "error", err)
		return fmt.Errorf("marshal metadata for '%s': %w", m.filePath, err)
	}

	if err := os.WriteFile(m.filePath, data, 0o600); err != nil {
		m.logger.Errorw("failed to write metadata file", "path", m.filePath, "error", err)
		return fmt.Errorf("write metadata '%s': %w", m.filePath, err)
	}
	return nil
}

// loadForServers loads all metadata and stamps AddedAt on servers lazyssh sees for the first time.
func (m *metadataManager) loadForServers(servers []domain.Server) (map[string]ServerMetadata, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metadata, err := m.loadAll()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	changed := false
	for i := range servers {
		meta := metadata[servers[i].Alias]
		if meta.AddedAt != "" {
			continue
		}
		meta.AddedAt = earliestRecorded(meta, now).Format(time.RFC3339)
		metadata[servers[i].Alias] = meta
		changed = true
	}

	if changed {
		if err := m.saveAll(metadata); err != nil {
			m.logger.Warnw("failed to save added_at metadata", "path", m.filePath, "error", err)
		}
	}
	return metadata, nil
}

// earliestRecorded returns the oldest timestamp already known for a server, so servers that
// predate stats collection don't all look freshly added.
func earliestRecorded(meta ServerMetadata, fallback time.Time) time.Time {
	earliest := fallback
	candidates := append([]string{meta.LastSeen, meta.PinnedAt}, meta.History...)
	for _, s := range candidates {
		if t, err := time.Parse(time.RFC3339, s); err == nil && t.Before(earliest) {
			earliest = t
		}
	}
	return earliest
}

// update applies fn to one server's metadata under the lock and saves the result.
func (m *metadataManager) update(op, alias string, fn func(meta *ServerMetadata)) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	metadata, err := m.loadAll()
	if err != nil {
		m.logger.Errorw("failed to load metadata in "+op, "path", m.filePath, "alias", alias, "error", err)
		return fmt.Errorf("load metadata: %w", err)
	}

	meta := metadata[alias]
	fn(&meta)
	metadata[alias] = meta
	return m.saveAll(metadata)
}

func (m *metadataManager) updateServer(server domain.Server, oldAlias string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	metadata, err := m.loadAll()
	if err != nil {
		m.logger.Errorw("failed to load metadata in updateServer", "path", m.filePath, "alias", server.Alias, "old_alias", oldAlias, "error", err)
		return fmt.Errorf("load metadata: %w", err)
	}

	if oldAlias != server.Alias {
		oldMeta, ok := metadata[oldAlias]
		if ok {
			metadata[server.Alias] = oldMeta
		}
		delete(metadata, oldAlias)
	}

	existing := metadata[server.Alias]
	merged := existing

	merged.Tags = server.Tags

	if !server.LastSeen.IsZero() {
		merged.LastSeen = server.LastSeen.Format(time.RFC3339)
	}

	if !server.PinnedAt.IsZero() {
		merged.PinnedAt = server.PinnedAt.Format(time.RFC3339)
	}

	if server.SSHCount > 0 {
		merged.SSHCount = server.SSHCount
	}

	metadata[server.Alias] = merged
	return m.saveAll(metadata)
}

func (m *metadataManager) deleteServer(alias string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	metadata, err := m.loadAll()
	if err != nil {
		m.logger.Errorw("failed to load metadata in deleteServer", "path", m.filePath, "alias", alias, "error", err)
		return fmt.Errorf("load metadata: %w", err)
	}

	delete(metadata, alias)
	return m.saveAll(metadata)
}

func (m *metadataManager) setPinned(alias string, pinned bool) error {
	return m.update("setPinned", alias, func(meta *ServerMetadata) {
		if pinned {
			meta.PinnedAt = time.Now().Format(time.RFC3339)
		} else {
			meta.PinnedAt = ""
		}
	})
}

func (m *metadataManager) setOrder(aliases []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	metadata, err := m.loadAll()
	if err != nil {
		m.logger.Errorw("failed to load metadata in setOrder", "path", m.filePath, "error", err)
		return fmt.Errorf("load metadata: %w", err)
	}

	for alias, meta := range metadata {
		meta.Order = 0
		metadata[alias] = meta
	}
	for i, alias := range aliases {
		meta := metadata[alias]
		meta.Order = i + 1
		metadata[alias] = meta
	}

	return m.saveAll(metadata)
}

func (m *metadataManager) recordSSH(alias string, session time.Duration) error {
	return m.update("recordSSH", alias, func(meta *ServerMetadata) {
		now := time.Now().Format(time.RFC3339)
		seconds := int64(session.Seconds())
		meta.LastSeen = now
		meta.SSHCount++
		meta.LastSessionSeconds = seconds
		meta.TotalSessionSeconds += seconds
		meta.History = append(meta.History, now)
		if extra := len(meta.History) - domain.MaxConnectHistory; extra > 0 {
			meta.History = meta.History[extra:]
		}
	})
}

func (m *metadataManager) recordSSHFailure(alias, reason string) error {
	return m.update("recordSSHFailure", alias, func(meta *ServerMetadata) {
		meta.FailCount++
		meta.LastFailureAt = time.Now().Format(time.RFC3339)
		meta.LastFailureReason = reason
	})
}

func (m *metadataManager) recordPing(alias string, up bool, latency time.Duration) error {
	return m.update("recordPing", alias, func(meta *ServerMetadata) {
		now := time.Now().Format(time.RFC3339)
		meta.LastPingAt = now
		meta.LastPingUp = up
		meta.LastPingMs = 0
		if up {
			meta.LastPingMs = latency.Milliseconds()
			meta.LastUpAt = now
		}
	})
}

func (m *metadataManager) recordForward(alias string, settings domain.ForwardSettings) error {
	return m.update("recordForward", alias, func(meta *ServerMetadata) {
		meta.ForwardCount++
		meta.LastForward = &ForwardMetadata{
			Type:        settings.Type,
			Port:        settings.Port,
			Host:        settings.Host,
			HostPort:    settings.HostPort,
			BindAddress: settings.BindAddress,
			Mode:        settings.Mode,
		}
	})
}

func (m *metadataManager) ensureDirectory() error {
	dir := filepath.Dir(m.filePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("mkdir '%s': %w", dir, err)
	}
	return nil
}
