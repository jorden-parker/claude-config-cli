package tui

import (
	"testing"

	"github.com/jorden-parker/claude-config-cli/internal/schema"
)

func TestEnvChoicesNameDocumentedVariables(t *testing.T) {
	catalogue, err := schema.Parse(schema.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	for variableName := range envChoices {
		if catalogue.EnvVar(variableName) == nil {
			t.Errorf("the docs no longer list environment variable %s", variableName)
		}
	}
}
