package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jorden-parker/claude-config-cli/internal/perm"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

func fileWith(sc store.Scope, data map[string]any) *store.File {
	return &store.File{Scope: sc, Path: string(sc), Data: data}
}

func recordRules(t *testing.T, f *store.File, cwd, key string) []string {
	t.Helper()
	rules, err := perm.Rules(&store.File{Data: recordIn(f.Data, cwd)}, key)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestListOrdersSourcesAndNames(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, ".mcp.json"), []byte(`{"mcpServers":{"gh":{},"fs":{"alwaysLoad":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	files := map[store.Scope]*store.File{
		store.ScopeGlobal: fileWith(store.ScopeGlobal, map[string]any{
			"mcpServers": map[string]any{"zed": map[string]any{}},
			"projects": map[string]any{
				cwd: map[string]any{"mcpServers": map[string]any{"local1": map[string]any{}}},
			},
		}),
	}
	want := []Server{
		{Name: "fs", Source: SourceProject, AlwaysLoad: true},
		{Name: "gh", Source: SourceProject},
		{Name: "zed", Source: SourceUser},
		{Name: "local1", Source: SourceLocal},
	}
	if got := List(files, cwd); !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %+v, want %+v", got, want)
	}
}

func TestDisabledInPrecedence(t *testing.T) {
	cwd := t.TempDir()
	files := map[store.Scope]*store.File{
		store.ScopeUser:  fileWith(store.ScopeUser, map[string]any{"disabledMcpjsonServers": []any{"fs"}}),
		store.ScopeLocal: fileWith(store.ScopeLocal, map[string]any{"disabledMcpjsonServers": []any{"fs"}}),
		store.ScopeGlobal: fileWith(store.ScopeGlobal, map[string]any{
			"projects": map[string]any{cwd: map[string]any{"disabledMcpServers": []any{"zed"}}},
		}),
	}
	if sc, off := DisabledIn(Server{Name: "fs", Source: SourceProject}, files, cwd); !off || sc != store.ScopeLocal {
		t.Fatalf("fs: got %q %v, want local true", sc, off)
	}
	if sc, off := DisabledIn(Server{Name: "gh", Source: SourceProject}, files, cwd); off || sc != "" {
		t.Fatalf("gh: got %q %v, want none", sc, off)
	}
	if sc, off := DisabledIn(Server{Name: "zed", Source: SourceUser}, files, cwd); !off || sc != store.ScopeGlobal {
		t.Fatalf("zed: got %q %v, want global true", sc, off)
	}
}

func TestToggleMcpjsonServerAddsAndRemoves(t *testing.T) {
	f := fileWith(store.ScopeUser, map[string]any{"enabledMcpjsonServers": []any{"fs", "gh"}})
	server := Server{Name: "fs", Source: SourceProject}

	off, err := Toggle(f, "", server)
	if err != nil || !off {
		t.Fatalf("first toggle: off=%v err=%v, want off", off, err)
	}
	if rules, _ := perm.Rules(f, "disabledMcpjsonServers"); !reflect.DeepEqual(rules, []string{"fs"}) {
		t.Fatalf("disabled = %v, want [fs]", rules)
	}
	if rules, _ := perm.Rules(f, "enabledMcpjsonServers"); !reflect.DeepEqual(rules, []string{"gh"}) {
		t.Fatalf("enabled = %v, want [gh]", rules)
	}

	off, err = Toggle(f, "", server)
	if err != nil || off {
		t.Fatalf("second toggle: off=%v err=%v, want on", off, err)
	}
	if _, ok := f.Get("disabledMcpjsonServers"); ok {
		t.Fatal("disabledMcpjsonServers should be removed when empty")
	}
	if rules, _ := perm.Rules(f, "enabledMcpjsonServers"); !reflect.DeepEqual(rules, []string{"gh"}) {
		t.Fatalf("enabled after re-enable = %v, want [gh]", rules)
	}
}

func TestToggleGlobalServerUsesProjectRecordByExactPath(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "my.app")
	f := fileWith(store.ScopeGlobal, map[string]any{
		"oauthAccount": map[string]any{"x": 1},
		"projects": map[string]any{
			cwd: map[string]any{"mcpServers": map[string]any{"zed": map[string]any{}}, "other": true},
		},
	})
	server := Server{Name: "zed", Source: SourceUser}

	off, err := Toggle(f, cwd, server)
	if err != nil || !off {
		t.Fatalf("toggle off: off=%v err=%v", off, err)
	}
	if rules := recordRules(t, f, cwd, "disabledMcpServers"); !reflect.DeepEqual(rules, []string{"zed"}) {
		t.Fatalf("disabledMcpServers = %v, want [zed]", rules)
	}
	if rec := recordIn(f.Data, cwd); rec["other"] != true {
		t.Fatal("other project record keys must survive")
	}
	if !reflect.DeepEqual(f.Data["oauthAccount"], map[string]any{"x": 1}) {
		t.Fatal("oauthAccount must not change")
	}
	for key := range f.Data {
		if strings.HasPrefix(key, "projects.") {
			t.Fatalf("dotted top-level key %q must not be created", key)
		}
	}

	off, err = Toggle(f, cwd, server)
	if err != nil || off {
		t.Fatalf("toggle on: off=%v err=%v", off, err)
	}
	if _, ok := recordIn(f.Data, cwd)["disabledMcpServers"]; ok {
		t.Fatal("disabledMcpServers should be removed when empty")
	}
}

func TestToggleGlobalServerInWrongFileFails(t *testing.T) {
	f := fileWith(store.ScopeUser, map[string]any{"model": "sonnet"})
	if _, err := Toggle(f, t.TempDir(), Server{Name: "zed", Source: SourceUser}); err == nil {
		t.Fatal("expected an error for a ~/.claude.json server in a settings file")
	}
	if len(f.Data) != 1 || f.Data["model"] != "sonnet" {
		t.Fatalf("data changed: %v", f.Data)
	}
}

func TestToggleRefusesNonStringList(t *testing.T) {
	f := fileWith(store.ScopeUser, map[string]any{"disabledMcpjsonServers": []any{1}})
	if _, err := Toggle(f, "", Server{Name: "fs", Source: SourceProject}); err == nil {
		t.Fatal("expected an error for a non-string list")
	}
	if !reflect.DeepEqual(f.Data["disabledMcpjsonServers"], []any{1}) {
		t.Fatalf("data changed: %v", f.Data)
	}
}
