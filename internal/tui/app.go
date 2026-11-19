// Package tui is the interactive settings editor built on Bubble Tea, Bubbles,
// Lip Gloss and Huh.
package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jorden-parker/claude-config-cli/internal/match"
	"github.com/jorden-parker/claude-config-cli/internal/mcp"
	"github.com/jorden-parker/claude-config-cli/internal/perm"
	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/statusline"
	"github.com/jorden-parker/claude-config-cli/internal/store"
	"github.com/jorden-parker/claude-config-cli/internal/value"
)

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

type mode int

const (
	modeBrowse mode = iota
	modeEdit
	modeConfirmUnset
	modeHelp
	modePalette
	modeScope
	modeActivating // checking the status line renderer before turning it on
)

// editChrome is the rows around the edit form: padding plus its heading.
const editChrome = 10

type item struct {
	header  bool   // section heading row; never selected
	section string // heading text
	group   bool   // has nested keys; enter opens it
	nSet    int    // nested keys with a value, for group rows
	name    string // label shown in the list: the last part of the key
	parent  string // parent path, shown next to search results
	st      *schema.Setting
	val     string // value in effect, compact JSON; empty when unset
	scope   string // file the value (or the tool's deny rule) comes from
	tool    bool
	off     bool     // tool is disabled by a deny rule in some file
	diet    *dietRow // checklist row; nil for every other row
	mcp     *mcp.Server
}

// label is the text shown for the row: its short name, or the full key.
func (i item) label() string {
	if i.name != "" {
		return i.name
	}
	return i.st.Key
}

// FilterValue packs the fields the search ranks; see rankFilter.
func (i item) FilterValue() string {
	if i.header {
		return ""
	}
	return match.Join(match.Fields{Name: i.label(), Key: i.st.Key, Section: i.st.Section, Desc: i.st.Desc})
}

type keymap struct {
	edit, cycle, unset, scope, docs, quit, reload, sectionNext, sectionPrev, help, esc, back key.Binding
}

var keys = keymap{
	edit:        key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "edit")),
	unset:       key.NewBinding(key.WithKeys("u", "delete"), key.WithHelp("u", "remove")),
	back:        key.NewBinding(key.WithKeys("esc", "backspace", "left"), key.WithHelp("esc", "back")),
	cycle:       key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next value")),
	scope:       key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "target file")),
	docs:        key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "open docs")),
	quit:        key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
	reload:      key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "reload files")),
	sectionNext: key.NewBinding(key.WithKeys("]"), key.WithHelp("[/]", "section")),
	sectionPrev: key.NewBinding(key.WithKeys("[")),
	help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "all keys")),
	esc:         key.NewBinding(key.WithKeys("esc")),
}

type model struct {
	cwd    string
	sch    *schema.Schema
	stale  bool // the catalogue is older than schema.StaleAfter
	files  map[store.Scope]*store.File
	errs   map[store.Scope]error
	scope  store.Scope
	mode   mode
	isDark bool
	st     styles

	width, height int
	list          list.Model
	doc           viewport.Model
	sections      []string // panes in the sidebar, in reference order
	sec           int      // open section
	sideFocus     bool     // the sidebar has the keyboard
	edit          *editState
	status        string
	statusErr     bool
	palette       *huh.Form
	destination   int
	details       bool
	scopeChoice   store.Scope
	guideOffset   int

	path       []string // open group in the Settings pane, e.g. [sandbox network]
	searching  bool     // Settings list holds every key while a filter is active
	searchFrom searchOrigin
	parentSet  map[string]bool
	synthetic  map[string]*schema.Setting
	sl         statusState

	mouseOn  bool      // mouse reporting is on; m toggles it, CCFG_NO_MOUSE=1 starts it off
	hits     hitMap    // pane rectangles from the last View, for mouse hit tests
	footHits []footHit // footer hints from the last View
}

// Run starts the interactive editor.
func Run(cwd string) error {
	m := newModel(cwd)
	_, err := tea.NewProgram(m).Run()
	return err
}

func newModel(cwd string) *model {
	m := &model{cwd: cwd, sch: schema.Load(), scope: store.ScopeUser, isDark: true}
	m.stale = m.sch.Stale(time.Now())
	m.mouseOn = mouseOnFromEnv()
	m.st = newStyles(true)
	m.reload()
	m.sections = append([]string(nil), m.sch.Sections()...)
	m.sections = append(m.sections, envSection, statusSection, dietSection, profileSection)
	if !contains(m.sections, toolsSection) {
		m.sections = append(m.sections, toolsSection)
	}
	m.list = m.newList(m.items(), "setting", "settings")
	m.skipHeader(1)
	m.applyStyles()
	m.doc = viewport.New()
	m.refreshDoc()
	return m
}

func (m *model) newList(items []list.Item, singular, plural string) list.Model {
	l := list.New(items, rowDelegate{m.st}, 40, 20)
	l.SetShowHelp(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetStatusBarItemName(singular, plural)
	l.KeyMap.Quit.SetEnabled(false)
	l.KeyMap.ShowFullHelp.SetEnabled(false)
	l.KeyMap.CloseFullHelp.SetEnabled(false)
	l.FilterInput.Prompt = "/ "
	l.Filter = rankFilter
	return l
}

// applyStyles pushes the current palette into both lists; called again when
// the terminal reports whether its background is light or dark.
func (m *model) applyStyles() {
	for _, l := range []*list.Model{&m.list} {
		l.SetDelegate(rowDelegate{m.st})
		ls := list.DefaultStyles(m.isDark)
		ls.TitleBar = lipgloss.NewStyle().Padding(0, 0, 1, 0)
		ls.Title = lipgloss.NewStyle()
		ls.NoItems = m.st.subtle.PaddingLeft(2)
		ls.Filter.Focused.Prompt = m.st.accent.Bold(true)
		ls.Filter.Blurred.Prompt = m.st.subtle
		ls.Filter.Cursor.Color = m.st.p.accent
		l.Styles = ls
		l.FilterInput.SetStyles(ls.Filter)
	}
	m.list.Title = m.paneTitle()
}

// paneTitle names the open section, and the open group inside it.
func (m *model) paneTitle() string {
	if m.searching {
		return m.st.tabOn.Render("Search all settings")
	}
	if m.section() == envSection {
		return m.st.ok.Render("✿ Environment")
	}
	if len(m.path) == 0 {
		return m.st.tabOn.Render(m.section())
	}
	return m.st.tabOn.Render(shortName(m.section())) + m.st.subtle.Render(" › ") + m.st.title.Render(m.breadcrumb())
}

func (m *model) reload() {
	m.files, m.errs = store.OpenAll(m.cwd)
	m.sl.cfg = nil
	m.statusSync()
}

// items rebuilds the Settings rows so each shows the live value.
func (m *model) items() []list.Item {
	if m.searching {
		return m.searchItems()
	}
	return m.levelItems()
}

func (m *model) toolItems() []list.Item {
	var out []list.Item
	for i := range toolSettings {
		st := &toolSettings[i]
		it := item{st: st, tool: true, name: st.Key}
		if sc := m.toolDeniedIn(st); sc != "" {
			it.off, it.scope = true, string(sc)
		}
		out = append(out, it)
	}
	return out
}

// effective returns the highest-precedence value set for a key.
func (m *model) effective(st *schema.Setting) (any, store.Scope) {
	order := []store.Scope{store.ScopeManaged, store.ScopeLocal, store.ScopeProject, store.ScopeUser}
	if st.Global {
		order = []store.Scope{store.ScopeGlobal}
	}
	for _, sc := range order {
		if f := m.files[sc]; f != nil {
			if v, ok := f.Get(st.Key); ok {
				return v, sc
			}
		}
	}
	return nil, ""
}

func (m *model) activeList() *list.Model { return &m.list }

func (m *model) selected() *schema.Setting {
	if it, ok := m.activeList().SelectedItem().(item); ok {
		return it.st
	}
	return nil
}

// editableFile returns a scope's file for editing. It refuses, with a status
// message, a file that failed to load, so an edit cannot replace its contents.
func (m *model) editableFile(sc store.Scope) (*store.File, bool) {
	if err := m.errs[sc]; err != nil {
		m.setStatus("Can't edit a settings file that failed to load: "+err.Error(), true)
		return nil, false
	}
	f := m.files[sc]
	if f == nil {
		m.setStatus("Can't edit a settings file that isn't loaded.", true)
		return nil, false
	}
	return f, true
}

func (m *model) rewrite(sc store.Scope, change func(f *store.File) error) (*store.File, bool) {
	loaded, ok := m.editableFile(sc)
	if !ok {
		return nil, false
	}
	f, err := loaded.Reread()
	if err != nil {
		m.setStatus("Can't read "+tildify(loaded.Path)+": "+err.Error(), true)
		return nil, false
	}
	if err := change(f); err != nil {
		m.setStatus(err.Error(), true)
		return nil, false
	}
	if err := f.Save(); err != nil {
		m.setStatus("Save failed: "+err.Error(), true)
		return nil, false
	}
	m.files[sc] = f
	return f, true
}

func (m *model) targetScope(st *schema.Setting) store.Scope {
	if st != nil && st.Global {
		return store.ScopeGlobal
	}
	return m.scope
}

func (m *model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.statusPreview(false)) }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case paneMsg:
		updated, cmd := m.list.Update(msg.msg)
		m.list = updated
		m.refreshDoc()
		return m, paneCommand(cmd)
	case statusPreviewMsg:
		m.statusPreviewDone(msg)
		return m, nil
	case statusActivateMsg:
		return m, m.statusActivated(msg)
	case tea.BackgroundColorMsg:
		m.isDark = msg.IsDark()
		m.st = newStyles(m.isDark)
		m.applyStyles()
		m.refreshDoc()
		return m, nil
	case tea.MouseMsg:
		return m, m.handleMouse(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		if m.palette != nil {
			m.palette.WithWidth(max(1, m.dialogWidth()-4)).WithHeight(max(1, m.height-editChrome))
		}
		if m.edit != nil {
			m.edit.form = m.edit.form.WithWidth(max(1, m.dialogWidth()-4)).WithHeight(max(1, m.height-editChrome))
		}
		return m, nil
	}

	switch m.mode {
	case modeActivating:
		return m, m.updateActivating(msg)
	case modePalette, modeScope:
		return m.updatePalette(msg)
	case modeEdit:
		return m.updateEdit(msg)
	case modeHelp:
		if k, ok := msg.(tea.KeyPressMsg); ok {
			switch k.String() {
			case "down", "j", "pgdown":
				m.guideOffset++
			case "up", "k", "pgup":
				m.guideOffset = max(0, m.guideOffset-1)
			default:
				m.mode = modeBrowse
			}
		}
		return m, nil
	case modeConfirmUnset:
		if k, ok := msg.(tea.KeyPressMsg); ok {
			m.mode = modeBrowse
			switch k.String() {
			case "y", "Y", "enter":
				return m, m.doUnset()
			}
			m.setStatus("Kept "+m.selected().Key+". Nothing removed.", false)
		}
		return m, nil
	}
	return m.updateBrowse(msg)
}

func (m *model) updateBrowse(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, isKey := msg.(tea.KeyPressMsg)
	if isKey && !m.list.SettingFilter() {
		switch {
		case k.String() == "S":
			return m, m.openScopePicker()
		case k.String() == "ctrl+d":
			m.details = !m.details
			m.layout()
			return m, nil
		case k.String() == "ctrl+k":
			return m, m.openPalette()
		case k.String() == "m":
			m.toggleMouse()
			return m, nil
		case key.Matches(k, keys.quit):
			return m, tea.Quit
		case key.Matches(k, keys.help):
			m.mode = modeHelp
			m.guideOffset = 0
			return m, nil
		case key.Matches(k, keys.scope):
			m.cycleScope()
			return m, m.afterWrite()
		case key.Matches(k, keys.reload):
			m.reload()
			m.setStatus("Reloaded settings files. Fresh off the workbench.", false)
			return m, m.afterWrite()
		case key.Matches(k, keys.sectionNext), key.Matches(k, keys.sectionPrev):
			if k.String() == "]" {
				return m, m.setSection(m.sec + 1)
			}
			return m, m.setSection(m.sec - 1)
		case k.String() == "pgdown", k.String() == "pgup":
			if k.String() == "pgdown" {
				m.doc.HalfPageDown()
			} else {
				m.doc.HalfPageUp()
			}
			return m, nil
		}
	}
	if isKey && m.sideFocus {
		return m.updateSidebar(k)
	}
	if isKey && !m.list.SettingFilter() {
		if cmd, ok := m.statusKey(k); ok {
			return m, cmd
		}
	}
	if isKey && !m.list.SettingFilter() {
		switch {
		case key.Matches(k, keys.back) && m.details:
			m.details = false
			m.layout()
			return m, nil
		case key.Matches(k, keys.back) && len(m.path) > 0 && !m.list.IsFiltered():
			return m, m.back()
		case k.String() == "left" && !m.list.IsFiltered():
			m.sideFocus = true
			return m, nil
		case key.Matches(k, keys.esc) && !m.list.IsFiltered():
			m.status = ""
			return m, nil
		case k.String() == "right" && m.searching && m.list.IsFiltered() && !m.onGroup():
			if st := m.selected(); st != nil {
				m.searching = false
				m.list.ResetFilter()
				m.reveal(st.Key)
				m.setStatus("Here it lives: "+st.Key+" in "+shortName(m.section())+".", false)
			}
			return m, nil
		case key.Matches(k, keys.edit) && m.onGroup(), key.Matches(k, keys.cycle) && m.onGroup(), k.String() == "right" && m.onGroup():
			return m, m.openGroup()
		case key.Matches(k, keys.unset) && m.onGroup():
			it, _ := m.selectedItem()
			m.setStatus(fmt.Sprintf("Open %s with enter to remove its settings one at a time.", it.name), false)
			return m, nil
		case key.Matches(k, m.list.KeyMap.Filter) && !m.searching && m.section() != statusSection:
			m.startSearch()
		case key.Matches(k, keys.edit):
			return m, m.startEdit()
		case key.Matches(k, keys.cycle):
			return m, m.cycleValue()
		case key.Matches(k, keys.unset):
			st := m.selected()
			if toolName(st) != "" {
				m.setStatus("Tools are turned on and off with tab. Nothing to remove.", false)
				return m, nil
			}
			if isMCPServer(st) {
				m.setStatus("MCP servers are turned on and off with tab. Nothing to remove.", false)
				return m, nil
			}
			if isStatus(st) {
				m.setStatus("Status line rows change with tab. Nothing to remove.", false)
				return m, nil
			}
			if isDiet(st) && !isDietTrap(st) {
				m.setStatus("Context diet rows change with enter. Nothing to remove.", false)
				return m, nil
			}
			if isProfile(st) {
				return m, m.profileUninstall()
			}
			if st == nil {
				return m, nil
			}
			f := m.files[m.targetScope(st)]
			if _, ok := f.Get(st.Key); !ok {
				m.setStatus(fmt.Sprintf("%s is not set in the %s file. Nothing to remove.", st.Key, m.targetScope(st)), true)
				return m, nil
			}
			m.mode = modeConfirmUnset
			return m, nil
		case key.Matches(k, keys.docs):
			if st := m.selected(); st != nil {
				url := st.DocURL()
				if isEnv(st) {
					url = "https://code.claude.com/docs/en/env-vars"
				}
				if toolName(st) != "" {
					url = "https://code.claude.com/docs/en/tools-reference"
				}
				if isMCPServer(st) {
					url = mcpDocURL
				}
				if isStatus(st) {
					url = statusline.DocURL
				}
				if isDiet(st) {
					url = m.dietURL()
				}
				if profileDefault, isFound := m.selectedProfileDefault(); isFound {
					url = profileDefault.DocURL
				}
				openURL(url)
				m.setStatus("Opened docs in your browser: "+url, false)
			}
			return m, nil
		}
	}
	before, beforeIdx := m.selected(), m.list.Index()
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	if m.searching && m.list.FilterState() == list.Unfiltered {
		return m, tea.Batch(paneCommand(cmd), m.endSearch())
	}
	dir := 1
	if m.list.Index() < beforeIdx {
		dir = -1
	}
	m.skipHeader(dir)
	if m.selected() != before {
		m.refreshDoc()
	}
	return m, paneCommand(cmd)
}

// updateSidebar moves between sections; the list beside it follows.
func (m *model) updateSidebar(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		return m, m.setSection(m.sec - 1)
	case "down", "j":
		return m, m.setSection(m.sec + 1)
	case "home", "g":
		return m, m.setSection(0)
	case "end", "G":
		return m, m.setSection(len(m.sections) - 1)
	case "right", "l", "enter", "tab":
		m.sideFocus = false
	case "/":
		m.sideFocus = false
		m.startSearch()
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(k)
		return m, paneCommand(cmd)
	case "esc":
		m.status = ""
	}
	return m, nil
}

type paneMsg struct{ msg tea.Msg }

func paneCommand(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			commands := make([]tea.Cmd, len(batch))
			for i, c := range batch {
				commands[i] = paneCommand(c)
			}
			return tea.BatchMsg(commands)
		}
		return paneMsg{msg: msg}
	}
}

func (m *model) updateEdit(msg tea.Msg) (tea.Model, tea.Cmd) {
	f, cmd := m.edit.form.Update(msg)
	if form, ok := f.(*huh.Form); ok {
		m.edit.form = form
	}
	switch m.edit.form.State {
	case huh.StateAborted:
		m.mode = modeBrowse
		m.edit = nil
		m.setStatus("Edit cancelled. Nothing saved. Back to the drawing board.", false)
	case huh.StateCompleted:
		v, err := m.edit.result()
		st := m.edit.st
		m.mode = modeBrowse
		m.edit = nil
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		if isEnv(st) {
			return m, m.saveEnv(st, v, false)
		}
		return m, m.saveValue(st, m.targetScope(st), v)
	}
	return m, cmd
}

// saveValue stores v under st.Key in f and saves. A permission rule list
// also drops the rules in the other two lists that would contradict it.
func (m *model) saveValue(st *schema.Setting, sc store.Scope, v any) tea.Cmd {
	var removed map[string][]string
	f, ok := m.rewrite(sc, func(f *store.File) error {
		if rules, isRules := v.([]string); isRules && perm.IsList(st.Key) {
			var err error
			removed, err = perm.Reconcile(f, st.Key, rules)
			v, _ = f.Get(st.Key)
			return err
		}
		return f.Set(st.Key, v)
	})
	if !ok {
		return nil
	}
	msg := fmt.Sprintf("Saved %s = %s in %s", st.Key, short(store.Format(v), 40), tildify(f.Path))
	if note := perm.Describe(removed); note != "" {
		msg += "; " + note
	}
	m.setStatus(msg, false)
	return m.afterWrite()
}

func (m *model) startEdit() tea.Cmd {
	st := m.selected()
	if st == nil {
		return nil
	}
	if isDiet(st) {
		return m.dietAct()
	}
	if isProfile(st) {
		return m.profileInstall()
	}
	if it, ok := m.selectedItem(); ok && it.mcp != nil {
		return m.toggleMCP(it)
	}
	if toolName(st) != "" {
		return m.toggleTool(st)
	}
	if isStatus(st) {
		return m.statusAct(st)
	}
	return m.editSetting(st)
}

func (m *model) editSetting(st *schema.Setting) tea.Cmd {
	sc := m.targetScope(st)
	if !store.Allowed(st, sc) {
		m.setStatus(notReadHere(st, sc), true)
		return nil
	}
	f, ok := m.editableFile(sc)
	if !ok {
		return nil
	}
	cur, _ := f.Get(st.Key)
	m.edit = newEdit(st, cur, m.sch, max(1, m.dialogWidth()-4), max(1, m.height-editChrome), m.isDark)
	m.mode = modeEdit
	return m.edit.form.Init()
}

// cycleValue sets a single-value setting to its next option and saves it.
// Settings without a fixed option list open the editor instead; settings that
// hold several values (arrays, maps, JSON) are left to enter.
func (m *model) cycleValue() tea.Cmd {
	st := m.selected()
	if st == nil {
		return nil
	}
	if isDiet(st) {
		return m.dietAct()
	}
	if isProfile(st) {
		return m.profileInstall()
	}
	if it, ok := m.selectedItem(); ok && it.mcp != nil {
		return m.toggleMCP(it)
	}
	if toolName(st) != "" {
		return m.toggleTool(st)
	}
	if isStatus(st) {
		return m.statusAct(st)
	}
	var opts []string
	switch st.Kind {
	case schema.KindBool:
		opts = []string{"true", "false"}
	case schema.KindEnum, schema.KindEnumOrString:
		opts = st.Options
	default:
		return m.startEdit()
	}
	if len(opts) == 0 {
		return m.startEdit()
	}
	sc := m.targetScope(st)
	if !store.Allowed(st, sc) {
		m.setStatus(notReadHere(st, sc), true)
		return nil
	}
	f, ok := m.editableFile(sc)
	if !ok {
		return nil
	}
	next := opts[0]
	if cur, ok := f.Get(st.Key); ok {
		for i, o := range opts {
			if o == fmt.Sprint(cur) {
				next = opts[(i+1)%len(opts)]
				break
			}
		}
	}
	v, err := value.Parse(st, next)
	if err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	if isEnv(st) {
		return m.saveEnv(st, v, false)
	}
	saved, ok := m.rewrite(sc, func(f *store.File) error { return f.Set(st.Key, v) })
	if !ok {
		return nil
	}
	m.setStatus(fmt.Sprintf("Saved %s = %s in %s", st.Key, short(store.Format(v), 40), tildify(saved.Path)), false)
	return m.afterWrite()
}

func (m *model) doUnset() tea.Cmd {
	st := m.selected()
	if st == nil {
		return nil
	}
	if isEnv(st) {
		return m.saveEnv(st, nil, true)
	}
	f, ok := m.rewrite(m.targetScope(st), func(f *store.File) error {
		f.Unset(st.Key)
		return nil
	})
	if !ok {
		return nil
	}
	m.setStatus(fmt.Sprintf("Removed %s from %s", st.Key, tildify(f.Path)), false)
	return m.afterWrite()
}

func (m *model) afterWrite() tea.Cmd {
	m.statusSync()
	idx := m.list.Index()
	m.list.Title = m.paneTitle()
	cmd := m.list.SetItems(m.items())
	m.list.Select(idx)
	m.refreshDoc()
	return tea.Batch(paneCommand(cmd), m.statusPreview(false))
}

func (m *model) cycleScope() {
	order := []store.Scope{store.ScopeUser, store.ScopeProject, store.ScopeLocal}
	for i, sc := range order {
		if sc == m.scope {
			m.scope = order[(i+1)%len(order)]
			return
		}
	}
	m.scope = store.ScopeUser
}

func (m *model) setStatus(s string, isErr bool) { m.status, m.statusErr = s, isErr }

// Three columns: sections, the open section's keys, then details.
func (m *model) sideWidth() int {
	if m.width >= 100 {
		return 24
	}
	return 20
}

func (m *model) listWidth() int {
	if m.width < 100 {
		if m.width < 60 {
			return m.width
		}
		return m.width - m.sideWidth()
	}
	return min(60, max(30, (m.width-m.sideWidth())/2))
}

// Rows outside the panes: header, status line, key hints.
const chromeRows = 5

func (m *model) layout() {
	if m.width == 0 {
		return
	}
	lw := m.listWidth()
	inner := max(1, m.height-chromeRows-2) // minus pane borders
	m.list.SetSize(lw-4, max(1, inner-1))  // minus the position line
	dw := m.width - m.sideWidth() - lw - 4
	if m.width < 100 || m.details {
		dw = m.width - 4
	}
	m.doc.SetWidth(max(1, dw))
	m.doc.SetHeight(inner)
	m.refreshDoc()
}

func (m *model) refreshDoc() {
	st := m.selected()
	if st == nil {
		m.doc.SetContent(m.st.subtle.Width(max(1, m.doc.Width())).Render("No treasures found. Nothing matches the filter. Press esc to clear it."))
		return
	}
	w := m.doc.Width()
	if w < 20 {
		w = 60
	}
	if isEnv(st) {
		m.doc.SetContent(m.envDoc(st, w))
		m.doc.GotoTop()
		return
	}
	if isStatus(st) {
		m.doc.SetContent(m.statusDoc(st, w))
		m.doc.GotoTop()
		return
	}
	if isDiet(st) {
		m.doc.SetContent(m.dietDoc(w))
		m.doc.GotoTop()
		return
	}
	if isProfile(st) {
		m.doc.SetContent(m.profileDoc(w))
		m.doc.GotoTop()
		return
	}
	if it, _ := m.selectedItem(); it.mcp != nil {
		m.doc.SetContent(lipgloss.NewStyle().Width(w).Render(m.mcpDoc(it, w)))
		m.doc.GotoTop()
		return
	}
	if toolName(st) != "" {
		m.doc.SetContent(lipgloss.NewStyle().Width(w).Render(m.toolDoc(st, w)))
		m.doc.GotoTop()
		return
	}
	if it, _ := m.selectedItem(); it.group {
		m.doc.SetContent(m.groupDoc(it, w))
		m.doc.GotoTop()
		return
	}
	head := m.st.title.Render(st.Key[strings.LastIndex(st.Key, ".")+1:]) + "\n"
	if i := strings.LastIndex(st.Key, "."); i >= 0 {
		head += m.st.subtle.Render("in "+strings.ReplaceAll(st.Key[:i], ".", " › ")+"  "+string(st.Kind)) + "\n"
	} else {
		head += m.st.subtle.Render(st.Section+"  "+string(st.Kind)) + "\n"
	}
	m.doc.SetContent(head + "\n" + docDescription(m.st, st, w) + m.ladder(st, w) + "\n" + docMetadata(m.st, st, w))
	m.doc.GotoTop()
}

// ladder lists every file that can hold the key, highest precedence first,
// and marks the one in effect and the one edits go to.
func (m *model) ladder(st *schema.Setting, w int) string {
	s := m.st
	order := []store.Scope{store.ScopeManaged, store.ScopeLocal, store.ScopeProject, store.ScopeUser}
	if st.Global {
		order = []store.Scope{store.ScopeGlobal}
	}
	target := m.targetScope(st)
	var b strings.Builder
	b.WriteString(s.label.Render("Where it's set") + "  " + s.subtle.Render("higher rows win") + "\n")
	won := false
	for _, sc := range order {
		f := m.files[sc]
		v, ok := any(nil), false
		if f != nil {
			v, ok = f.Get(st.Key)
		}
		tag := ""
		switch {
		case sc == target:
			tag = s.accent.Render("◂ target file")
		case sc == store.ScopeManaged:
			tag = s.subtle.Render("read-only")
		}
		room := max(4, w-12-lipgloss.Width(tag)-2)
		var marker, val string
		switch {
		case ok && !won:
			won = true
			marker, val = s.set.Render("● "), s.set.Render(short(store.Format(v), room))
		case ok:
			marker, val = s.subtle.Render("○ "), s.subtle.Strikethrough(true).Render(short(store.Format(v), room))
		default:
			marker, val = "  ", s.faint.Render("–")
		}
		name := s.value.Render(fmt.Sprintf("%-9s", sc))
		if sc == target {
			name = s.accent.Bold(true).Render(fmt.Sprintf("%-9s", sc))
		}
		line := marker + name + " " + val
		if tag != "" {
			line += strings.Repeat(" ", max(2, w-lipgloss.Width(line)-lipgloss.Width(tag))) + tag
		}
		b.WriteString(line + "\n")
	}
	def := st.Default
	if def == "" {
		def = "not documented"
	}
	marker := "  "
	if !won {
		marker = s.set.Render("● ")
	}
	defWrap := lipgloss.NewStyle().Width(max(4, w-12))
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, marker+s.subtle.Render(fmt.Sprintf("%-9s", "default"))+" ", s.subtle.Render(defWrap.Render(def))) + "\n")
	if !store.Allowed(st, target) {
		b.WriteString("\n" + s.warn.Width(w).Render(notReadHere(st, target)) + "\n")
	}
	return b.String()
}

type hint struct{ key, desc string }

// hints are the keys that do something useful right now, most useful first.
func (m *model) hints() []hint {
	l := m.activeList()
	switch {
	case m.mode == modeHelp:
		return []hint{{"esc", "close"}, {"↑ ↓", "scroll"}}
	case m.mode == modeConfirmUnset:
		return []hint{{"y", "remove"}, {"n", "keep"}}
	case m.mode == modeActivating:
		return []hint{{"esc", "cancel"}, {"q", "quit"}}
	case l.SettingFilter():
		return []hint{{"enter", "apply filter"}, {"esc", "cancel"}}
	}
	var h []hint
	if m.details {
		return []hint{{"esc", "back"}, {"pgup pgdn", "scroll"}, {"enter", "edit"}, {"o", "docs"}}
	}
	if m.sideFocus {
		return []hint{{"↑ ↓", "section"}, {"→ enter", "open"}, {"/", "search all"}, {"s", "target file"}, {"r", "reload"}}
	}
	if m.width < 100 {
		h = append(h, hint{"ctrl+d", "details"})
	}
	if l.IsFiltered() {
		h = append(h, hint{"esc", "clear search"})
		if m.searching {
			h = append(h, hint{"→", "go to its section"})
		}
	}
	st := m.selected()
	back := hint{"←", "sections"}
	if len(m.path) > 0 {
		back = hint{"esc", "back"}
	}
	if isStatus(st) {
		h = append(h, hint{"tab", "change"}, hint{"J K", "reorder"}, hint{"p", "run preview"}, back, hint{"s", "target file"}, hint{"/", "find a field"}, hint{"[ ]", "section"})
	} else if isDiet(st) {
		h = append(h, hint{"enter", m.dietVerb()}, back, hint{"s", "target file"}, hint{"[ ]", "section"})
	} else if isProfile(st) {
		h = append(h, hint{"enter", "install all"}, hint{"u", "uninstall"}, back, hint{"s", "target file"}, hint{"[ ]", "section"})
	} else if toolName(st) != "" || isMCPServer(st) {
		h = append(h, hint{"tab", "turn on/off"}, back, hint{"s", "target file"}, hint{"/", "search all"}, hint{"[ ]", "section"})
	} else if m.onGroup() {
		h = append(h, hint{"enter tab", "open"}, back, hint{"s", "target file"}, hint{"/", "search all"}, hint{"[ ]", "section"})
	} else {
		h = append(h, hint{"enter", "edit"})
		if st != nil && cyclable(st) {
			h = append(h, hint{"tab", "next value"})
		} else if st != nil {
			h = append(h, hint{"tab", "edit"})
		}
		if st != nil {
			if f := m.files[m.targetScope(st)]; f != nil {
				if _, ok := f.Get(st.Key); ok {
					h = append(h, hint{"u", "remove"})
				}
			}
		}
		if !l.IsFiltered() {
			h = append(h, back)
		}
		h = append(h, hint{"s", "target file"}, hint{"/", "search all"}, hint{"[ ]", "section"})
	}
	return append(h, hint{"ctrl+d", "details"}, hint{"o", "docs"}, hint{"r", "reload"})
}

func cyclable(st *schema.Setting) bool {
	return st.Kind == schema.KindBool || (st.Kind == schema.KindEnum || st.Kind == schema.KindEnumOrString) && len(st.Options) > 0
}

// footer fits as many hints as the width allows and always keeps help and quit.
// It also records where each hint was drawn, so a click on it can run that hint.
func (m *model) footer() string {
	render := func(h hint) string { return m.st.keyCap.Render(h.key) + " " + m.st.subtle.Render(h.desc) }
	tail := []hint{{"ctrl+k", "explore"}, {"?", "all keys"}, {"q", "quit"}}
	if m.mode != modeBrowse {
		tail = nil
	}
	var tailParts []string
	for _, h := range tail {
		tailParts = append(tailParts, render(h))
	}
	tailView := strings.Join(tailParts, "   ")
	var parts []string
	var shown []hint
	used := lipgloss.Width(tailView)
	for _, h := range m.hints() {
		r := render(h)
		if used+lipgloss.Width(r)+3 > m.width-1 {
			break
		}
		parts = append(parts, r)
		shown = append(shown, h)
		used += lipgloss.Width(r) + 3
	}
	left := " " + strings.Join(parts, "   ")
	m.footHits = m.footHits[:0]
	x := 1
	for i, h := range shown {
		w := lipgloss.Width(parts[i])
		m.footHits = append(m.footHits, footHit{x0: x, x1: x + w, hint: h})
		x += w + 3
	}
	if tailView == "" {
		return left
	}
	gap := max(3, m.width-lipgloss.Width(left)-lipgloss.Width(tailView)-1)
	x = lipgloss.Width(left) + gap
	for i, h := range tail {
		w := lipgloss.Width(tailParts[i])
		m.footHits = append(m.footHits, footHit{x0: x, x1: x + w, hint: h})
		x += w + 3
	}
	return left + strings.Repeat(" ", gap) + tailView
}

func (m *model) header() string {
	mascot := "˙ᵕ˙"
	if m.statusErr {
		mascot = "˙︵˙"
	}
	brand := m.st.badge.Render(mascot+" ccfg") + " " + m.st.title.Render("The settings workshop")
	trail := m.st.subtle.Render("ctrl+k explore  ·  ? field guide")
	if m.width >= 90 {
		brand += strings.Repeat(" ", max(1, m.width-lipgloss.Width(brand)-lipgloss.Width(trail)-2)) + trail
	}
	var chips []string
	target := m.targetScope(m.selected())
	for _, sc := range []store.Scope{store.ScopeUser, store.ScopeProject, store.ScopeLocal} {
		if sc == target {
			chips = append(chips, m.st.chipOn.Render("● "+string(sc)))
		} else {
			chips = append(chips, m.st.chip.Render(string(sc)))
		}
	}
	if target == store.ScopeGlobal {
		chips = append(chips, m.st.chipOn.Render("● global"))
	}
	path := tildify(store.Path(target, m.cwd))
	line := " " + m.st.subtle.Render("Write to ") + strings.Join(chips, "")
	line += " " + m.st.subtle.Render(path)
	return short(brand, m.width) + "\n" + short(line, m.width) + "\n" + m.st.faint.Render(strings.Repeat("─", max(1, m.width)))
}

func (m *model) statusLine() string {
	var status string
	switch {
	case m.mode == modeConfirmUnset:
		if st := m.selected(); st != nil {
			sc := m.targetScope(st)
			status = m.st.warn.Render(fmt.Sprintf("Remove %s from the %s file (%s)?", st.Key, sc, tildify(store.Path(sc, m.cwd))))
		}
	case m.mode == modeActivating:
		status = m.st.subtle.Render(m.status)
	case m.status != "" && m.statusErr:
		status = m.st.err.Render("✕ " + m.status)
	case m.status != "":
		status = m.st.ok.Render("✓ " + m.status)
	default:
		status = m.st.subtle.Render(m.workshopHint())
	}
	for _, sc := range store.All {
		if err := m.errs[sc]; err != nil {
			status += "  " + m.st.err.Render(fmt.Sprintf("Can't read the %s file: %v", sc, err))
		}
	}
	return " " + status
}

// listFooter shows where the cursor is: the current section and position.
func (m *model) listFooter(width int) string {
	l := m.activeList()
	// Count rows, not section headings.
	n, at := 0, 0
	for i, li := range l.VisibleItems() {
		if !li.(item).header {
			n++
			if i <= l.Index() {
				at++
			}
		}
	}
	pos := ""
	if n > 0 {
		pos = fmt.Sprintf("%d/%d", at, n)
	}
	left := ""
	switch {
	case l.IsFiltered() && !l.SettingFilter():
		left = "filter: " + l.FilterValue()
	case isDiet(m.selected()):
		left = "✓ applied ○ not yet ▲ warning ◇ info"
	case isProfile(m.selected()):
		left = "installed = the target file holds the profile's value"
	case toolName(m.selected()) != "":
		left = "off = listed in permissions.deny"
	case isMCPServer(m.selected()):
		left = "off = turned off for Claude Code"
	case m.section() == envSection:
		left = "✿ strings, with roots"
	case isStatus(m.selected()) && statusline.On(m.files[m.scope]):
		left = "● in use"
	case isStatus(m.selected()):
		left = "○ not in use yet"
	case len(m.path) > 0:
		left = "esc back"
	}
	left = short(left, max(1, width-lipgloss.Width(pos)-2))
	return m.st.subtle.Render(left + strings.Repeat(" ", max(1, width-lipgloss.Width(left)-lipgloss.Width(pos))) + pos)
}

func (m *model) keysOverlay() string {
	s := m.st
	groups := []struct {
		title string
		rows  []hint
	}{
		{"Move", []hint{{"↑ ↓  j k", "move up and down"}, {"[ ]", "previous or next section"}, {"← →", "move between sections and their keys"}, {"enter", "open a group such as permissions"}, {"esc ←", "go back out of a group"}, {"/", "search every key in every section"}, {"pgup pgdn", "scroll the details"}}},
		{"Change", []hint{{"enter", "edit the setting, or turn a tool on or off"}, {"tab", "next value, open the editor or group, or turn a tool, field, or server on or off"}, {"u", "remove the key from the target file"}, {"s / S", "switch the target file / open file picker"}, {"J K", "status line: move a field later or earlier"}, {"p", "status line: run the existing command for the preview"}}},
		{"Other", []hint{{"ctrl+k", "jump to a section or discover a setting"}, {"ctrl+d", "expand details / return to settings"}, {"o", "open the docs page in your browser"}, {"r", "reload the settings files from disk"}, {"m", "mouse on or off (off lets you select text)"}, {"q", "quit"}}},
	}
	var b strings.Builder
	for i, g := range groups {
		if i > 0 && m.height >= 30 {
			b.WriteString("\n")
		}
		b.WriteString(s.label.Render(g.title) + "\n")
		for _, r := range g.rows {
			b.WriteString("  " + s.accent.Render(fmt.Sprintf("%-10s", r.key)) + "  " + s.value.Render(r.desc) + "\n")
		}
	}
	if m.height >= 28 {
		b.WriteString("\n" + s.subtle.Render("Small tweaks, big possibilities. Edits save as soon as you confirm them."))
	}
	content := lipgloss.NewStyle().Width(max(1, m.width-8)).Render(strings.TrimRight(b.String(), "\n"))
	lines := strings.Split(content, "\n")
	h := max(1, m.height-chromeRows-2)
	start := min(m.guideOffset, max(0, len(lines)-h))
	return s.paneFocus.Width(m.width).Padding(0, 2).Render(strings.Join(lines[start:min(len(lines), start+h)], "\n"))
}

func (m *model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = m.mouseMode()
	m.hits, m.footHits = hitMap{}, nil
	if m.width == 0 {
		v.SetContent("˙ᵕ˙ Opening the settings workshop…")
		return v
	}
	if (m.mode == modePalette || m.mode == modeScope) && m.palette != nil {
		title, subtitle := "✧ The curiosity cabinet", "Find a new corner of your configuration."
		if m.mode == modeScope {
			title, subtitle = "⌂ A home for your tweaks", "Choose where your next edits will be saved."
		}
		v.SetContent(m.dialog(title, subtitle, m.palette.View(), "esc back · enter choose"))
		return v
	}
	if m.mode == modeEdit && m.edit != nil {
		sc := m.targetScope(m.edit.st)
		subtitle := "Write to " + string(sc) + " · " + tildify(store.Path(sc, m.cwd))
		v.SetContent(m.dialog("✎ On the workbench", subtitle, m.edit.form.View(), "esc cancels without saving · enter confirms"))
		return v
	}
	if m.width < 32 || m.height < 12 {
		v.SetContent(lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(m.height).Render("˙ᵕ˙ A little more room?\nResize to at least 32 × 12.\nq quits"))
		return v
	}

	hdr := m.header()
	top := lipgloss.Height(hdr)
	bodyHeight := m.height - chromeRows
	var body string
	if m.mode == modeConfirmUnset && m.selected() != nil {
		st := m.selected()
		path := tildify(store.Path(m.targetScope(st), m.cwd))
		content := m.st.warn.Render("Remove "+st.Key+"?") + "\n\n" +
			lipgloss.NewStyle().Width(max(1, m.dialogWidth()-4)).Render("This removes the value from "+path+". A value from another file, or Claude Code's default, may take over.")
		v.SetContent(m.dialog("◇ Make room for a default", "One setting, one file.", content, "y / enter remove · any other key keeps it"))
		return v
	} else if m.mode == modeHelp {
		body = lipgloss.Place(m.width, bodyHeight, lipgloss.Center, lipgloss.Center, m.keysOverlay())
	} else if m.details {
		body = m.st.paneFocus.Width(m.width).Height(bodyHeight).Render(m.doc.View())
		m.hits.doc = rect{0, top, m.width, bodyHeight}
	} else {
		lw := m.listWidth()
		sidePane, listPane := m.st.pane, m.st.paneFocus
		if m.sideFocus {
			sidePane, listPane = m.st.paneFocus, m.st.pane
		}
		side := sidePane.Width(m.sideWidth()).Height(bodyHeight).Render(m.sidebar(m.sideWidth()-4, bodyHeight-2))
		mid := listPane.Width(lw).Height(bodyHeight).Render(lipgloss.JoinVertical(lipgloss.Left, m.list.View(), m.listFooter(lw-4)))
		right := m.st.pane.Width(m.doc.Width() + 4).Height(bodyHeight).Render(m.doc.View())
		// Record where each pane landed, from the widths it rendered at.
		switch {
		case m.width < 60:
			if m.sideFocus {
				body = sidePane.Width(m.width).Height(bodyHeight).Render(m.sidebar(m.width-4, bodyHeight-2))
				m.hits.side = rect{0, top, m.width, bodyHeight}
			} else {
				body = mid
				m.hits.list = rect{0, top, lipgloss.Width(mid), bodyHeight}
			}
		case m.width < 100:
			body = lipgloss.JoinHorizontal(lipgloss.Top, side, mid)
			sw := lipgloss.Width(side)
			m.hits.side = rect{0, top, sw, bodyHeight}
			m.hits.list = rect{sw, top, lipgloss.Width(mid), bodyHeight}
		default:
			body = lipgloss.JoinHorizontal(lipgloss.Top, side, mid, right)
			sw, mw := lipgloss.Width(side), lipgloss.Width(mid)
			m.hits.side = rect{0, top, sw, bodyHeight}
			m.hits.list = rect{sw, top, mw, bodyHeight}
			m.hits.doc = rect{sw + mw, top, lipgloss.Width(right), bodyHeight}
		}
	}
	line := lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(1)
	v.SetContent(lipgloss.JoinVertical(lipgloss.Left,
		hdr,
		lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(bodyHeight).Render(body),
		line.Width(m.width).Render(m.statusLine()),
		line.Render(m.footer()),
	))
	return v
}

// rankFilter puts exact and prefix matches on the shown name first, then key,
// section, and word-prefix description hits, so short terms don't flood the
// list. The matched indexes are rune positions in the shown name.
func rankFilter(term string, targets []string) []list.Rank {
	rows := make([]match.Fields, len(targets))
	for i, t := range targets {
		rows[i] = match.Split(t)
	}
	hits := match.Rank(term, rows)
	out := make([]list.Rank, len(hits))
	for i, h := range hits {
		out[i] = list.Rank{Index: h.Index, MatchedIndexes: h.Name}
	}
	return out
}

// short truncates by display width so multi-byte values are never cut mid-rune.
func short(s string, n int) string { return ansi.Truncate(s, n, "…") }

// tildify shows paths under the home directory as ~/…
func tildify(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func notReadHere(st *schema.Setting, sc store.Scope) string {
	return fmt.Sprintf("Claude Code doesn't read %s from the %s file (allowed: %s). Press s to pick another target file.", st.Key, sc, st.Scope)
}

func openURL(u string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", u)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	_ = c.Start()
}
