package diet

import (
	"strings"
	"testing"

	"github.com/jorden-parker/claude-config-cli/internal/schema"
)

func TestRecommendationKeysAreCurrentInCatalogue(t *testing.T) {
	catalogue, err := schema.Parse(schema.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	for _, recommendation := range Recs {
		for _, key := range recommendation.Keys {
			if variableName, isVariable := strings.CutPrefix(key, "env."); isVariable {
				if catalogue.EnvVar(variableName) == nil {
					t.Errorf("%s: the docs no longer list environment variable %s", recommendation.ID, variableName)
				}
				continue
			}
			if setting := catalogue.Get(key); setting == nil || setting.Removed {
				t.Errorf("%s: the docs no longer list setting %s as current", recommendation.ID, key)
			}
		}
	}
}
