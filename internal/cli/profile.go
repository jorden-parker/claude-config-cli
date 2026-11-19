package cli

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"

	"github.com/spf13/cobra"

	"github.com/jorden-parker/claude-config-cli/internal/profile"
	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

var settingsPrecedenceLowestFirst = []store.Scope{store.ScopeUser, store.ScopeProject, store.ScopeLocal, store.ScopeManaged}

func profileCmd() *cobra.Command {
	show := &cobra.Command{
		Use:   "profile",
		Short: "Show or install the low-cost settings profile",
		Long: `List the settings of the low-cost profile, each with its reason and the
official page it comes from. Nothing is changed.

  ` + name + ` profile            list the profile
  ` + name + ` profile install    merge it into your user settings`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			for _, lowCostDefault := range profile.LowCost {
				fmt.Fprintf(out, "%s = %s\n  %s\n  %s\n", lowCostDefault.Key, store.Format(lowCostDefault.Value), lowCostDefault.Reason, lowCostDefault.DocURL)
			}
			return nil
		},
	}
	install := &cobra.Command{
		Use:   "install",
		Short: "Merge the low-cost profile into one settings file (default: user settings)",
		Long: `Write every setting of the low-cost profile into one settings file. A setting
the file already has is replaced by the profile's value; every other setting
in the file stays as it is. Environment variables are merged one by one.

A setting the current catalogue marks as removed, deprecated, or unreadable
from that file is skipped. Run "` + name + ` snapshot FILE" first to be able to
undo the install with "` + name + ` restore FILE".`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			scope := store.ScopeUser
			if flagScope != "" {
				parsedScope, err := store.ParseScope(flagScope)
				if err != nil {
					return err
				}
				scope = parsedScope
			}
			file, err := store.Open(scope, cwd())
			if err != nil {
				return err
			}
			outcomes := profile.Apply(file, profile.LowCost, schema.Load())
			written := slices.DeleteFunc(slices.Clone(outcomes), func(outcome profile.Outcome) bool { return outcome.SkipReason != "" })
			if len(written) > 0 {
				if err := file.Save(); err != nil {
					return err
				}
			}
			out := cmd.OutOrStdout()
			for _, outcome := range outcomes {
				fmt.Fprintln(out, describeOutcome(outcome))
			}
			if len(written) == 0 {
				return errors.New("nothing was installed")
			}
			fmt.Fprintf(out, "→ %s\n", file.Path)
			reportOverridingFiles(out, scope, written)
			return nil
		},
	}
	install.Flags().StringVarP(&flagScope, "scope", "s", "", "user | project | local")
	show.AddCommand(install)
	return show
}

func describeOutcome(outcome profile.Outcome) string {
	switch {
	case outcome.SkipReason != "":
		return fmt.Sprintf("skipped %s: %s", outcome.Key, outcome.SkipReason)
	case !outcome.HasPrevious:
		return fmt.Sprintf("%s = %s  (new)", outcome.Key, store.Format(outcome.Value))
	case reflect.DeepEqual(outcome.Previous, outcome.Value):
		return fmt.Sprintf("%s = %s  (unchanged)", outcome.Key, store.Format(outcome.Value))
	}
	return fmt.Sprintf("%s = %s  (was %s)", outcome.Key, store.Format(outcome.Value), store.Format(outcome.Previous))
}

func reportOverridingFiles(out io.Writer, installedScope store.Scope, written []profile.Outcome) {
	files, openErrors := store.OpenAll(cwd())
	installedRank := slices.Index(settingsPrecedenceLowestFirst, installedScope)
	for _, strongerScope := range settingsPrecedenceLowestFirst[installedRank+1:] {
		if openErrors[strongerScope] != nil || files[strongerScope] == nil {
			continue
		}
		for _, outcome := range written {
			strongerValue, isSet := files[strongerScope].Get(outcome.Key)
			if isSet && !reflect.DeepEqual(strongerValue, outcome.Value) {
				fmt.Fprintf(out, "note: %s settings set %s = %s, and Claude Code applies that file over %s settings in this project\n", strongerScope, outcome.Key, store.Format(strongerValue), installedScope)
			}
		}
	}
}
