package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jorden-parker/claude-config-cli/internal/diet"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

func mcpModel(t *testing.T) (*model, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := filepath.Join(t.TempDir(), "my.app")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFile(t, filepath.Join(cwd, ".mcp.json"), map[string]any{
		"mcpServers": map[string]any{"fs": map[string]any{"command": "x"}},
	})
	writeJSONFile(t, filepath.Join(home, ".claude.json"), map[string]any{
		"oauthAccount": map[string]any{"k": "v"},
		"mcpServers":   map[string]any{"zed": map[string]any{"type": "http", "url": "https://example.invalid"}},
		"projects": map[string]any{
			cwd: map[string]any{"mcpServers": map[string]any{"loc": map[string]any{}}, "hasTrustDialogAccepted": true},
		},
	})
	m := newModel(cwd)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 50})
	return m, cwd
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mcpRow(t *testing.T, m *model, name string) item {
	t.Helper()
	for _, li := range m.list.Items() {
		if it := li.(item); it.mcp != nil && it.mcp.Name == name {
			return it
		}
	}
	t.Fatalf("no MCP row for %s", name)
	return item{}
}

func TestMCPRowsListEverySource(t *testing.T) {
	m, _ := mcpModel(t)
	selectKey(t, m, mcpServerPrefix+"fs")
	if m.section() != mcpSection {
		t.Fatalf("section = %s, want MCP", m.section())
	}
	var rows []string
	var sawCatalogueKey bool
	for _, li := range m.list.Items() {
		it := li.(item)
		if it.header {
			continue
		}
		if it.mcp != nil {
			rows = append(rows, it.mcp.Name)
			if it.off {
				t.Fatalf("%s should be on", it.mcp.Name)
			}
		}
		if it.st != nil && it.st.Key == "disabledMcpjsonServers" {
			sawCatalogueKey = true
		}
	}
	if want := []string{"fs", "zed", "loc"}; !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows = %v, want %v", rows, want)
	}
	if !sawCatalogueKey {
		t.Fatal("catalogue MCP keys should still be listed")
	}
}

func TestMCPToggleMcpjsonServerWritesTargetFile(t *testing.T) {
	m, cwd := mcpModel(t)
	m.scope = store.ScopeUser
	selectKey(t, m, mcpServerPrefix+"fs")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err := store.Open(store.ScopeUser, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := saved.Get("disabledMcpjsonServers"); !reflect.DeepEqual(got, []any{"fs"}) {
		t.Fatalf("disabledMcpjsonServers = %v", got)
	}
	if row := mcpRow(t, m, "fs"); !row.off || row.scope != string(store.ScopeUser) {
		t.Fatalf("fs row off=%v scope=%s, want off in user", row.off, row.scope)
	}
	if !strings.Contains(m.status, "Restart Claude Code") {
		t.Fatalf("status = %q", m.status)
	}

	selectKey(t, m, mcpServerPrefix+"fs")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err = store.Open(store.ScopeUser, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Get("disabledMcpjsonServers"); ok {
		t.Fatal("disabledMcpjsonServers should be removed after turning fs back on")
	}
}

func TestMCPToggleGlobalServerWritesProjectRecord(t *testing.T) {
	m, cwd := mcpModel(t)
	m.scope = store.ScopeUser
	selectKey(t, m, mcpServerPrefix+"zed")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err := store.Open(store.ScopeGlobal, cwd)
	if err != nil {
		t.Fatal(err)
	}
	projects := saved.Data["projects"].(map[string]any)
	rec := projects[cwd].(map[string]any)
	if !reflect.DeepEqual(rec["disabledMcpServers"], []any{"zed"}) {
		t.Fatalf("disabledMcpServers = %v", rec["disabledMcpServers"])
	}
	if rec["hasTrustDialogAccepted"] != true {
		t.Fatal("hasTrustDialogAccepted must survive")
	}
	if !reflect.DeepEqual(saved.Data["oauthAccount"], map[string]any{"k": "v"}) {
		t.Fatal("oauthAccount must not change")
	}
	for key := range saved.Data {
		if strings.HasPrefix(key, "projects.") {
			t.Fatalf("dotted top-level key %q must not be created", key)
		}
	}
	if row := mcpRow(t, m, "zed"); !row.off || row.scope != string(store.ScopeGlobal) {
		t.Fatalf("zed row off=%v scope=%s, want off in global", row.off, row.scope)
	}
	if m.scope != store.ScopeUser || m.section() != mcpSection {
		t.Fatalf("target or section changed: scope=%s section=%s", m.scope, m.section())
	}
}

func TestMCPToggleRespectsOtherFile(t *testing.T) {
	m, cwd := mcpModel(t)
	writeJSONFile(t, filepath.Join(cwd, ".claude", "settings.json"), map[string]any{
		"disabledMcpjsonServers": []any{"fs"},
	})
	m = newModel(cwd)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 50})
	m.scope = store.ScopeUser
	selectKey(t, m, mcpServerPrefix+"fs")
	if row := mcpRow(t, m, "fs"); !row.off || row.scope != string(store.ScopeProject) {
		t.Fatalf("fs row off=%v scope=%s, want off in project", row.off, row.scope)
	}

	pressTab(m)
	saved, err := store.Open(store.ScopeUser, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := saved.Get("disabledMcpjsonServers"); !reflect.DeepEqual(got, []any{"fs"}) {
		t.Fatalf("user file disabledMcpjsonServers = %v", got)
	}
	if row := mcpRow(t, m, "fs"); !row.off || row.scope != string(store.ScopeProject) {
		t.Fatalf("after first tab: fs row off=%v scope=%s", row.off, row.scope)
	}

	selectKey(t, m, mcpServerPrefix+"fs")
	pressTab(m)
	if row := mcpRow(t, m, "fs"); !row.off || row.scope != string(store.ScopeProject) {
		t.Fatalf("after second tab: fs row off=%v scope=%s", row.off, row.scope)
	}
	if !strings.Contains(m.status, "Still off: the project file also lists it") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestMCPDietRowSeesTheToggle(t *testing.T) {
	m, _ := mcpModel(t)
	m.scope = store.ScopeUser
	selectKey(t, m, mcpServerPrefix+"fs")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	for _, row := range diet.Evaluate(m.dietInput()) {
		if row.Rec.ID == "mcp-disable-unused" {
			if row.Result.State != diet.Applied {
				t.Fatalf("state = %v, want Applied", row.Result.State)
			}
			return
		}
	}
	t.Fatal("no mcp-disable-unused row")
}

func TestMCPSearchFindsServers(t *testing.T) {
	m, _ := mcpModel(t)
	found := false
	for _, li := range m.searchItems() {
		if it := li.(item); it.st != nil && it.st.Key == mcpServerPrefix+"zed" {
			found = true
		}
	}
	if !found {
		t.Fatal("search does not include the zed server")
	}
	m.reveal(mcpServerPrefix + "zed")
	if m.section() != mcpSection {
		t.Fatalf("section = %s, want MCP", m.section())
	}
	if st := m.selected(); st == nil || st.Key != mcpServerPrefix+"zed" {
		t.Fatal("reveal did not select zed")
	}
}

func TestMCPToggleKeepsExternalChangesToClaudeJSON(t *testing.T) {
	m, cwd := mcpModel(t)
	m.scope = store.ScopeUser
	otherProject := filepath.Join(t.TempDir(), "other.app")
	claudeJSON := filepath.Join(os.Getenv("HOME"), ".claude.json")
	writeJSONFile(t, claudeJSON, map[string]any{
		"externalKey": 1,
		"mcpServers":  map[string]any{"zed": map[string]any{"type": "http", "url": "https://example.invalid"}},
		"projects": map[string]any{
			cwd:          map[string]any{"mcpServers": map[string]any{"loc": map[string]any{}}, "hasTrustDialogAccepted": true},
			otherProject: map[string]any{"hasTrustDialogAccepted": true},
		},
	})
	selectKey(t, m, mcpServerPrefix+"zed")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err := store.Open(store.ScopeGlobal, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Data["externalKey"] != float64(1) {
		t.Fatalf("externalKey = %v, want 1", saved.Data["externalKey"])
	}
	projects := saved.Data["projects"].(map[string]any)
	if projects[otherProject] == nil {
		t.Fatal("other project record was lost")
	}
	rec := projects[cwd].(map[string]any)
	if !reflect.DeepEqual(rec["disabledMcpServers"], []any{"zed"}) {
		t.Fatalf("disabledMcpServers = %v", rec["disabledMcpServers"])
	}
}

func TestMCPToggleKeepsExternalChangesToSettingsFile(t *testing.T) {
	m, cwd := mcpModel(t)
	localSettings := filepath.Join(cwd, ".claude", "settings.local.json")
	writeJSONFile(t, localSettings, map[string]any{"externalKey": "kept"})
	m.scope = store.ScopeLocal
	selectKey(t, m, mcpServerPrefix+"fs")
	pressTab(m)
	if m.statusErr {
		t.Fatal(m.status)
	}
	saved, err := store.Open(store.ScopeLocal, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := saved.Get("externalKey"); got != "kept" {
		t.Fatalf("externalKey = %v, want kept", got)
	}
	if got, _ := saved.Get("disabledMcpjsonServers"); !reflect.DeepEqual(got, []any{"fs"}) {
		t.Fatalf("disabledMcpjsonServers = %v", got)
	}
}

func TestMCPUnsetExplainsTabAndDocsURL(t *testing.T) {
	m, _ := mcpModel(t)
	selectKey(t, m, mcpServerPrefix+"fs")
	m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if !strings.Contains(m.status, "tab") || m.statusErr {
		t.Fatalf("status = %q (err=%v)", m.status, m.statusErr)
	}
	if !strings.Contains(mcpDocURL, "docs/en/mcp") {
		t.Fatalf("mcpDocURL = %s", mcpDocURL)
	}
}
