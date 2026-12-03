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
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const helpWidth = 68

type helpSection struct {
	title string
	keys  [][2]string
}

var helpSections = []helpSection{
	{
		title: "Navigation",
		keys: [][2]string{
			{"↑↓ / j k", "Move selection"},
			{"0-9", "Jump to server by number"},
			{"Space", "Collapse / expand group"},
			{"/", "Search"},
		},
	},
	{
		title: "Connect",
		keys: [][2]string{
			{"Enter", "SSH into server / toggle group"},
			{"f", "Port forward"},
			{"x", "Stop forwarding"},
			{"c", "Copy SSH command"},
			{"g", "Ping server"},
		},
	},
	{
		title: "Manage",
		keys: [][2]string{
			{"a", "Add server"},
			{"e", "Edit server (Group field moves it)"},
			{"t", "Edit tags"},
			{"d", "Delete server"},
			{"p", "Pin / unpin"},
			{"r", "Refresh list"},
		},
	},
	{
		title: "Sorting",
		keys: [][2]string{
			{"s", "Cycle sort (alias/last SSH/usage/manual)"},
			{"S", "Reverse sort order"},
			{"J K / Shift+↓↑", "Move server down / up (manual)"},
		},
	},
	{
		title: "General",
		keys: [][2]string{
			{"i", "Usage statistics"},
			{"?", "Toggle this help"},
			{"q", "Quit"},
		},
	},
}

func helpText() string {
	var b strings.Builder
	for i, section := range helpSections {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[::b]%s[::-]\n", section.title)
		for _, key := range section.keys {
			fmt.Fprintf(&b, "  [#87AFD7]%-16s[-] %s\n", key[0], key[1])
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (t *tui) showHelp() {
	t.showOverlay(" Keyboard Shortcuts — Esc to close ", helpText(), helpWidth, '?')
}

// showOverlay draws a scrollable text box centered over the main screen. Esc, q or
// toggleKey close it.
func (t *tui) showOverlay(title, text string, width int, toggleKey rune) {
	view := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetText(text)
	view.SetBorder(true).
		SetBorderPadding(1, 1, 2, 2).
		SetTitle(title).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(tcell.Color238).
		SetTitleColor(tcell.Color250)
	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyESC || event.Rune() == toggleKey || event.Rune() == 'q' {
			t.returnToMain()
			return nil
		}
		return event
	})

	height := strings.Count(text, "\n") + 1 + 4
	if _, _, _, screenHeight := t.root.GetRect(); screenHeight > 2 && height > screenHeight-2 {
		height = screenHeight - 2
	}
	centered := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(view, height, 0, true).
			AddItem(nil, 0, 1, false), width, 0, true).
		AddItem(nil, 0, 1, false)

	pages := tview.NewPages().
		AddPage("main", t.root, true, true).
		AddPage("overlay", centered, true, true)
	t.app.SetRoot(pages, true).SetFocus(view)
}
