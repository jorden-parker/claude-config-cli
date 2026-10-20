package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/jorden-parker/claude-config-cli/internal/perm"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

type Source string

const (
	SourceProject Source = ".mcp.json"
	SourceUser    Source = "~/.claude.json"
	SourceLocal   Source = "~/.claude.json, this project"
)

const (
	disabledMcpjsonKey = "disabledMcpjsonServers"
	enabledMcpjsonKey  = "enabledMcpjsonServers"
	disabledRecordKey  = "disabledMcpServers"
	enableAllKey       = "enableAllProjectMcpServers"
)

var settingsScopes = []store.Scope{store.ScopeManaged, store.ScopeLocal, store.ScopeProject, store.ScopeUser}

type Server struct {
	Name       string
	Source     Source
	AlwaysLoad bool
}

func List(files map[store.Scope]*store.File, cwd string) []Server {
	var out []Server
	if cwd != "" {
		doc := readJSONObject(filepath.Join(cwd, ".mcp.json"))
		out = append(out, serversIn(doc["mcpServers"], SourceProject)...)
	}
	if g := files[store.ScopeGlobal]; g != nil {
		out = append(out, serversIn(g.Data["mcpServers"], SourceUser)...)
	}
	out = append(out, serversIn(recordIn(globalData(files), cwd)["mcpServers"], SourceLocal)...)
	return out
}

func DisabledIn(s Server, files map[store.Scope]*store.File, cwd string) (store.Scope, bool) {
	if s.Source != SourceProject {
		if listsServer(&store.File{Data: recordIn(globalData(files), cwd)}, disabledRecordKey, s.Name) {
			return store.ScopeGlobal, true
		}
		return "", false
	}
	for _, sc := range settingsScopes {
		if listsServer(files[sc], disabledMcpjsonKey, s.Name) {
			return sc, true
		}
	}
	return "", false
}

func Approved(s Server, files map[store.Scope]*store.File) (store.Scope, bool) {
	if s.Source != SourceProject {
		return "", false
	}
	for _, sc := range settingsScopes {
		f := files[sc]
		if f == nil {
			continue
		}
		if listsServer(f, enabledMcpjsonKey, s.Name) || enablesAll(f) {
			return sc, true
		}
	}
	return "", false
}

func Toggle(f *store.File, cwd string, s Server) (bool, error) {
	if s.Source == SourceProject {
		return toggleProjectServer(f, s.Name)
	}
	if f.Scope != store.ScopeGlobal {
		return false, fmt.Errorf("%s is recorded in ~/.claude.json, not the %s file", s.Name, f.Scope)
	}
	return toggleRecordServer(f, cwd, s.Name)
}

func serversIn(v any, source Source) []Server {
	obj, _ := v.(map[string]any)
	out := make([]Server, 0, len(obj))
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		entry, _ := obj[name].(map[string]any)
		always, _ := entry["alwaysLoad"].(bool)
		out = append(out, Server{Name: name, Source: source, AlwaysLoad: always})
	}
	return out
}

func readJSONObject(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil {
		return nil
	}
	return doc
}

func globalData(files map[store.Scope]*store.File) map[string]any {
	if g := files[store.ScopeGlobal]; g != nil {
		return g.Data
	}
	return nil
}

func recordIn(global map[string]any, cwd string) map[string]any {
	if cwd == "" {
		return nil
	}
	projects, _ := global["projects"].(map[string]any)
	rec, _ := projects[cwd].(map[string]any)
	return rec
}

func listsServer(f *store.File, key, name string) bool {
	if f == nil {
		return false
	}
	rules, err := perm.Rules(f, key)
	return err == nil && slices.Contains(rules, name)
}

func enablesAll(f *store.File) bool {
	v, _ := f.Get(enableAllKey)
	on, _ := v.(bool)
	return on
}

func toggleProjectServer(f *store.File, name string) (bool, error) {
	disabled, err := perm.Rules(f, disabledMcpjsonKey)
	if err != nil {
		return false, err
	}
	enabled, err := perm.Rules(f, enabledMcpjsonKey)
	if err != nil {
		return false, err
	}
	if slices.Contains(disabled, name) {
		return false, setList(f, disabledMcpjsonKey, without(disabled, name))
	}
	if err := setList(f, disabledMcpjsonKey, slices.Concat(disabled, []string{name})); err != nil {
		return false, err
	}
	if slices.Contains(enabled, name) {
		if err := setList(f, enabledMcpjsonKey, without(enabled, name)); err != nil {
			return false, err
		}
	}
	return true, nil
}

func toggleRecordServer(f *store.File, cwd, name string) (bool, error) {
	if cwd == "" {
		return false, fmt.Errorf("%s has no project record without a project path", name)
	}
	rec := recordIn(f.Data, cwd)
	disabled, err := perm.Rules(&store.File{Data: rec}, disabledRecordKey)
	if err != nil {
		return false, err
	}
	if slices.Contains(disabled, name) {
		kept := without(disabled, name)
		if len(kept) == 0 {
			delete(rec, disabledRecordKey)
		} else {
			rec[disabledRecordKey] = anyStrings(kept)
		}
		return false, nil
	}
	rec, err = ensureRecord(f.Data, cwd)
	if err != nil {
		return false, err
	}
	rec[disabledRecordKey] = anyStrings(slices.Concat(disabled, []string{name}))
	return true, nil
}

func ensureRecord(global map[string]any, cwd string) (map[string]any, error) {
	projects, err := objectAt(global, "projects")
	if err != nil {
		return nil, err
	}
	return objectAt(projects, cwd)
}

func objectAt(obj map[string]any, key string) (map[string]any, error) {
	v, ok := obj[key]
	if !ok {
		created := map[string]any{}
		obj[key] = created
		return created, nil
	}
	inner, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object in ~/.claude.json", key)
	}
	return inner, nil
}

func setList(f *store.File, key string, names []string) error {
	if len(names) == 0 {
		f.Unset(key)
		return nil
	}
	return f.Set(key, names)
}

func without(names []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == name })
}

func anyStrings(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}
