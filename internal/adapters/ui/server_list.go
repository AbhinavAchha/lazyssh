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
	"strconv"

	"github.com/Adembc/lazyssh/internal/core/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// listRow is one line of the server list: a group header (server == nil) or a server.
type listRow struct {
	group  string
	server *domain.Server
}

type ServerList struct {
	*tview.List
	rows         []listRow
	serverCount  int
	groups       map[string]domain.Group
	groupMembers map[string][]domain.Server
	collapsed    map[string]bool

	onSelection       func(domain.Server)
	onSelectionChange func(domain.Server)
	onGroupSelected   func(group domain.Group, members []domain.Server, collapsed bool)
	onReturnToSearch  func()
}

func NewServerList() *ServerList {
	list := &ServerList{
		List: tview.NewList(),
	}
	list.build()
	return list
}

func (sl *ServerList) build() {
	sl.List.ShowSecondaryText(false)
	sl.List.SetBorder(true).
		SetTitle(" Servers ").
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(tcell.Color238).
		SetTitleColor(tcell.Color250)
	sl.List.
		SetSelectedBackgroundColor(tcell.Color24).
		SetSelectedTextColor(tcell.Color255).
		SetHighlightFullLine(true)

	sl.List.SetChangedFunc(func(index int, mainText string, secondaryText string, shortcut rune) {
		sl.notifySelection(index)
	})

	sl.List.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		//nolint:exhaustive // We only handle specific keys and pass through others
		switch event.Key() {
		case tcell.KeyLeft, tcell.KeyRight, tcell.KeyBackspace, tcell.KeyBackspace2, tcell.KeyESC:
			if sl.onReturnToSearch != nil {
				sl.onReturnToSearch()
			}
			return nil
		}
		return event
	})
}

func (sl *ServerList) notifySelection(index int) {
	if index < 0 || index >= len(sl.rows) {
		return
	}
	row := sl.rows[index]
	if row.server != nil {
		if sl.onSelectionChange != nil {
			sl.onSelectionChange(*row.server)
		}
		return
	}
	if sl.onGroupSelected != nil {
		sl.onGroupSelected(sl.groups[row.group], sl.groupMembers[row.group], sl.collapsed[row.group])
	}
}

// UpdateServers renders servers (already sorted) under one header per group, in group order.
// With a single group no headers are shown. While searching, groups without matches are
// hidden and collapsed groups are expanded so every match is visible.
func (sl *ServerList) UpdateServers(servers []domain.Server, groups []domain.Group, collapsed map[string]bool, searching bool) {
	sl.rows = sl.rows[:0]
	sl.serverCount = 0
	sl.collapsed = collapsed
	sl.groups = make(map[string]domain.Group, len(groups))
	sl.groupMembers = make(map[string][]domain.Server, len(groups))

	order := make([]string, 0, len(groups))
	for _, g := range groups {
		sl.groups[g.Name] = g
		order = append(order, g.Name)
	}
	for _, s := range servers {
		if _, known := sl.groups[s.Group]; !known {
			sl.groups[s.Group] = domain.Group{Name: s.Group, File: s.ConfigFile}
			order = append(order, s.Group)
		}
		sl.groupMembers[s.Group] = append(sl.groupMembers[s.Group], s)
	}

	showHeaders := len(order) > 1
	for _, name := range order {
		members := sl.groupMembers[name]
		if searching && len(members) == 0 {
			continue
		}
		if showHeaders {
			sl.rows = append(sl.rows, listRow{group: name})
			if collapsed[name] && !searching {
				continue
			}
		}
		for i := range members {
			sl.rows = append(sl.rows, listRow{group: name, server: &members[i]})
			sl.serverCount++
		}
	}

	sl.render(searching)

	if len(sl.rows) == 0 {
		return
	}
	first := 0
	for i, row := range sl.rows {
		if row.server != nil {
			first = i
			break
		}
	}
	sl.List.SetCurrentItem(first)
	sl.notifySelection(first)
}

func (sl *ServerList) render(searching bool) {
	sl.List.Clear()
	serialWidth := len(strconv.Itoa(sl.serverCount))
	serial := 0
	for _, row := range sl.rows {
		if row.server == nil {
			sl.List.AddItem(sl.headerText(row.group, searching), "", 0, nil)
			continue
		}
		serial++
		primary, secondary := formatServerLine(*row.server, serial, serialWidth)
		server := *row.server
		sl.List.AddItem(primary, secondary, 0, func() {
			if sl.onSelection != nil {
				sl.onSelection(server)
			}
		})
	}
}

func (sl *ServerList) headerText(group string, searching bool) string {
	arrow := "▾"
	if sl.collapsed[group] && !searching {
		arrow = "▸"
	}
	return fmt.Sprintf("[%s::b]%s %s[-::-] [#888888](%d)[-]", colorStatsAccent, arrow, tview.Escape(group), len(sl.groupMembers[group]))
}

func (sl *ServerList) currentRow() (listRow, bool) {
	idx := sl.List.GetCurrentItem()
	if idx < 0 || idx >= len(sl.rows) {
		return listRow{}, false
	}
	return sl.rows[idx], true
}

func (sl *ServerList) GetSelectedServer() (domain.Server, bool) {
	row, ok := sl.currentRow()
	if !ok || row.server == nil {
		return domain.Server{}, false
	}
	return *row.server, true
}

// SelectedGroup returns the group of the selected row, whether it is a header or a server.
func (sl *ServerList) SelectedGroup() (string, bool) {
	row, ok := sl.currentRow()
	return row.group, ok
}

func (sl *ServerList) HeaderSelected() bool {
	row, ok := sl.currentRow()
	return ok && row.server == nil
}

func (sl *ServerList) ServerCount() int {
	return sl.serverCount
}

func (sl *ServerList) SelectAlias(alias string) bool {
	for i, row := range sl.rows {
		if row.server != nil && row.server.Alias == alias {
			sl.List.SetCurrentItem(i)
			return true
		}
	}
	return false
}

func (sl *ServerList) SelectGroupHeader(group string) bool {
	for i, row := range sl.rows {
		if row.server == nil && row.group == group {
			sl.List.SetCurrentItem(i)
			return true
		}
	}
	return false
}

// SelectSerial selects the server shown with the given serial number (1-based).
func (sl *ServerList) SelectSerial(n int) bool {
	serial := 0
	for i, row := range sl.rows {
		if row.server == nil {
			continue
		}
		serial++
		if serial == n {
			sl.List.SetCurrentItem(i)
			return true
		}
	}
	return false
}

// Neighbor returns the server delta rows away from the selected one when it is a server in
// the same group; headers and other groups are not neighbors.
func (sl *ServerList) Neighbor(delta int) (domain.Server, bool) {
	idx := sl.List.GetCurrentItem() + delta
	current, ok := sl.currentRow()
	if !ok || idx < 0 || idx >= len(sl.rows) {
		return domain.Server{}, false
	}
	row := sl.rows[idx]
	if row.server == nil || row.group != current.group {
		return domain.Server{}, false
	}
	return *row.server, true
}

func (sl *ServerList) OnSelection(fn func(server domain.Server)) *ServerList {
	sl.onSelection = fn
	return sl
}

func (sl *ServerList) OnSelectionChange(fn func(server domain.Server)) *ServerList {
	sl.onSelectionChange = fn
	return sl
}

func (sl *ServerList) OnGroupSelected(fn func(group domain.Group, members []domain.Server, collapsed bool)) *ServerList {
	sl.onGroupSelected = fn
	return sl
}

func (sl *ServerList) OnReturnToSearch(fn func()) *ServerList {
	sl.onReturnToSearch = fn
	return sl
}
