package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorden-parker/claude-config-cli/internal/profile"
)

func runProfile(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := Root()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"profile"}, args...))
	err := root.Execute()
	return stdout.String(), err
}

func readSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(content, &settings); err != nil {
		t.Fatalf("%s is not JSON: %v", path, err)
	}
	return settings
}

func TestProfileShowListsEveryDefaultAndWritesNothing(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	out, err := runProfile(t, "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, lowCostDefault := range profile.LowCost {
		if !strings.Contains(out, lowCostDefault.Key) || !strings.Contains(out, lowCostDefault.DocURL) {
			t.Errorf("output lacks %s or its docs link:\n%s", lowCostDefault.Key, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("showing the profile created the settings file: %v", err)
	}
}

func TestProfileInstallMergesIntoUserSettings(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath := seedUser(t, home, `{"theme":"dark","model":"opus","env":{"FOO":"bar"},"permissions":{"allow":["Bash(ls)"]}}`)
	projectPath := filepath.Join(project, ".claude", "settings.json")
	os.MkdirAll(filepath.Dir(projectPath), 0o700)
	if err := os.WriteFile(projectPath, []byte(`{"model":"opus","fastMode":false}`), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runProfile(t, "install", "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	settings := readSettings(t, userPath)
	environment := settings["env"].(map[string]any)
	if settings["model"] != "sonnet" || settings["fastMode"] != false || settings["effortLevel"] != "medium" {
		t.Errorf("profile values missing: %v", settings)
	}
	if settings["theme"] != "dark" || environment["FOO"] != "bar" || settings["permissions"] == nil {
		t.Errorf("existing settings were not kept: %v", settings)
	}
	if environment["CLAUDE_CODE_SUBAGENT_MODEL"] != "haiku" {
		t.Errorf("env = %v", environment)
	}
	if !strings.Contains(out, `was "opus"`) || !strings.Contains(out, userPath) {
		t.Errorf("output should name the replaced value and the file:\n%s", out)
	}
	if !strings.Contains(out, "project settings set model") {
		t.Errorf("output should warn that project settings win for model:\n%s", out)
	}
	if strings.Contains(out, "project settings set fastMode") {
		t.Errorf("an equal value in project settings is not a conflict:\n%s", out)
	}
	if projectSettings := readSettings(t, projectPath); projectSettings["model"] != "opus" {
		t.Errorf("project settings were changed: %v", projectSettings)
	}
}

func TestProfileInstallHonoursScope(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath := seedUser(t, home, `{"model":"opus"}`)

	out, err := runProfile(t, "install", "--scope", "local", "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if local := readSettings(t, filepath.Join(project, ".claude", "settings.local.json")); local["model"] != "sonnet" {
		t.Errorf("local settings = %v", local)
	}
	if user := readSettings(t, userPath); user["model"] != "opus" || len(user) != 1 {
		t.Errorf("user settings were changed: %v", user)
	}
}

func TestProfileInstallFailsWhenNothingCanBeWritten(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	out, err := runProfile(t, "install", "--scope", "global", "-C", project)
	if err == nil {
		t.Fatalf("installing into the global file should fail:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(statErr) {
		t.Fatalf("the global file was written: %v", statErr)
	}
}

func TestProfileUninstallRemovesWhatInstallWrote(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath := seedUser(t, home, `{"theme":"dark","env":{"FOO":"bar"}}`)
	if out, err := runProfile(t, "install", "-C", project); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	out, err := runProfile(t, "uninstall", "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	settings := readSettings(t, userPath)
	environment := settings["env"].(map[string]any)
	if len(settings) != 2 || settings["theme"] != "dark" || len(environment) != 1 || environment["FOO"] != "bar" {
		t.Errorf("settings after uninstall = %v, want only the user's own", settings)
	}
	if !strings.Contains(out, "removed model") || !strings.Contains(out, userPath) {
		t.Errorf("output should name the removed setting and the file:\n%s", out)
	}
}

func TestProfileUninstallKeepsValuesChangedAfterInstall(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath := seedUser(t, home, `{"model":"opus","fastMode":false}`)

	out, err := runProfile(t, "uninstall", "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	settings := readSettings(t, userPath)
	if settings["model"] != "opus" {
		t.Errorf("model = %v, want the user's value kept", settings["model"])
	}
	if _, isSet := settings["fastMode"]; isSet {
		t.Errorf("fastMode holds the profile's value and should be removed: %v", settings)
	}
	if !strings.Contains(out, `kept model = "opus"`) {
		t.Errorf("output should say model was kept:\n%s", out)
	}
}

func TestProfileUninstallWritesNothingWhenNotInstalled(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	out, err := runProfile(t, "uninstall", "-C", project)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(home, ".claude", "settings.json")); !os.IsNotExist(statErr) {
		t.Fatalf("uninstalling created the settings file: %v", statErr)
	}
	if !strings.Contains(out, "nothing to remove") {
		t.Errorf("output should say nothing was removed:\n%s", out)
	}
}

func TestProfileUninstallHonoursScope(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath := seedUser(t, home, `{"model":"sonnet"}`)
	if out, err := runProfile(t, "install", "--scope", "local", "-C", project); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if out, err := runProfile(t, "uninstall", "--scope", "local", "-C", project); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if local := readSettings(t, filepath.Join(project, ".claude", "settings.local.json")); len(local) != 0 {
		t.Errorf("local settings = %v, want empty", local)
	}
	if user := readSettings(t, userPath); user["model"] != "sonnet" {
		t.Errorf("user settings were changed: %v", user)
	}
}
