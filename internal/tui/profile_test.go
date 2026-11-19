package tui

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jorden-parker/claude-config-cli/internal/profile"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

func profileModel(t *testing.T) *model {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := newModel(t.TempDir())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	sectionIndex := slices.Index(m.sections, profileSection)
	if sectionIndex < 0 {
		t.Fatalf("no %q section in %v", profileSection, m.sections)
	}
	m.setSection(sectionIndex)
	return m
}

func profileRowNames(m *model) []string {
	var names []string
	for _, listItem := range m.list.Items() {
		if row := listItem.(item); !row.header {
			names = append(names, row.label())
		}
	}
	return names
}

func TestProfileSectionListsEveryDefaultAndWritesNothing(t *testing.T) {
	m := profileModel(t)

	names := profileRowNames(m)
	if len(names) != len(profile.LowCost) {
		t.Fatalf("rows = %v, want one per profile setting", names)
	}
	for i, lowCostDefault := range profile.LowCost {
		if names[i] != lowCostDefault.Key {
			t.Errorf("row %d = %q, want %q", i, names[i], lowCostDefault.Key)
		}
	}
	if !isProfile(m.selected()) {
		t.Fatalf("selection = %+v, want a profile row", m.selected())
	}
	doc := m.profileDoc(80)
	if !strings.Contains(doc, profile.LowCost[0].DocURL) || !strings.Contains(doc, "not installed") {
		t.Errorf("details lack the docs link or the install state:\n%s", doc)
	}
	if _, err := os.Stat(store.Path(store.ScopeUser, m.cwd)); !os.IsNotExist(err) {
		t.Fatalf("viewing the profile created the settings file: %v", err)
	}
}

func TestProfileEnterInstallsIntoTheTargetFile(t *testing.T) {
	m := profileModel(t)
	writeSettings(t, m, store.ScopeUser, "theme", "dark")

	enter(m)

	user, err := store.Open(store.ScopeUser, m.cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, lowCostDefault := range profile.LowCost {
		if stored, _ := user.Get(lowCostDefault.Key); stored != lowCostDefault.Value {
			t.Errorf("%s = %v, want %v", lowCostDefault.Key, stored, lowCostDefault.Value)
		}
	}
	if theme, _ := user.Get("theme"); theme != "dark" {
		t.Errorf("theme = %v, want it kept", theme)
	}
	if m.statusErr || !strings.Contains(m.status, "Installed") {
		t.Errorf("status = %q (error %v)", m.status, m.statusErr)
	}
	if doc := m.profileDoc(80); strings.Contains(doc, "not installed") {
		t.Errorf("details still say not installed:\n%s", doc)
	}
}

func TestProfileUnsetKeyUninstallsFromTheTargetFile(t *testing.T) {
	m := profileModel(t)
	writeSettings(t, m, store.ScopeUser, "theme", "dark")
	enter(m)
	writeSettings(t, m, store.ScopeUser, "model", "opus")

	m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})

	user, err := store.Open(store.ScopeUser, m.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if model, _ := user.Get("model"); model != "opus" {
		t.Errorf("model = %v, want the value changed after install kept", model)
	}
	for _, lowCostDefault := range profile.LowCost[1:] {
		if leftover, isSet := user.Get(lowCostDefault.Key); isSet {
			t.Errorf("%s = %v is still set", lowCostDefault.Key, leftover)
		}
	}
	if theme, _ := user.Get("theme"); theme != "dark" {
		t.Errorf("theme = %v, want it kept", theme)
	}
	if m.mode != modeBrowse || m.statusErr || !strings.Contains(m.status, "Uninstalled") {
		t.Errorf("mode = %v, status = %q (error %v)", m.mode, m.status, m.statusErr)
	}
}

func TestProfileUninstallReportsWhenNothingIsInstalled(t *testing.T) {
	m := profileModel(t)

	m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})

	if !strings.Contains(m.status, "not installed") {
		t.Errorf("status = %q", m.status)
	}
	if _, err := os.Stat(store.Path(store.ScopeUser, m.cwd)); !os.IsNotExist(err) {
		t.Fatalf("uninstalling created the settings file: %v", err)
	}
}
