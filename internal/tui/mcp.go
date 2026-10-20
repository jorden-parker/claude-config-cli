package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/jorden-parker/claude-config-cli/internal/mcp"
	"github.com/jorden-parker/claude-config-cli/internal/schema"
	"github.com/jorden-parker/claude-config-cli/internal/store"
)

const mcpSection = "MCP"
const mcpServerPrefix = "mcp.servers."
const mcpDocURL = "https://code.claude.com/docs/en/mcp"

var approvalScopes = []store.Scope{store.ScopeManaged, store.ScopeLocal, store.ScopeProject, store.ScopeUser}

func isMCPServer(st *schema.Setting) bool {
	return st != nil && strings.HasPrefix(st.Key, mcpServerPrefix)
}

func (m *model) mcpServerItems() []list.Item {
	var out []list.Item
	for _, srv := range mcp.List(m.files, m.cwd) {
		st := &schema.Setting{Key: mcpServerPrefix + srv.Name, Section: mcpSection, Kind: schema.KindBool, ScopeClass: schema.ScopeAny, Desc: mcpDesc(srv)}
		if srv.Source != mcp.SourceProject {
			st.Global = true
		}
		it := item{st: st, tool: true, name: srv.Name, mcp: &srv}
		if sc, off := mcp.DisabledIn(srv, m.files, m.cwd); off {
			it.off, it.scope = true, string(sc)
		}
		out = append(out, it)
	}
	return out
}

func mcpDesc(srv mcp.Server) string {
	var desc string
	switch srv.Source {
	case mcp.SourceProject:
		desc = "Defined in .mcp.json. Off = listed in disabledMcpjsonServers."
	case mcp.SourceUser:
		desc = "Added with claude mcp add (user scope). Off = turned off for this project, as /mcp records it."
	default:
		desc = "Defined for this project in ~/.claude.json. Off = turned off for this project, as /mcp records it."
	}
	if srv.AlwaysLoad {
		desc += " Loads all its tools at startup (alwaysLoad)."
	}
	return desc
}

func (m *model) toggleMCP(it item) tea.Cmd {
	srv := *it.mcp
	sc := m.targetScope(it.st)
	f, ok := m.editableFile(sc)
	if !ok {
		return nil
	}
	var data map[string]any
	if err := jsonUnmarshal(store.Format(f.Data), &data); err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	updated := *f
	updated.Data = data
	off, err := mcp.Toggle(&updated, m.cwd, srv)
	if err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	if err := updated.Save(); err != nil {
		m.setStatus("Save failed: "+err.Error(), true)
		return nil
	}
	m.files[sc] = &updated
	state := "on"
	if off {
		state = "off"
	}
	msg := fmt.Sprintf("Turned %s %s in %s", srv.Name, state, tildify(f.Path))
	if !off {
		if other, still := mcp.DisabledIn(srv, m.files, m.cwd); still {
			msg += fmt.Sprintf(". Still off: the %s file also lists it", other)
		}
	}
	msg += ". Restart Claude Code to apply"
	m.setStatus(msg, false)
	return m.afterWrite()
}

func (m *model) mcpDoc(it item, w int) string {
	s := m.st
	srv := *it.mcp
	state := s.ok.Render("on")
	if _, off := mcp.DisabledIn(srv, m.files, m.cwd); off {
		state = s.err.Render("off")
	}
	var b strings.Builder
	b.WriteString(s.title.Render(srv.Name) + "\n" + s.subtle.Render("MCP server  ") + state + "\n\n")
	b.WriteString(docDescription(s, it.st, w))
	b.WriteString(s.label.Render("Where it's turned off") + "\n")
	if srv.Source == mcp.SourceProject {
		for _, sc := range approvalScopes {
			b.WriteString(m.mcpFileLine(srv, sc, w) + "\n")
		}
	} else {
		b.WriteString(m.mcpGlobalLine(srv, w) + "\n")
	}
	wrap := lipgloss.NewStyle().Width(w)
	b.WriteString("\n" + wrap.Render(fmt.Sprintf("Press tab or enter to turn %s on or off in the target file. Restart Claude Code to apply.", srv.Name)) + "\n\n")
	if srv.Source == mcp.SourceProject {
		b.WriteString(s.subtle.Render(wrap.Render("Turning it off also removes it from enabledMcpjsonServers in the same file, so one file never both approves and rejects it. Approvals are shown here and never added by ccfg.")) + "\n\n")
	}
	b.WriteString(s.subtle.Render(wrap.Render("Plugin servers, claude.ai connectors, and managed servers are not listed here; use /mcp in Claude Code for those.")) + "\n\n")
	b.WriteString(s.accent.Render(mcpDocURL) + "\n")
	return b.String()
}

func (m *model) mcpFileLine(srv mcp.Server, sc store.Scope, w int) string {
	s := m.st
	label := s.value.Render(fmt.Sprintf("%-9s", sc))
	if sc == m.scope {
		label = s.accent.Bold(true).Render(fmt.Sprintf("%-9s", sc))
	}
	one := map[store.Scope]*store.File{sc: m.files[sc]}
	val := s.faint.Render("–")
	if _, off := mcp.DisabledIn(srv, one, m.cwd); off {
		val = s.err.Render("disabled")
	} else if _, approved := mcp.Approved(srv, one); approved {
		val = s.ok.Render("approved")
	}
	line := "  " + label + " " + val
	tag := ""
	switch {
	case sc == m.scope:
		tag = s.accent.Render("◂ target file")
	case sc == store.ScopeManaged:
		tag = s.subtle.Render("read-only")
	}
	if tag != "" {
		line += strings.Repeat(" ", max(2, w-lipgloss.Width(line)-lipgloss.Width(tag))) + tag
	}
	return line
}

func (m *model) mcpGlobalLine(srv mcp.Server, w int) string {
	s := m.st
	val := s.faint.Render("–")
	if _, off := mcp.DisabledIn(srv, m.files, m.cwd); off {
		val = s.err.Render("off")
	}
	return "  " + s.value.Render(fmt.Sprintf("%-9s", store.ScopeGlobal)) + " " + val + "  " + s.subtle.Render("~/.claude.json · this project's record")
}
