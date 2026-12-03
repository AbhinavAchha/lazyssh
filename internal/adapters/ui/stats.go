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

package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Adembc/lazyssh/internal/core/domain"
)

const (
	statsWidth       = 76
	statsListLimit   = 5
	staleAfter       = 90 * 24 * time.Hour
	activityDays     = 14
	sparkBlocks      = "▁▂▃▄▅▆▇█"
	colorStatsAccent = "#87AFD7"
	colorFailure     = "#FF6B6B"
	colorSuccess     = "#A0FFA0"
	colorMuted       = "#888888"
)

// formatSpan renders a duration compactly, e.g. "45s", "12m", "3h 20m", "2d 4h".
func formatSpan(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// activitySparkline renders one bar per day for the last `days` days, oldest first.
func activitySparkline(history []time.Time, days int, now time.Time) string {
	counts := make([]int, days)
	today := startOfDay(now)
	for _, at := range history {
		daysAgo := int(math.Round(today.Sub(startOfDay(at.In(now.Location()))).Hours() / 24))
		if daysAgo >= 0 && daysAgo < days {
			counts[days-1-daysAgo]++
		}
	}

	peak := 0
	for _, c := range counts {
		peak = max(peak, c)
	}

	blocks := []rune(sparkBlocks)
	var b strings.Builder
	for _, c := range counts {
		if c == 0 {
			fmt.Fprintf(&b, "[#444444]%c[-]", blocks[0])
			continue
		}
		level := max(1, c*(len(blocks)-1)/peak)
		fmt.Fprintf(&b, "[%s]%c[-]", colorStatsAccent, blocks[level])
	}
	return b.String()
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// activityText renders the per-server statistics block shown in the details pane.
func activityText(s domain.Server, now time.Time) string {
	st := s.Stats
	var b strings.Builder
	b.WriteString("\n[::b]Activity:[-]\n")

	lastSeen := "Never"
	if !s.LastSeen.IsZero() {
		lastSeen = fmt.Sprintf("[white]%s[-] (%s)", s.LastSeen.Format("2006-01-02 15:04"), humanizeDuration(s.LastSeen))
	}
	fmt.Fprintf(&b, "  Last SSH: %s\n", lastSeen)
	fmt.Fprintf(&b, "  Sessions: [white]%d[-] (%d in last 7 days)\n", s.SSHCount, st.ConnectionsSince(now.Add(-7*24*time.Hour)))
	fmt.Fprintf(&b, "  Last %d days: %s\n", activityDays, activitySparkline(st.ConnectHistory, activityDays, now))

	if st.TotalSessionTime > 0 {
		fmt.Fprintf(&b, "  Time spent: [white]%s[-] (last session %s)\n", formatSpan(st.TotalSessionTime), formatSpan(st.LastSessionTime))
	}

	switch {
	case st.FailCount == 0:
		b.WriteString("  Failures: [white]0[-]\n")
	case s.Failing():
		fmt.Fprintf(&b, "  Failures: [%s]%d, last %s: %s[-]\n", colorFailure, st.FailCount, humanizeDuration(st.LastFailureAt), st.LastFailureReason)
	default:
		fmt.Fprintf(&b, "  Failures: [white]%d[-] (last %s)\n", st.FailCount, humanizeDuration(st.LastFailureAt))
	}

	switch {
	case st.LastPingAt.IsZero():
		b.WriteString("  Ping: never (press g)\n")
	case st.LastPingUp:
		fmt.Fprintf(&b, "  Ping: [%s]up[-] %dms, %s\n", colorSuccess, st.LastPingLatency.Milliseconds(), humanizeDuration(st.LastPingAt))
	default:
		lastUp := ""
		if !st.LastUpAt.IsZero() {
			lastUp = ", last up " + humanizeDuration(st.LastUpAt)
		}
		fmt.Fprintf(&b, "  Ping: [%s]down[-], %s%s\n", colorFailure, humanizeDuration(st.LastPingAt), lastUp)
	}

	if st.ForwardCount > 0 {
		fmt.Fprintf(&b, "  Port forwards: [white]%d[-]\n", st.ForwardCount)
	}
	if !st.AddedAt.IsZero() {
		fmt.Fprintf(&b, "  First seen: [white]%s[-]\n", st.AddedAt.Format("2006-01-02"))
	}
	return b.String()
}

// statsText renders the global statistics overlay.
func statsText(servers []domain.Server, now time.Time) string {
	var (
		pinned, neverUsed, sessions, recent, forwards, failures int
		totalTime                                               time.Duration
		used, failing, stale                                    []domain.Server
	)
	weekAgo := now.Add(-7 * 24 * time.Hour)
	for _, s := range servers {
		if !s.PinnedAt.IsZero() {
			pinned++
		}
		sessions += s.SSHCount
		recent += s.Stats.ConnectionsSince(weekAgo)
		forwards += s.Stats.ForwardCount
		failures += s.Stats.FailCount
		totalTime += s.Stats.TotalSessionTime

		switch {
		case s.SSHCount == 0 && s.LastSeen.IsZero():
			neverUsed++
		case !s.LastSeen.IsZero() && now.Sub(s.LastSeen) > staleAfter:
			stale = append(stale, s)
		}
		if s.SSHCount > 0 {
			used = append(used, s)
		}
		if s.Failing() {
			failing = append(failing, s)
		}
	}

	sort.SliceStable(used, func(i, j int) bool {
		if used[i].SSHCount != used[j].SSHCount {
			return used[i].SSHCount > used[j].SSHCount
		}
		return used[i].Stats.TotalSessionTime > used[j].Stats.TotalSessionTime
	})
	sort.SliceStable(stale, func(i, j int) bool { return stale[i].LastSeen.Before(stale[j].LastSeen) })

	var b strings.Builder
	statsHeading(&b, "Overview")
	statsRow(&b, "Servers", fmt.Sprintf("%d  [%s](%d pinned, %d never used)[-]", len(servers), colorMuted, pinned, neverUsed))
	statsRow(&b, "Sessions", fmt.Sprintf("%d  [%s](%d in last 7 days)[-]", sessions, colorMuted, recent))
	statsRow(&b, "Time connected", formatSpan(totalTime))
	statsRow(&b, "Port forwards", fmt.Sprintf("%d", forwards))
	statsRow(&b, "Failed attempts", fmt.Sprintf("%d", failures))

	statsHeading(&b, "Most used")
	statsList(&b, used, "No sessions recorded yet", func(s domain.Server) string {
		line := fmt.Sprintf("%d session", s.SSHCount)
		if s.SSHCount != 1 {
			line += "s"
		}
		if s.Stats.TotalSessionTime > 0 {
			line += fmt.Sprintf("  [%s]%s[-]", colorMuted, formatSpan(s.Stats.TotalSessionTime))
		}
		return line
	})

	statsHeading(&b, "Failing")
	statsList(&b, failing, "Nothing failing", func(s domain.Server) string {
		if s.Stats.LastFailureAt.After(s.Stats.LastPingAt) {
			return fmt.Sprintf("[%s]ssh failed %s[-]  [%s]%s[-]", colorFailure, humanizeDuration(s.Stats.LastFailureAt), colorMuted, s.Stats.LastFailureReason)
		}
		return fmt.Sprintf("[%s]ping down %s[-]", colorFailure, humanizeDuration(s.Stats.LastPingAt))
	})

	statsHeading(&b, "Not used in 90+ days")
	statsList(&b, stale, "None", func(s domain.Server) string {
		return "last SSH " + humanizeDuration(s.LastSeen)
	})

	return strings.TrimSuffix(b.String(), "\n")
}

func statsHeading(b *strings.Builder, title string) {
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "[::b]%s[::-]\n", title)
}

func statsRow(b *strings.Builder, label, value string) {
	fmt.Fprintf(b, "  [%s]%-16s[-] %s\n", colorStatsAccent, label, value)
}

func statsList(b *strings.Builder, servers []domain.Server, empty string, describe func(domain.Server) string) {
	if len(servers) == 0 {
		fmt.Fprintf(b, "  [%s]%s[-]\n", colorMuted, empty)
		return
	}
	for i, s := range servers {
		if i == statsListLimit {
			fmt.Fprintf(b, "  [%s]+%d more[-]\n", colorMuted, len(servers)-statsListLimit)
			break
		}
		statsRow(b, s.Alias, describe(s))
	}
}

func (t *tui) showStats() {
	servers, err := t.serverService.ListServers("")
	if err != nil {
		t.showStatusTempColor(fmt.Sprintf("Failed to load stats: %v", err), colorFailure)
		return
	}
	t.showOverlay(" Usage Statistics — Esc to close ", statsText(servers, time.Now()), statsWidth, 'i')
}
