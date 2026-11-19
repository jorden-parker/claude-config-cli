package tui

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jorden-parker/claude-config-cli/internal/profile"
	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

const profileSection = "Low-cost profile"

const profileKeyPrefix = "profile."

func isProfile(setting *schema.Setting) bool {
	return setting != nil && setting.Section == profileSection
}

func (m *model) isProfileValueInTarget(profileDefault profile.Default) bool {
	file := m.files[m.scope]
	if file == nil {
		return false
	}
	stored, isSet := file.Get(profileDefault.Key)
	return isSet && reflect.DeepEqual(stored, profileDefault.Value)
}

func (m *model) profileItems() []list.Item {
	rows := make([]list.Item, 0, len(profile.LowCost)+1)
	rows = append(rows, item{header: true})
	installedCount := 0
	for _, profileDefault := range profile.LowCost {
		state := "not installed"
		if m.isProfileValueInTarget(profileDefault) {
			installedCount++
			state = "installed"
		}
		setting := &schema.Setting{Key: profileKeyPrefix + profileDefault.Key, Section: profileSection, Kind: schema.KindGroup, ScopeClass: schema.ScopeAny, Desc: profileDefault.Reason}
		rows = append(rows, item{name: profileDefault.Key, st: setting, val: store.Format(profileDefault.Value), scope: state})
	}
	rows[0] = item{header: true, section: fmt.Sprintf("%d of %d installed in the %s file", installedCount, len(profile.LowCost), m.scope)}
	return rows
}

func (m *model) selectedProfileDefault() (profile.Default, bool) {
	setting := m.selected()
	if !isProfile(setting) {
		return profile.Default{}, false
	}
	selectedKey := strings.TrimPrefix(setting.Key, profileKeyPrefix)
	position := slices.IndexFunc(profile.LowCost, func(profileDefault profile.Default) bool { return profileDefault.Key == selectedKey })
	if position < 0 {
		return profile.Default{}, false
	}
	return profile.LowCost[position], true
}

func (m *model) profileInstall() tea.Cmd {
	writtenCount, replacedCount := 0, 0
	file, isSaved := m.rewrite(m.scope, func(file *store.File) error {
		for _, outcome := range profile.Apply(file, profile.LowCost, m.sch) {
			if outcome.SkipReason != "" {
				continue
			}
			writtenCount++
			if outcome.HasPrevious && !reflect.DeepEqual(outcome.Previous, outcome.Value) {
				replacedCount++
			}
		}
		if writtenCount == 0 {
			return fmt.Errorf("Claude Code reads none of the low-cost profile from the %s file. Press s to pick another file.", m.scope)
		}
		return nil
	})
	if !isSaved {
		return nil
	}
	m.setStatus(fmt.Sprintf("Installed %d of %d low-cost settings in %s, replacing %d of your values. u uninstalls.", writtenCount, len(profile.LowCost), tildify(file.Path), replacedCount), false)
	return m.afterWrite()
}

func (m *model) profileUninstall() tea.Cmd {
	removedCount, keptCount := 0, 0
	file, isSaved := m.rewrite(m.scope, func(file *store.File) error {
		for _, outcome := range profile.Remove(file, profile.LowCost) {
			switch {
			case outcome.SkipReason == "":
				removedCount++
			case outcome.HasPrevious:
				keptCount++
			}
		}
		if removedCount == 0 {
			return errors.New("The low-cost profile is not installed in the " + string(m.scope) + " file. Nothing to remove.")
		}
		return nil
	})
	if !isSaved {
		return nil
	}
	m.setStatus(fmt.Sprintf("Uninstalled the low-cost profile from %s: removed %d settings, kept %d you changed.", tildify(file.Path), removedCount, keptCount), false)
	return m.afterWrite()
}

func (m *model) profileDoc(width int) string {
	profileDefault, isFound := m.selectedProfileDefault()
	if !isFound {
		return ""
	}
	look := m.st
	wrap := lipgloss.NewStyle().Width(width)
	state := look.faint.Render("○ not installed")
	if m.isProfileValueInTarget(profileDefault) {
		state = look.ok.Render("● installed")
	}
	var doc strings.Builder
	doc.WriteString(look.title.Render(profileDefault.Key+" = "+store.Format(profileDefault.Value)) + "\n")
	doc.WriteString(state + "  " + look.subtle.Render("in the "+string(m.scope)+" file") + "\n\n")
	doc.WriteString(look.label.Render("Why") + "\n" + wrap.Render(profileDefault.Reason) + "\n\n")
	doc.WriteString(look.label.Render("Where it's set") + "  " + look.subtle.Render("higher rows win") + "\n")
	doc.WriteString(m.dietLadder(profileDefault.Key, width) + "\n")
	doc.WriteString(look.label.Render("How to apply") + "\n")
	doc.WriteString(wrap.Render(fmt.Sprintf("enter installs all %d settings into the target file (s changes the file). u removes the ones that still hold the profile's value; a value the install replaced is not put back.", len(profile.LowCost))) + "\n\n")
	doc.WriteString(look.accent.Render(profileDefault.DocURL) + "\n")
	return doc.String()
}
