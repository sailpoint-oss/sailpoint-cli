// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/log"
	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// runCmd runs cmd and feeds the messages it makes back into m. A command that does not return
// quickly (for example a cursor blink timer) is ignored, so the test does not wait on it.
func runCmd(t *testing.T, m pickerModel, cmd tea.Cmd, depth int) pickerModel {
	t.Helper()
	if cmd == nil || depth > 8 {
		return m
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(50 * time.Millisecond):
		return m
	}
	switch msg := msg.(type) {
	case nil:
		return m
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmd(t, m, c, depth+1)
		}
		return m
	case tea.QuitMsg:
		return m
	default:
		next, c := m.Update(msg)
		return runCmd(t, next.(pickerModel), c, depth+1)
	}
}

func send(t *testing.T, m pickerModel, msg tea.Msg) pickerModel {
	t.Helper()
	next, cmd := m.Update(msg)
	return runCmd(t, next.(pickerModel), cmd, 0)
}

func key(s string) tea.KeyMsg {
	switch s {
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		return tea.KeyMsg{Type: tea.KeyShiftTab}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func typeText(t *testing.T, m pickerModel, text string) pickerModel {
	t.Helper()
	for _, r := range text {
		m = send(t, m, key(string(r)))
	}
	return m
}

// loadedPicker returns a picker whose transform and workflow tabs are filled, and whose form
// tab failed. The other tabs are still loading.
func loadedPicker(t *testing.T) pickerModel {
	t.Helper()
	m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, action: "add", source: "the tenant"})
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = send(t, m, objectsPageMsg{done: true, apiType: "TRANSFORM", objects: []listedObject{
		{ID: "t2", Name: "Lowercase"},
		{ID: "t1", Name: "Account Name"},
		{ID: "t3", Name: "Lookup Region"},
	}})
	m = send(t, m, objectsPageMsg{done: true, apiType: "WORKFLOW", objects: []listedObject{{ID: "w1", Name: "Joiner"}}})
	m = send(t, m, objectsPageMsg{done: true, apiType: "FORM_DEFINITION", err: errors.New("HTTP 403")})
	return m
}

func tabIndex(t *testing.T, apiType string) int {
	t.Helper()
	for i, ot := range objectTypes {
		if ot.APIType == apiType {
			return i
		}
	}
	t.Fatalf("no object type %s", apiType)
	return -1
}

func pickedValues(m pickerModel) []string {
	var out []string
	for _, p := range m.selections() {
		out = append(out, p.sel.ot.APIType+":"+p.sel.value)
	}
	return out
}

func moveToTab(t *testing.T, m pickerModel, apiType string) pickerModel {
	t.Helper()
	for m.active != tabIndex(t, apiType) {
		m = send(t, m, key("tab"))
	}
	return m
}

func TestPickerToggleAcrossTabsAndConfirm(t *testing.T) {
	m := loadedPicker(t)
	m = moveToTab(t, m, "TRANSFORM")

	// Items are sorted by name: Account Name, Lookup Region, Lowercase.
	m = send(t, m, key(" "))
	m = send(t, m, key("down"))
	m = send(t, m, key("down"))
	m = send(t, m, key("x"))

	m = moveToTab(t, m, "WORKFLOW")
	m = send(t, m, key(" "))
	m = moveToTab(t, m, "TRANSFORM")

	got := strings.Join(pickedValues(m), ",")
	// objectTypes order puts WORKFLOW before TRANSFORM.
	if want := "WORKFLOW:w1,TRANSFORM:t1,TRANSFORM:t2"; got != want {
		t.Fatalf("selections = %s, want %s", got, want)
	}

	m = send(t, m, key(" ")) // the cursor is still on Lowercase, so this clears it
	if got := strings.Join(pickedValues(m), ","); got != "WORKFLOW:w1,TRANSFORM:t1" {
		t.Fatalf("after untoggle selections = %s", got)
	}

	next, cmd := m.Update(key("enter"))
	m = next.(pickerModel)
	if !m.confirmed || m.cancelled || cmd == nil {
		t.Fatalf("confirmed=%v cancelled=%v cmd=%v", m.confirmed, m.cancelled, cmd)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("enter did not quit")
	}
}

func TestPickerSearchTypesSpaceAndQ(t *testing.T) {
	m := loadedPicker(t)
	m = moveToTab(t, m, "TRANSFORM")

	m = send(t, m, key("/"))
	if !m.tabs[m.active].list.SettingFilter() {
		t.Fatal("slash did not open the search box")
	}
	m = typeText(t, m, "lookup q")
	if m.cancelled {
		t.Fatal("q in the search box cancelled the picker")
	}
	if len(m.selected) != 0 {
		t.Fatal("space in the search box selected an item")
	}
	if got := m.tabs[m.active].list.FilterValue(); got != "lookup q" {
		t.Fatalf("filter = %q, want %q", got, "lookup q")
	}
}

func TestPickerSelectAllAppliesToFilteredItems(t *testing.T) {
	m := loadedPicker(t)
	m = moveToTab(t, m, "TRANSFORM")

	m = send(t, m, key("/"))
	m = typeText(t, m, "lo")
	m = send(t, m, key("enter")) // apply the filter, do not confirm
	if m.confirmed {
		t.Fatal("enter in the search box confirmed the picker")
	}
	if m.tabs[m.active].list.FilterState() != list.FilterApplied {
		t.Fatalf("filter state = %v, want applied", m.tabs[m.active].list.FilterState())
	}

	m = send(t, m, key("a"))
	got := strings.Join(pickedValues(m), ",")
	if want := "TRANSFORM:t3,TRANSFORM:t2"; got != want {
		t.Fatalf("selections = %s, want %s", got, want)
	}

	m = send(t, m, key("a")) // all shown are on, so this clears them
	if len(m.selected) != 0 {
		t.Fatalf("second select-all left %v", pickedValues(m))
	}

	m = send(t, m, key("esc")) // clears the filter
	if m.cancelled || m.tabs[m.active].list.FilterState() != list.Unfiltered {
		t.Fatalf("esc with a filter: cancelled=%v state=%v", m.cancelled, m.tabs[m.active].list.FilterState())
	}
	m = send(t, m, key("esc"))
	if !m.cancelled {
		t.Fatal("esc without a filter did not cancel")
	}
}

func TestPickerCancelKeys(t *testing.T) {
	for _, k := range []tea.KeyMsg{key("q"), {Type: tea.KeyCtrlC}} {
		m := loadedPicker(t)
		m = moveToTab(t, m, "TRANSFORM")
		m = send(t, m, key(" "))
		next, _ := m.Update(k)
		m = next.(pickerModel)
		if !m.cancelled || m.confirmed {
			t.Fatalf("%s: cancelled=%v confirmed=%v", k.String(), m.cancelled, m.confirmed)
		}
	}
}

func TestPickerFailedTabOnlyAffectsItsType(t *testing.T) {
	m := loadedPicker(t)

	m = moveToTab(t, m, "FORM_DEFINITION")
	view := m.View()
	if !strings.Contains(view, "Could not list forms: HTTP 403") {
		t.Fatalf("form tab view does not show the error:\n%s", view)
	}
	m = send(t, m, key(" ")) // no items, nothing happens
	if len(m.selected) != 0 {
		t.Fatal("space on a failed tab selected something")
	}

	m = moveToTab(t, m, "WIDGET")
	if !strings.Contains(m.View(), "Loading widgets") {
		t.Fatalf("widget tab is not loading:\n%s", m.View())
	}

	m = moveToTab(t, m, "TRANSFORM")
	if !strings.Contains(m.View(), "Account Name") {
		t.Fatalf("transform tab does not list items:\n%s", m.View())
	}
}

func TestPickerTabBarShowsCounts(t *testing.T) {
	m := loadedPicker(t)
	m = moveToTab(t, m, "TRANSFORM")
	m = send(t, m, key("a"))
	if !strings.Contains(m.View(), "Transforms (3)") {
		t.Fatalf("tab bar has no count:\n%s", m.View())
	}
}

func TestPickerInitLoadsEveryType(t *testing.T) {
	var (
		called   []string
		calledMu sync.Mutex
	)
	listers := map[string]objectLister{}
	for _, ot := range objectTypes {
		apiType := ot.APIType
		listers[apiType] = func(_ context.Context, _ client.Client, emit func([]listedObject)) (bool, error) {
			calledMu.Lock()
			called = append(called, apiType)
			calledMu.Unlock()
			emit([]listedObject{{ID: apiType + "-1", Name: "one"}})
			return false, nil
		}
	}
	m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, listers: listers, action: "add", source: "the tenant"})
	m = runCmd(t, m, m.Init(), 0)
	if len(called) != len(objectTypes) {
		t.Fatalf("called %v, want every type", called)
	}
	for _, tab := range m.tabs {
		if !tab.done || len(tab.list.Items()) != 1 {
			t.Fatalf("%s: done=%v items=%d", tab.ot.APIType, tab.done, len(tab.list.Items()))
		}
	}
}

func TestShouldRunPicker(t *testing.T) {
	cases := []struct {
		name                      string
		flag, haveFlags, terminal bool
		want                      bool
		wantErr                   bool
	}{
		{"flag in terminal", true, false, true, true, false},
		{"flag with object flags", true, true, true, true, false},
		{"flag without terminal", true, false, false, false, true},
		{"bare add in terminal", false, false, true, true, false},
		{"bare add without terminal", false, false, false, false, false},
		{"object flags in terminal", false, true, true, false, false},
	}
	for _, tc := range cases {
		got, err := shouldRunPicker(tc.flag, tc.haveFlags, tc.terminal)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("%s: got %v, %v; want %v, err=%v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestAddInteractiveWithoutTerminalFails(t *testing.T) {
	cmd := newAddCommand()
	cmd.SetArgs([]string{"--interactive"})
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--interactive needs a terminal") {
		t.Fatalf("err = %v, want the terminal error", err)
	}
}

func TestPickerShowsPagesAsTheyArrive(t *testing.T) {
	m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, action: "add", source: "the tenant"})
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = moveToTab(t, m, "TRANSFORM")

	view := m.View()
	if !strings.Contains(view, "Loading workflows, transforms") {
		t.Fatalf("no loading status before the first page:\n%s", view)
	}
	if strings.Count(view, "Loading") != 1 {
		t.Fatalf("the loading status shows more than once:\n%s", view)
	}

	m = send(t, m, objectsPageMsg{apiType: "TRANSFORM", objects: []listedObject{{ID: "t2", Name: "Mid"}}})
	view = m.View()
	if !strings.Contains(view, "Mid") || strings.Count(view, "Loading") != 1 {
		t.Fatalf("first page is not shown while loading, or the status shows twice:\n%s", view)
	}
	if !strings.Contains(view, "1 found so far") {
		t.Fatalf("status line has no running count:\n%s", view)
	}

	// The cursor is on Mid. A later page sorts in before it, and the cursor must stay on Mid.
	m = send(t, m, objectsPageMsg{apiType: "TRANSFORM", objects: []listedObject{{ID: "t1", Name: "Alpha"}, {ID: "t3", Name: "Zulu"}}})
	tab := m.tabs[m.active]
	if len(tab.list.Items()) != 3 {
		t.Fatalf("items = %d, want 3", len(tab.list.Items()))
	}
	if it := tab.list.SelectedItem().(pickerItem); it.obj.ID != "t2" {
		t.Fatalf("cursor moved to %s, want t2", it.obj.ID)
	}
	if first := tab.list.Items()[0].(pickerItem); first.obj.Name != "Alpha" {
		t.Fatalf("items are not sorted: first is %s", first.obj.Name)
	}

	// An object can be selected before its type finishes loading.
	m = send(t, m, key(" "))
	if got := strings.Join(pickedValues(m), ","); got != "TRANSFORM:t2" {
		t.Fatalf("selections = %s", got)
	}

	m = send(t, m, objectsPageMsg{apiType: "TRANSFORM", done: true})
	if strings.Contains(m.View(), "Loading workflows, transforms") {
		t.Fatalf("transforms still listed as loading after done:\n%s", m.View())
	}
	for _, ot := range objectTypes {
		if ot.APIType != "TRANSFORM" {
			m = send(t, m, objectsPageMsg{apiType: ot.APIType, done: true})
		}
	}
	if !strings.Contains(m.View(), "✓ Loaded 3 objects from the tenant") {
		t.Fatalf("no done status:\n%s", m.View())
	}
}

func TestPickerKeepsPagesBeforeAnError(t *testing.T) {
	m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, action: "add", source: "the tenant"})
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = moveToTab(t, m, "TRANSFORM")
	m = send(t, m, objectsPageMsg{apiType: "TRANSFORM", objects: []listedObject{{ID: "t1", Name: "Alpha"}}})
	m = send(t, m, objectsPageMsg{apiType: "TRANSFORM", done: true, err: errors.New("HTTP 500")})
	view := m.View()
	if !strings.Contains(view, "Alpha") || !strings.Contains(view, "Stopped after 1 transforms: HTTP 500") {
		t.Fatalf("view:\n%s", view)
	}
}

func TestPickerStreamsFromAPagedLister(t *testing.T) {
	release := make(chan struct{})
	listers := map[string]objectLister{}
	for _, ot := range objectTypes {
		listers[ot.APIType] = func(context.Context, client.Client, func([]listedObject)) (bool, error) { return false, nil }
	}
	listers["TRANSFORM"] = func(_ context.Context, _ client.Client, emit func([]listedObject)) (bool, error) {
		emit([]listedObject{{ID: "t1", Name: "First"}})
		<-release // the second page waits, like a slow request
		emit([]listedObject{{ID: "t2", Name: "Second"}})
		return false, nil
	}
	m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, listers: listers, action: "add", source: "the tenant"})

	cmd := m.loadCmd("TRANSFORM")
	first, ok := cmd().(objectsPageMsg)
	if !ok || len(first.objects) != 1 || first.done {
		t.Fatalf("first message = %+v, want one page that is not done", first)
	}
	next, nextCmd := m.Update(first)
	m = next.(pickerModel)
	if got := len(m.tabs[tabIndex(t, "TRANSFORM")].objects); got != 1 {
		t.Fatalf("objects after the first page = %d, want 1", got)
	}

	close(release)
	m = runCmd(t, m, nextCmd, 0)
	tab := m.tabs[tabIndex(t, "TRANSFORM")]
	if len(tab.objects) != 2 || !tab.done {
		t.Fatalf("objects=%d done=%v, want 2 and true", len(tab.objects), tab.done)
	}
}

func TestPickerViewFitsTheWindow(t *testing.T) {
	for _, size := range []struct{ w, h int }{{140, 40}, {80, 24}, {60, 15}} {
		m := newPickerModel(context.Background(), nil, pickerConfig{types: objectTypes, action: "add", source: "the tenant"})
		m = send(t, m, tea.WindowSizeMsg{Width: size.w, Height: size.h})
		var objects []listedObject
		for i := 0; i < 300; i++ {
			objects = append(objects, listedObject{
				ID:          fmt.Sprintf("id-%03d", i),
				Name:        fmt.Sprintf("Object %03d with a long name to fill the row", i),
				Description: "a description\nwith a second line, as workflow descriptions often have, " + strings.Repeat("and more words ", 12),
			})
		}
		m = send(t, m, objectsPageMsg{apiType: objectTypes[0].APIType, objects: objects})
		view := m.View()
		for i, line := range strings.Split(view, "\n") {
			if w := lipgloss.Width(line); w > size.w {
				t.Errorf("%dx%d: line %d is %d columns wide, wider than the window", size.w, size.h, i, w)
				break
			}
		}
		if got := lipgloss.Height(view); got > size.h {
			t.Errorf("%dx%d: view is %d lines, taller than the window, so the status line scrolls away", size.w, size.h, got)
		}
		if !strings.Contains(strings.Split(view, "\n")[1], "found so far") {
			t.Errorf("%dx%d: the status line is not the first line:\n%s", size.w, size.h, view)
		}
	}
}

// TestQuietInfoLogs covers the log level while the picker runs: Info is raised to Warn so a
// retry notice does not draw over the picker, and Debug from --debug is kept. Both are
// restored afterward.
func TestQuietInfoLogs(t *testing.T) {
	tests := []struct {
		level  log.Level
		during log.Level
	}{
		{log.InfoLevel, log.WarnLevel},
		{log.DebugLevel, log.DebugLevel},
		{log.WarnLevel, log.WarnLevel},
	}
	prev := log.GetLevel()
	t.Cleanup(func() { log.SetLevel(prev) })
	for _, tt := range tests {
		t.Run(tt.level.String(), func(t *testing.T) {
			log.SetLevel(tt.level)
			restore := quietInfoLogs()
			if got := log.GetLevel(); got != tt.during {
				t.Errorf("level while the picker runs = %v, want %v", got, tt.during)
			}
			restore()
			if got := log.GetLevel(); got != tt.level {
				t.Errorf("level after the picker = %v, want %v", got, tt.level)
			}
		})
	}
}
