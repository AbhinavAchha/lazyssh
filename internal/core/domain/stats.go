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

package domain

import "time"

// MaxConnectHistory caps how many recent connection timestamps are kept per server.
const MaxConnectHistory = 30

// ServerStats holds usage statistics lazyssh collects about a server.
type ServerStats struct {
	AddedAt time.Time

	TotalSessionTime time.Duration
	LastSessionTime  time.Duration
	ConnectHistory   []time.Time

	FailCount         int
	LastFailureAt     time.Time
	LastFailureReason string

	LastPingAt      time.Time
	LastPingUp      bool
	LastPingLatency time.Duration
	LastUpAt        time.Time

	ForwardCount int
	LastForward  *ForwardSettings
}

// ForwardSettings captures the values last entered in the port forwarding form.
type ForwardSettings struct {
	Type        string
	Port        string
	Host        string
	HostPort    string
	BindAddress string
	Mode        string
}

// Failing reports whether the most recent signal about the server (connection, failed
// connection attempt or ping) was a failure.
func (s Server) Failing() bool {
	latest := s.LastSeen
	failing := false
	if s.Stats.LastFailureAt.After(latest) {
		latest = s.Stats.LastFailureAt
		failing = true
	}
	if s.Stats.LastPingAt.After(latest) {
		failing = !s.Stats.LastPingUp
	}
	return failing
}

// ConnectionsSince counts recorded connections at or after t.
func (s ServerStats) ConnectionsSince(t time.Time) int {
	n := 0
	for _, at := range s.ConnectHistory {
		if !at.Before(t) {
			n++
		}
	}
	return n
}
