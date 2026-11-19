package profile

import (
	"reflect"
	"strings"

	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

type Default struct {
	Key    string
	Value  any
	Reason string
	DocURL string
}

const docsBase = "https://code.claude.com/docs/en/"

var LowCost = []Default{
	{
		Key:    "model",
		Value:  "sonnet",
		Reason: "Sonnet handles most coding tasks and costs less than Opus; Haiku is documented for simple tasks only",
		DocURL: docsBase + "costs#choose-the-right-model",
	},
	{
		Key:    "effortLevel",
		Value:  "medium",
		Reason: "the documented level for cost-sensitive work, and thinking is billed as output tokens. Current models already default to it, so this replaces a higher default; a level saved with /effort for a model still wins",
		DocURL: docsBase + "settings-reference#effortlevel",
	},
	{
		Key:    "fastMode",
		Value:  false,
		Reason: "fast mode trades a higher cost per token for speed",
		DocURL: docsBase + "settings-reference#fastmode",
	},
	{
		Key:    "promptSuggestionEnabled",
		Value:  false,
		Reason: "each suggestion is an extra model request after every response",
		DocURL: docsBase + "costs#background-token-usage",
	},
	{
		Key:    "awaySummaryEnabled",
		Value:  false,
		Reason: "the session recap uses tokens while you are idle",
		DocURL: docsBase + "costs#background-token-usage",
	},
	{
		Key:    "env.CLAUDE_CODE_SUBAGENT_MODEL",
		Value:  "haiku",
		Reason: "subagents without a model of their own run on Haiku instead of inheriting the session model",
		DocURL: docsBase + "sub-agents#choose-a-model",
	},
	{
		Key:    "env.CLAUDE_CODE_DISABLE_TERMINAL_TITLE",
		Value:  "1",
		Reason: "skips the background request that generates a session title",
		DocURL: docsBase + "env-vars",
	},
}

type Outcome struct {
	Key         string
	Value       any
	Previous    any
	HasPrevious bool
	SkipReason  string
}

func Apply(file *store.File, defaults []Default, catalogue *schema.Schema) []Outcome {
	outcomes := make([]Outcome, 0, len(defaults))
	for _, profileDefault := range defaults {
		outcome := Outcome{Key: profileDefault.Key, Value: profileDefault.Value}
		outcome.Previous, outcome.HasPrevious = file.Get(profileDefault.Key)
		outcome.SkipReason = explainWhyInactive(catalogue, profileDefault.Key, file.Scope)
		if outcome.SkipReason == "" {
			if err := file.Set(profileDefault.Key, profileDefault.Value); err != nil {
				outcome.SkipReason = err.Error()
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func Remove(file *store.File, defaults []Default) []Outcome {
	outcomes := make([]Outcome, 0, len(defaults))
	for _, profileDefault := range defaults {
		outcome := Outcome{Key: profileDefault.Key, Value: profileDefault.Value}
		outcome.Previous, outcome.HasPrevious = file.Get(profileDefault.Key)
		switch {
		case !outcome.HasPrevious:
			outcome.SkipReason = "not set"
		case !reflect.DeepEqual(outcome.Previous, profileDefault.Value):
			outcome.SkipReason = "not the profile's value"
		default:
			file.Unset(profileDefault.Key)
			if environment, isObject := file.Data["env"].(map[string]any); isObject && len(environment) == 0 {
				file.Unset("env")
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func explainWhyInactive(catalogue *schema.Schema, key string, scope store.Scope) string {
	settingKey := key
	if variableName, isVariable := strings.CutPrefix(key, "env."); isVariable {
		if catalogue.EnvVar(variableName) == nil {
			return "the docs no longer list this environment variable"
		}
		settingKey = "env"
	}
	setting := catalogue.Get(settingKey)
	switch {
	case setting == nil:
		return "the docs no longer list this setting"
	case setting.Removed:
		return "removed from Claude Code: " + setting.Deprecated
	case setting.Deprecated != "":
		return "deprecated: " + setting.Deprecated
	case !store.Allowed(setting, scope):
		return "Claude Code does not read it from " + string(scope) + " settings"
	}
	return ""
}
