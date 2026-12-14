// G30 — registration and wiring for the 75 new tools.
//
// The whole G30 surface is table-driven: each family file contributes
// a []g30ToolDef, and the init below declares each tool's scopes
// first (RegisterToolScopes — required before the tool can be added;
// RegisterTool panics on a tool with no declared scopes) and then
// adds the tool with RegisterTool. Enforcement semantics are
// unchanged: every G30 tool requires its declared mcp: scopes, AND
// semantics, denial -32002, audit-logged like every other tool.
//
// Engines are wired on the Server by the transport that owns them
// (WithVaultIndex, WithGameStore, WithCorpusIndex, WithProxyPool).
// A nil engine means the process genuinely has none — the family's
// handlers answer with an honest "not wired in this process" error
// rather than fabricating empty-looking success.
package mcp

import "fmt"

// g30ToolDef is one G30 tool's registration row.
type g30ToolDef struct {
	name    string
	desc    string
	schema  map[string]any
	scopes  []string
	handler toolHandler
}

// g30Families returns every G30 family table, in the order the lane
// added them.
func g30Families() [][]g30ToolDef {
	return [][]g30ToolDef{
		vaultTools(),                // 22
		kbTools(),                   // 6
		gamificationTools(),         // 8
		pluginTools(),               // 8
		poolTools(),                 // 6
		corpusTools(),               // 3
		repoTools(),                 // 3
		webTools(),                  // 3
		proxyTools(),                // 3
		ccrTools(),                  // 6
		singleTools(),               // 7
		agentSkillsTools(),          // 3
		skillsTools(),               // 3
		radarTools(),                // 3
		compressionConfigureTools(), // 3
	}
}

// g30AllTools flattens the family tables and sanity-checks the
// invariant the lane is built on: every tool names itself, carries a
// schema and declares at least one known scope. A violation is a
// programmer error and panics at startup, exactly like the other
// registration panics.
func g30AllTools() []g30ToolDef {
	var out []g30ToolDef
	seen := map[string]bool{}
	for _, fam := range g30Families() {
		for _, t := range fam {
			if t.name == "" || t.handler == nil || len(t.scopes) == 0 {
				panic(fmt.Sprintf("g30 tool %q: incomplete registration row", t.name))
			}
			for _, sc := range t.scopes {
				if !IsKnownScope(sc) {
					panic(fmt.Sprintf("g30 tool %q: unknown scope %q", t.name, sc))
				}
			}
			if seen[t.name] {
				panic(fmt.Sprintf("g30 tool %q registered twice", t.name))
			}
			seen[t.name] = true
			out = append(out, t)
		}
	}
	return out
}

// init adds the G30 surface to the shared registry: scopes are
// declared via RegisterToolScopes first, then each tool is added
// with RegisterTool — a tool can never be reachable without its
// scope assignment (see mcp.go).
func init() {
	for _, t := range g30AllTools() {
		RegisterToolScopes(t.name, t.scopes...)
		RegisterTool(Tool{Name: t.name, Description: t.desc, InputSchema: t.schema}, t.handler)
	}
}

// optIntArg reads an optional numeric argument. JSON numbers arrive
// as float64; a non-integral value or a wrong type is invalid input.
func g30OptInt(args map[string]any, key string) (int, string) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, ""
	}
	n, ok := v.(float64)
	if !ok {
		return 0, fmt.Sprintf("%s: must be a number", key)
	}
	if n != float64(int64(n)) {
		return 0, fmt.Sprintf("%s: must be an integer", key)
	}
	return int(n), ""
}

// --- engine wiring options -----------------------------------------------

// WithVaultIndex wires the on-disk vault engine into the server and
// returns it, for chaining. The stdio transport wires it from
// CODVIAN_VAULT_ROOT; serve mode may too. Nil (the default) means
// the vault tools answer that no vault is wired in this process.
func (s *Server) WithVaultIndex(v *VaultIndex) *Server {
	s.vault = v
	return s
}

// WithGameStore wires the persisted gamification event store.
func (s *Server) WithGameStore(g *GameStore) *Server {
	s.game = g
	return s
}

// WithCorpusIndex wires the persisted local-corpus index.
func (s *Server) WithCorpusIndex(c *CorpusIndex) *Server {
	s.corpus = c
	return s
}

// WithProxyPool wires the egress proxy pool.
func (s *Server) WithProxyPool(p *ProxyPool) *Server {
	s.proxypool = p
	return s
}

// WithAgentSkillStore wires the agent-skill store into the server and
// returns it, for chaining. Nil (the default) means the agent-skills
// tools answer that no store is wired in this process.
func (s *Server) WithAgentSkillStore(st *AgentSkillStore) *Server {
	// The store is held on the Source via the optional
	// AgentSkillStoreSource capability; the Server itself doesn't
	// store it (tools read it through s.src). We keep the method
	// for API symmetry with the other engine wiring options.
	_ = st
	return s
}
