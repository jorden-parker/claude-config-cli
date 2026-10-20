package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jorden-parker/claude-config-cli/internal/perm"
	"github.com/jorden-parker/claude-config-cli/internal/statusline"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

func keepExternalKey(f *store.File) error {
	return f.Set("externalKey", "kept")
}

func writeExternal(t *testing.T, sc store.Scope, cwd string, change func(f *store.File) error) {
	t.Helper()
	f, err := store.Open(sc, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := change(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
}

func requireExternalKeyKept(t *testing.T, saved *store.File) {
	t.Helper()
	if v, _ := saved.Get("externalKey"); v != "kept" {
		t.Fatalf("externalKey = %v, want kept", v)
	}
}

func TestEditsKeepExternalChanges(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		scope    store.Scope
		seed     func(t *testing.T, cwd string)
		external func(f *store.File) error
		act      func(t *testing.T, m *model)
		check    func(t *testing.T, saved *store.File)
	}{
		{
			name:     "cycle",
			key:      "effortLevel",
			scope:    store.ScopeUser,
			external: keepExternalKey,
			act:      func(t *testing.T, m *model) { pressTab(m) },
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				if _, ok := saved.Get("effortLevel"); !ok {
					t.Fatal("effortLevel not saved")
				}
			},
		},
		{
			name:  "unset",
			key:   "effortLevel",
			scope: store.ScopeUser,
			seed: func(t *testing.T, cwd string) {
				writeExternal(t, store.ScopeUser, cwd, func(f *store.File) error { return f.Set("effortLevel", "high") })
			},
			external: keepExternalKey,
			act: func(t *testing.T, m *model) {
				m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
				_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
				runEnvCommand(m, cmd)
			},
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				if _, ok := saved.Get("effortLevel"); ok {
					t.Fatal("effortLevel still saved after unset")
				}
			},
		},
		{
			name:     "form edit",
			key:      "effortLevel",
			scope:    store.ScopeUser,
			external: keepExternalKey,
			act: func(t *testing.T, m *model) {
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				runEnvCommand(m, cmd)
			},
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				if _, ok := saved.Get("effortLevel"); !ok {
					t.Fatal("effortLevel not saved by the form")
				}
			},
		},
		{
			name:     "global",
			key:      "copyOnSelect",
			scope:    store.ScopeGlobal,
			external: keepExternalKey,
			act:      func(t *testing.T, m *model) { pressTab(m) },
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				if _, ok := saved.Get("copyOnSelect"); !ok {
					t.Fatal("copyOnSelect not saved")
				}
			},
		},
		{
			name:     "env",
			key:      "env.CLAUDE_CODE_EFFORT_LEVEL",
			scope:    store.ScopeUser,
			external: keepExternalKey,
			act:      func(t *testing.T, m *model) { pressTab(m) },
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				if _, ok := saved.Get("env.CLAUDE_CODE_EFFORT_LEVEL"); !ok {
					t.Fatal("env value not saved")
				}
			},
		},
		{
			name:     "tool",
			key:      "NotebookEdit",
			scope:    store.ScopeUser,
			external: keepExternalKey,
			act:      func(t *testing.T, m *model) { pressTab(m) },
			check: func(t *testing.T, saved *store.File) {
				requireExternalKeyKept(t, saved)
				deny, _ := perm.Rules(saved, perm.Deny)
				if !slices.Contains(deny, "NotebookEdit") {
					t.Fatalf("deny = %v, want NotebookEdit", deny)
				}
			},
		},
		{
			name:  "tool keeps external rule",
			key:   "NotebookEdit",
			scope: store.ScopeUser,
			external: func(f *store.File) error {
				return f.Set("permissions.deny", []any{"WebFetch"})
			},
			act: func(t *testing.T, m *model) { pressTab(m) },
			check: func(t *testing.T, saved *store.File) {
				deny, _ := perm.Rules(saved, perm.Deny)
				if !slices.Contains(deny, "WebFetch") || !slices.Contains(deny, "NotebookEdit") {
					t.Fatalf("deny = %v, want WebFetch and NotebookEdit", deny)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			cwd := t.TempDir()
			if c.seed != nil {
				c.seed(t, cwd)
			}
			m := newModel(cwd)
			m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
			selectKey(t, m, c.key)
			writeExternal(t, c.scope, cwd, c.external)
			c.act(t, m)
			if m.statusErr {
				t.Fatal(m.status)
			}
			saved, err := store.Open(c.scope, cwd)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, saved)
		})
	}
}

func TestStatusLineOffKeepsExternalChanges(t *testing.T) {
	m, _ := statusModel(t, "printf kept")
	selectKey(t, m, slUse)
	pressTabAndRun(m)
	if !statusline.On(m.files[store.ScopeUser]) {
		t.Fatalf("status line not turned on: %q", m.status)
	}
	writeExternal(t, store.ScopeUser, m.cwd, keepExternalKey)
	selectKey(t, m, slUse)
	pressTabAndRun(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err := store.Open(store.ScopeUser, m.cwd)
	if err != nil {
		t.Fatal(err)
	}
	requireExternalKeyKept(t, saved)
	if v, _ := saved.Get("statusLine"); statusline.CommandOf(v) != "printf kept" {
		t.Fatalf("statusLine = %v, want the previous command back", v)
	}
}
