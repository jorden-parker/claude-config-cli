package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/store"
	"github.com/jorden-parker/claude-config-cli/internal/value"
)

func loadEmbeddedCatalogue(t *testing.T) *schema.Schema {
	t.Helper()
	catalogue, err := schema.Parse(schema.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	return catalogue
}

func buildCatalogueWithModelRemoved(t *testing.T) *schema.Schema {
	t.Helper()
	var document map[string]any
	if err := json.Unmarshal(schema.Embedded(), &document); err != nil {
		t.Fatal(err)
	}
	for _, entry := range document["settings"].([]any) {
		setting := entry.(map[string]any)
		if setting["key"] == "model" {
			setting["removed"] = true
		}
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := schema.Parse(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return catalogue
}

func openUserSettings(t *testing.T, document string) *store.File {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Open(store.ScopeUser, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestLowCostDefaultsAreCurrentInCatalogue(t *testing.T) {
	catalogue := loadEmbeddedCatalogue(t)
	if len(LowCost) == 0 {
		t.Fatal("the low-cost profile is empty")
	}
	for _, lowCostDefault := range LowCost {
		if reason := explainWhyInactive(catalogue, lowCostDefault.Key, store.ScopeUser); reason != "" {
			t.Errorf("%s: %s", lowCostDefault.Key, reason)
		}
		if lowCostDefault.Reason == "" || !strings.HasPrefix(lowCostDefault.DocURL, "https://code.claude.com/docs/en/") {
			t.Errorf("%s needs a reason and an official docs link", lowCostDefault.Key)
		}
		if strings.HasPrefix(lowCostDefault.Key, "env.") {
			if _, isText := lowCostDefault.Value.(string); !isText {
				t.Errorf("%s: environment values are strings", lowCostDefault.Key)
			}
			continue
		}
		setting := catalogue.Get(lowCostDefault.Key)
		if setting == nil {
			continue
		}
		parsed, err := value.Parse(setting, value.Text(setting, lowCostDefault.Value))
		if err != nil || !reflect.DeepEqual(parsed, lowCostDefault.Value) {
			t.Errorf("%s = %v is not a documented value: parsed %v, %v", lowCostDefault.Key, lowCostDefault.Value, parsed, err)
		}
	}
}

func TestApplyOverridesDeclaredSettingsAndKeepsTheRest(t *testing.T) {
	file := openUserSettings(t, `{"theme":"dark","model":"opus","env":{"FOO":"bar","CLAUDE_CODE_SUBAGENT_MODEL":"opus"},"permissions":{"allow":["Bash(ls)"]}}`)

	outcomes := Apply(file, LowCost, loadEmbeddedCatalogue(t))

	if len(outcomes) != len(LowCost) {
		t.Fatalf("%d outcomes for %d defaults", len(outcomes), len(LowCost))
	}
	for _, lowCostDefault := range LowCost {
		if stored, _ := file.Get(lowCostDefault.Key); !reflect.DeepEqual(stored, lowCostDefault.Value) {
			t.Errorf("%s = %v, want %v", lowCostDefault.Key, stored, lowCostDefault.Value)
		}
	}
	for key, want := range map[string]any{"theme": "dark", "env.FOO": "bar"} {
		if kept, _ := file.Get(key); kept != want {
			t.Errorf("%s = %v, want it kept as %v", key, kept, want)
		}
	}
	if allow, _ := file.Get("permissions.allow"); !reflect.DeepEqual(allow, []any{"Bash(ls)"}) {
		t.Errorf("permissions.allow = %v", allow)
	}
	for _, outcome := range outcomes {
		if outcome.SkipReason != "" {
			t.Errorf("%s skipped: %s", outcome.Key, outcome.SkipReason)
		}
		if outcome.Key == "model" && (!outcome.HasPrevious || outcome.Previous != "opus") {
			t.Errorf("model outcome = %+v", outcome)
		}
		if outcome.Key == "effortLevel" && outcome.HasPrevious {
			t.Errorf("effortLevel had no previous value: %+v", outcome)
		}
	}
}

func TestApplySkipsWhatTheCatalogueNoLongerLists(t *testing.T) {
	file := openUserSettings(t, `{"model":"opus"}`)
	defaults := append([]Default{{Key: "env.NOT_A_DOCUMENTED_VARIABLE", Value: "1"}, {Key: "notADocumentedSetting", Value: true}}, LowCost...)

	outcomes := Apply(file, defaults, buildCatalogueWithModelRemoved(t))

	skipped := map[string]string{}
	for _, outcome := range outcomes {
		if outcome.SkipReason != "" {
			skipped[outcome.Key] = outcome.SkipReason
		}
	}
	if len(skipped) != 3 || skipped["model"] == "" || skipped["env.NOT_A_DOCUMENTED_VARIABLE"] == "" || skipped["notADocumentedSetting"] == "" {
		t.Fatalf("skipped = %v", skipped)
	}
	if model, _ := file.Get("model"); model != "opus" {
		t.Errorf("model = %v, want the user's value left alone", model)
	}
	if _, isSet := file.Get("notADocumentedSetting"); isSet {
		t.Error("an undocumented setting was written")
	}
}

func TestApplySkipsSettingsTheScopeCannotHold(t *testing.T) {
	file := openUserSettings(t, `{}`)
	file.Scope = store.ScopeGlobal

	for _, outcome := range Apply(file, LowCost, loadEmbeddedCatalogue(t)) {
		if outcome.SkipReason == "" {
			t.Errorf("%s was written to the global file", outcome.Key)
		}
	}
}

func TestRemoveDeletesProfileValuesAndKeepsChangedOnes(t *testing.T) {
	file := openUserSettings(t, `{"theme":"dark","env":{"FOO":"bar"}}`)
	Apply(file, LowCost, loadEmbeddedCatalogue(t))
	if err := file.Set("model", "opus"); err != nil {
		t.Fatal(err)
	}

	outcomes := Remove(file, LowCost)

	if len(outcomes) != len(LowCost) {
		t.Fatalf("%d outcomes for %d defaults", len(outcomes), len(LowCost))
	}
	if model, _ := file.Get("model"); model != "opus" {
		t.Errorf("model = %v, want the value changed after install left alone", model)
	}
	for _, lowCostDefault := range LowCost[1:] {
		if leftover, isSet := file.Get(lowCostDefault.Key); isSet {
			t.Errorf("%s = %v is still set", lowCostDefault.Key, leftover)
		}
	}
	if theme, _ := file.Get("theme"); theme != "dark" {
		t.Errorf("theme = %v, want it kept", theme)
	}
	if kept, _ := file.Get("env.FOO"); kept != "bar" {
		t.Errorf("env.FOO = %v, want it kept", kept)
	}
	if outcomes[0].SkipReason == "" || outcomes[1].SkipReason != "" {
		t.Errorf("model should be skipped and effortLevel removed: %+v", outcomes[:2])
	}
}

func TestRemoveLeavesNoEmptyEnvironmentBehind(t *testing.T) {
	file := openUserSettings(t, `{}`)
	Apply(file, LowCost, loadEmbeddedCatalogue(t))

	Remove(file, LowCost)

	if len(file.Data) != 0 {
		t.Errorf("settings after install and uninstall = %v, want empty", file.Data)
	}
}

func TestRemoveSkipsSettingsThatAreNotSet(t *testing.T) {
	file := openUserSettings(t, `{"theme":"dark"}`)

	for _, outcome := range Remove(file, LowCost) {
		if outcome.SkipReason == "" || outcome.HasPrevious {
			t.Errorf("%s should be skipped as not set: %+v", outcome.Key, outcome)
		}
	}
}
