// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/log"
	"github.com/charmbracelet/x/ansi"
	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"golang.org/x/term"
)

// The interactive picker for `add --interactive` and `remove --interactive`. One tab per
// object type, each a filterable list. Selections survive tab switches and filters. The
// picker returns []selection, so runAdd and runRemove handle a picked object like a flag value.

// pickerConfig is what differs between the add picker and the remove picker.
type pickerConfig struct {
	types   []objectType            // the tabs, in order
	listers map[string]objectLister // keyed by APIType
	action  string                  // the verb on the enter key, for example "add"
	source  string                  // where the objects come from, for example "the tenant"
}

// addPickerConfig lists every object type from the tenant.
func addPickerConfig() pickerConfig {
	return pickerConfig{types: objectTypes, listers: listerByAPIType, action: "add", source: "the tenant"}
}

var (
	pickerActiveTabStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("170")).Padding(0, 1)
	pickerInactiveTabStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Padding(0, 1)
	pickerDimStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	pickerCursorStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("170"))
	pickerErrorStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	pickerStatusStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("170"))
	pickerDoneStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	pickerFrameStyle       = lipgloss.NewStyle().Margin(1, 2)
)

// pickerChromeLines is the height of everything around the list: the status line, the tab
// bar, a blank line under each, the note line under the list, and the footer. It also counts
// one more line because list.View renders one line more than the height it is given. If the
// frame is taller than the terminal, the top lines scroll away, and the status line is the
// top line. TestPickerViewFitsTheWindow checks this.
const pickerChromeLines = 7

// pickerItem is one tenant object in a tab's list.
type pickerItem struct {
	apiType string
	obj     listedObject
}

func (i pickerItem) FilterValue() string { return i.obj.Name + " " + i.obj.ID }

func (i pickerItem) key() string { return selectionKey(i.apiType, i.obj.ID) }

func (i pickerItem) selection(ot objectType) selection {
	return selection{ot: ot, value: i.obj.ID, asset: i.obj.asset}
}

func selectionKey(apiType, id string) string { return apiType + "\x00" + id }

// pickerDelegate draws one row: cursor, check box, name, and id.
type pickerDelegate struct {
	selected map[string]pickedObject
}

func (d pickerDelegate) Height() int                         { return 1 }
func (d pickerDelegate) Spacing() int                        { return 0 }
func (d pickerDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d pickerDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(pickerItem)
	if !ok {
		return
	}
	box := "[ ]"
	if _, on := d.selected[it.key()]; on {
		box = "[x]"
	}
	cursor := "  "
	name := oneLine(it.obj.Name)
	if name == "" {
		name = it.obj.ID
	}
	line := fmt.Sprintf("%s %s", box, name)
	if index == m.Index() {
		cursor = pickerCursorStyle.Render("> ")
		line = pickerCursorStyle.Render(line)
	}
	detail := it.obj.ID
	if desc := oneLine(it.obj.Description); desc != "" && desc != it.obj.ID {
		detail = desc + " · " + it.obj.ID
	}
	row := cursor + line + "  " + pickerDimStyle.Render(detail)
	// A row must be exactly one line. The list sizes itself by rows, so a row that wraps
	// makes the frame taller than the terminal, and the top lines (the status line and the
	// tabs) scroll away.
	if width := m.Width(); width > 0 {
		row = ansi.Truncate(row, width, "…")
	}
	_, _ = fmt.Fprint(w, row)
}

// oneLine joins the lines of s with spaces, so a multi-line name or description fits on one row.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// pickedObject is one selected object, with the name kept for the summary line.
type pickedObject struct {
	sel  selection
	name string
}

type pickerTab struct {
	ot        objectType
	list      list.Model
	objects   []listedObject // every object received so far, sorted by name
	done      bool           // the lister finished, with or without an error
	err       error
	truncated bool
}

// objectsPageMsg carries one page from a lister, or the lister's end when done is set.
// next is the channel that the following pages come from.
type objectsPageMsg struct {
	apiType   string
	objects   []listedObject
	done      bool
	truncated bool
	err       error
	next      <-chan objectsPageMsg
}

type pickerModel struct {
	ctx       context.Context
	client    client.Client
	cfg       pickerConfig
	tabs      []pickerTab
	active    int
	selected  map[string]pickedObject
	confirmed bool
	cancelled bool
	width     int
	height    int
	spinner   spinner.Model
}

func newPickerModel(ctx context.Context, c client.Client, cfg pickerConfig) pickerModel {
	m := pickerModel{
		ctx:      ctx,
		client:   c,
		cfg:      cfg,
		selected: map[string]pickedObject{},
		width:    80,
		height:   24,
		spinner:  spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(pickerStatusStyle)),
	}
	delegate := pickerDelegate{selected: m.selected}
	for _, ot := range cfg.types {
		l := list.New(nil, delegate, m.width, m.height-pickerChromeLines)
		l.SetShowTitle(false)
		l.SetShowHelp(false)
		l.SetStatusBarItemName(strings.ToLower(typeLabel(ot)), strings.ToLower(typeLabel(ot))+"s")
		l.KeyMap.Quit.SetEnabled(false)
		l.KeyMap.ForceQuit.SetEnabled(false)
		m.tabs = append(m.tabs, pickerTab{ot: ot, list: l})
	}
	return m
}

// typeLabel is the tab name for an object type, for example "Transform".
func typeLabel(ot objectType) string {
	words := strings.Split(ot.primaryFlag(), "-")
	for i, w := range words {
		switch w {
		case "ui":
			words[i] = "UI"
		default:
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func (m pickerModel) Init() tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.tabs)+1)
	for _, tab := range m.tabs {
		cmds = append(cmds, m.loadCmd(tab.ot.APIType))
	}
	cmds = append(cmds, m.spinner.Tick)
	return tea.Batch(cmds...)
}

// loadCmd starts one lister in its own goroutine. The lister sends each page into a channel,
// and the command returns the first message. Each page message then asks for the next one,
// so the list fills in while the rest of the pages load.
func (m pickerModel) loadCmd(apiType string) tea.Cmd {
	lister := m.cfg.listers[apiType]
	ctx, c := m.ctx, m.client
	return func() tea.Msg {
		if lister == nil {
			return objectsPageMsg{apiType: apiType, done: true, err: fmt.Errorf("listing %s objects is not supported", apiType)}
		}
		ch := make(chan objectsPageMsg, 8)
		go func() {
			// Closing the channel ends a pending nextPage when the picker exits early.
			defer close(ch)
			send := func(msg objectsPageMsg) {
				select {
				case ch <- msg:
				case <-ctx.Done():
				}
			}
			truncated, err := lister(ctx, c, func(page []listedObject) {
				send(objectsPageMsg{apiType: apiType, objects: append([]listedObject(nil), page...)})
			})
			send(objectsPageMsg{apiType: apiType, done: true, truncated: truncated, err: err})
		}()
		return nextPage(ch)()
	}
}

// nextPage waits for the next message from a lister's channel.
func nextPage(ch <-chan objectsPageMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		msg.next = ch
		return msg
	}
}

// loading reports whether any lister is still running.
func (m pickerModel) loading() bool {
	for _, tab := range m.tabs {
		if !tab.done {
			return true
		}
	}
	return false
}

func (m pickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		h, v := pickerFrameStyle.GetFrameSize()
		m.width, m.height = msg.Width-h, msg.Height-v
		for i := range m.tabs {
			m.tabs[i].list.SetSize(m.width, max(m.height-pickerChromeLines, 3))
		}
		return m, nil

	case objectsPageMsg:
		return m.applyPage(msg)

	case spinner.TickMsg:
		// The spinner stops when the last lister finishes.
		if !m.loading() {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.cancelled = true
			return m, tea.Quit
		}
		// While the search box is open, every key goes to it, so space and "q" type text.
		if m.tabs[m.active].list.SettingFilter() {
			return m.updateActiveList(msg)
		}
		switch msg.String() {
		case "tab", "right":
			m.active = (m.active + 1) % len(m.tabs)
			return m, nil
		case "shift+tab", "left":
			m.active = (m.active - 1 + len(m.tabs)) % len(m.tabs)
			return m, nil
		case " ", "x":
			m.toggleCurrent()
			return m, nil
		case "a":
			m.toggleVisible()
			return m, nil
		case "enter":
			m.confirmed = true
			return m, tea.Quit
		case "esc":
			// esc first clears an applied filter, and only then leaves the picker.
			if m.tabs[m.active].list.FilterState() != list.Unfiltered {
				return m.updateActiveList(msg)
			}
			m.cancelled = true
			return m, tea.Quit
		case "q":
			m.cancelled = true
			return m, tea.Quit
		}
		return m.updateActiveList(msg)
	}

	// Other messages (for example the list's filter results) go to every list, because a
	// filter can finish after the user switches tabs.
	var cmds []tea.Cmd
	for i := range m.tabs {
		var cmd tea.Cmd
		m.tabs[i].list, cmd = m.tabs[i].list.Update(msg)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func (m pickerModel) updateActiveList(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.tabs[m.active].list, cmd = m.tabs[m.active].list.Update(msg)
	return m, cmd
}

// applyPage merges one page into its tab and asks for the next page.
func (m pickerModel) applyPage(msg objectsPageMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	if !msg.done && msg.next != nil {
		cmds = append(cmds, nextPage(msg.next))
	}
	for i := range m.tabs {
		tab := &m.tabs[i]
		if tab.ot.APIType != msg.apiType {
			continue
		}
		if len(msg.objects) > 0 {
			cmds = append(cmds, tab.addObjects(msg.objects))
		}
		if msg.done {
			tab.done, tab.err, tab.truncated = true, msg.err, msg.truncated
		}
		break
	}
	return m, tea.Batch(cmds...)
}

// addObjects adds objects to the tab in name order. The cursor stays on the object it was
// on, so new pages do not move it while the user reads the list.
func (t *pickerTab) addObjects(objects []listedObject) tea.Cmd {
	var current string
	if it, ok := t.list.SelectedItem().(pickerItem); ok {
		current = it.key()
	}

	t.objects = append(t.objects, objects...)
	sort.SliceStable(t.objects, func(a, b int) bool {
		return strings.ToLower(t.objects[a].Name) < strings.ToLower(t.objects[b].Name)
	})
	items := make([]list.Item, len(t.objects))
	keep := -1
	for j, o := range t.objects {
		it := pickerItem{apiType: t.ot.APIType, obj: o}
		items[j] = it
		if current != "" && it.key() == current {
			keep = j
		}
	}
	cmd := t.list.SetItems(items)
	// With a filter on, the list index counts only the matching items, so the cursor is
	// left where the filter puts it.
	if keep >= 0 && t.list.FilterState() == list.Unfiltered {
		t.list.Select(keep)
	}
	return cmd
}

func (m *pickerModel) toggleCurrent() {
	tab := &m.tabs[m.active]
	if it, ok := tab.list.SelectedItem().(pickerItem); ok {
		m.toggle(tab.ot, it)
	}
}

// toggleVisible selects every item the current filter shows. If all of them are already
// selected, it clears them instead.
func (m *pickerModel) toggleVisible() {
	tab := &m.tabs[m.active]
	visible := tab.list.VisibleItems()
	allOn := len(visible) > 0
	for _, item := range visible {
		if _, on := m.selected[item.(pickerItem).key()]; !on {
			allOn = false
			break
		}
	}
	for _, item := range visible {
		it := item.(pickerItem)
		if allOn {
			delete(m.selected, it.key())
		} else {
			m.selected[it.key()] = pickedObject{sel: it.selection(tab.ot), name: it.obj.Name}
		}
	}
}

func (m *pickerModel) toggle(ot objectType, it pickerItem) {
	if _, on := m.selected[it.key()]; on {
		delete(m.selected, it.key())
		return
	}
	m.selected[it.key()] = pickedObject{sel: it.selection(ot), name: it.obj.Name}
}

// countFor returns how many objects of one type are selected.
func (m pickerModel) countFor(apiType string) int {
	n := 0
	for _, p := range m.selected {
		if p.sel.ot.APIType == apiType {
			n++
		}
	}
	return n
}

func (m pickerModel) View() string {
	var b strings.Builder

	b.WriteString(m.fit(m.statusLine()))
	b.WriteString("\n\n")

	tabs := make([]string, len(m.tabs))
	for i, tab := range m.tabs {
		label := typeLabel(tab.ot) + "s"
		switch {
		case !tab.done:
			label += " …"
		case tab.err != nil:
			label += " !"
		}
		if n := m.countFor(tab.ot.APIType); n > 0 {
			label += fmt.Sprintf(" (%d)", n)
		}
		if i == m.active {
			tabs[i] = pickerActiveTabStyle.Render("[" + label + "]")
		} else {
			tabs[i] = pickerInactiveTabStyle.Render(label)
		}
	}
	b.WriteString(m.fit(lipgloss.JoinHorizontal(lipgloss.Top, tabs...)))
	b.WriteString("\n\n")

	tab := m.tabs[m.active]
	plural := strings.ToLower(typeLabel(tab.ot)) + "s"
	switch {
	case len(tab.objects) == 0 && !tab.done:
		// The status line above the tabs already says what is loading.
	case len(tab.objects) == 0 && tab.err != nil:
		b.WriteString(m.fit(pickerErrorStyle.Render("Could not list " + plural + ": " + oneLine(tab.err.Error()))))
	case len(tab.objects) == 0:
		b.WriteString(m.fit(pickerDimStyle.Render("No " + plural + " in " + m.cfg.source + ".")))
	default:
		b.WriteString(tab.list.View())
		b.WriteString("\n")
		switch {
		case !tab.done:
			// The status line above the tabs shows the loading progress.
		case tab.err != nil:
			b.WriteString(m.fit(pickerErrorStyle.Render(fmt.Sprintf("Stopped after %d %s: %s", len(tab.objects), plural, oneLine(tab.err.Error())))))
		case tab.truncated:
			b.WriteString(m.fit(pickerDimStyle.Render(fmt.Sprintf("Only the first %d are shown. Use flags to add others.", maxListedObjectsPerType))))
		}
	}

	b.WriteString("\n" + m.fit(pickerDimStyle.Render(fmt.Sprintf(
		"tab/←→ type · / search · space select · a select all shown · enter %s %d · esc/q cancel",
		m.cfg.action, len(m.selected)))))
	return pickerFrameStyle.Render(b.String())
}

// fit cuts one line to the window width. A line that wraps makes the frame taller than the
// terminal, and then the top lines scroll away.
func (m pickerModel) fit(line string) string {
	if m.width <= 0 {
		return line
	}
	return ansi.Truncate(line, m.width, "…")
}

// statusLine says what is still loading, or how much loaded once every lister is done.
func (m pickerModel) statusLine() string {
	var loading []string
	total, failed := 0, 0
	for _, tab := range m.tabs {
		total += len(tab.objects)
		if !tab.done {
			loading = append(loading, strings.ToLower(typeLabel(tab.ot))+"s")
		} else if tab.err != nil {
			failed++
		}
	}
	if len(loading) > 0 {
		line := m.spinner.View() + " " + pickerStatusStyle.Render(fmt.Sprintf(
			"Loading %s from %s · %d found so far", strings.Join(loading, ", "), m.cfg.source, total))
		// In a narrow window, a short form keeps the count visible.
		if m.width > 0 && lipgloss.Width(line) > m.width {
			line = m.spinner.View() + " " + pickerStatusStyle.Render(fmt.Sprintf(
				"Loading %d of %d types · %d found so far", len(loading), len(m.tabs), total))
		}
		return line
	}
	line := pickerDoneStyle.Render(fmt.Sprintf("✓ Loaded %d objects from %s", total, m.cfg.source))
	if failed > 0 {
		line += pickerErrorStyle.Render(fmt.Sprintf(" · %d type(s) could not be listed", failed))
	}
	return line
}

// selections returns the picked objects in tab order, then by name.
func (m pickerModel) selections() []pickedObject {
	order := make(map[string]int, len(m.cfg.types))
	for i, ot := range m.cfg.types {
		order[ot.APIType] = i
	}
	picked := make([]pickedObject, 0, len(m.selected))
	for _, p := range m.selected {
		picked = append(picked, p)
	}
	sort.Slice(picked, func(a, b int) bool {
		oa, ob := order[picked[a].sel.ot.APIType], order[picked[b].sel.ot.APIType]
		if oa != ob {
			return oa < ob
		}
		if picked[a].name != picked[b].name {
			return picked[a].name < picked[b].name
		}
		return picked[a].sel.value < picked[b].sel.value
	})
	return picked
}

// pickObjects runs the picker and returns the selected objects. A cancel or an empty
// confirmation returns nil.
func pickObjects(ctx context.Context, c client.Client, cfg pickerConfig, in io.Reader, out io.Writer) ([]selection, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Bubble Tea restores the terminal when it exits normally. Restoring the saved state
	// here as well keeps the output after the picker readable if anything else changed the
	// terminal mode while the picker ran.
	restore := restoreTerminalAfter(in)
	defer restore()

	askTerminalBeforePicker()
	restoreLogs := quietInfoLogs()
	defer restoreLogs()

	program := tea.NewProgram(newPickerModel(ctx, c, cfg),
		tea.WithAltScreen(), tea.WithInput(in), tea.WithOutput(out), tea.WithContext(ctx))
	final, err := program.Run()
	restore()
	if err != nil {
		return nil, fmt.Errorf("running the interactive picker: %w", err)
	}
	m, ok := final.(pickerModel)
	if !ok || !m.confirmed {
		return nil, nil
	}

	picked := m.selections()
	selections := make([]selection, 0, len(picked))
	for _, p := range picked {
		name := p.name
		if name == "" {
			name = p.sel.value
		}
		_, _ = fmt.Fprintf(out, "Selected %s %q (%s)\n", p.sel.ot.APIType, name, p.sel.value)
		selections = append(selections, p.sel)
	}
	return selections, nil
}

// restoreTerminalAfter saves the terminal state of in and returns a function that puts it
// back. The function is safe to call more than once. For input that is not a terminal it
// does nothing.
func restoreTerminalAfter(in io.Reader) func() {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return func() {}
	}
	state, err := term.GetState(int(f.Fd()))
	if err != nil {
		return func() {}
	}
	return func() { _ = term.Restore(int(f.Fd()), state) }
}

// quietInfoLogs raises the log level from Info to Warn and returns a function that puts it
// back. Info lines, such as the client's notice that it is waiting before a retry, would be
// drawn over the picker's screen, which already shows that a list is still loading. A Debug
// level set with --debug is kept.
func quietInfoLogs() func() {
	prev := log.GetLevel()
	if prev != log.InfoLevel {
		return func() {}
	}
	log.SetLevel(log.WarnLevel)
	return func() { log.SetLevel(prev) }
}

// askTerminalBeforePicker sends the terminal queries that would otherwise happen while the
// picker runs, and lets the libraries cache the answers.
//
// lipgloss and charmbracelet/log ask the terminal for its colors the first time they need
// them. Once the picker runs, Bubble Tea reads every byte the terminal sends, so it takes the
// reply. The library that asked then waits, and Bubble Tea reads the reply as key presses, so
// a "/" in the reply opens the search box. The worst case is the default logger: the first
// log call inside a token lookup builds it, its query never gets the reply, and the lookup
// holds the client's token lock forever, so no list ever finishes loading.
//
// Before the picker starts, nothing else reads the terminal, so these queries get clean replies.
func askTerminalBeforePicker() {
	_ = lipgloss.HasDarkBackground() // the list styles use adaptive colors
	_ = log.Default()                // the logger used by config and client code
}
