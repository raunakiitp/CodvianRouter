package main

// `codvian-router orgs` — organization / team / RBAC management through
// the running gateway's HTTP API. Every subcommand is one request to
// the SAME P3-A routes the dashboard and the HTTP API already use
// (the authoritative path list is the guard-tier table in
// internal/server/guard.go); the CLI never re-implements an org rule.
//
//	orgs list                            GET  /api/org
//	orgs create <id> <name>              POST /api/org                       (admin key)
//	orgs team-create <id> <org> <name>   POST /api/org/teams                 (admin key)
//	orgs bind <team> <key>               POST /api/org/teams/{team}/bind     (admin key)
//	orgs unbind <team> <key>             POST /api/org/teams/{team}/unbind?key_id={key}
//	orgs role-set <team> <member> <role> POST /api/org/teams/{team}/roles    (admin key)
//	orgs role-list <team>                GET  /api/org/teams/{team}/roles
//	orgs audit [limit]                   GET  /api/org/audit?limit={limit}
//
// The target gateway and the credential resolve exactly like the other
// gateway-management verbs (--key else CODVIAN_ROUTER_GATEWAY_KEY; the
// local gateway unless --remote/--host). When no gateway is reachable
// the verb fails honestly (non-zero, naming `codvian-router serve`).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
)

func runOrgs(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: orgs requires an action: list, create, team-create, bind, unbind, role-set, role-list, audit")
		return 2
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs list")
			return 2
		}
		return runOrgsList(opts)
	case "create":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs create <org-id> <name> [--budget USD]")
			return 2
		}
		return runOrgsCreate(opts, args[1], args[2])
	case "team-create":
		if len(args) != 4 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs team-create <team-id> <org-id> <name> [--budget USD]")
			return 2
		}
		return runOrgsTeamCreate(opts, args[1], args[2], args[3])
	case "bind":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs bind <team-id> <key-id>")
			return 2
		}
		return runOrgsBind(opts, args[1], args[2])
	case "unbind":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs unbind <team-id> <key-id>")
			return 2
		}
		return runOrgsUnbind(opts, args[1], args[2])
	case "role-set":
		if len(args) != 4 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs role-set <team-id> <member> <role>")
			return 2
		}
		return runOrgsRoleSet(opts, args[1], args[2], args[3])
	case "role-list":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs role-list <team-id>")
			return 2
		}
		return runOrgsRoleList(opts, args[1])
	case "audit":
		limit := 0
		switch len(args) {
		case 1:
			// default: let the gateway apply its own (200)
		case 2:
			n, err := strconv.Atoi(args[1])
			if err != nil || n <= 0 {
				fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs audit [limit] (limit must be a positive integer)")
				return 2
			}
			limit = n
		default:
			fmt.Fprintln(os.Stderr, "codvian-router: usage: orgs audit [limit]")
			return 2
		}
		return runOrgsAudit(opts, limit)
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown orgs action %q (want list, create, team-create, bind, unbind, role-set, role-list, audit)\n", args[0])
		return 2
	}
}

// runOrgsList lists orgs, teams and (non-sensitive) bindings from
// GET /api/org. The route is management-tier, so the key is sent when
// the caller supplied one.
func runOrgsList(opts options) int {
	cli, rc := gatewayClientOrExit("orgs list", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/api/org", nil)
	if err != nil {
		return gatewayUnreachable("orgs list", cli.base, err)
	}
	return reportGatewayAnswer("orgs list", status, body)
}

// runOrgsCreate bootstraps/creates an org via POST /api/org.
func runOrgsCreate(opts options, id, name string) int {
	cli, rc := gatewayClientOrExit("orgs create", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("orgs create", cli.key); rc != 0 {
		return rc
	}
	body := map[string]any{"id": id, "name": name}
	if opts.keyBudgetUSD > 0 {
		body["default_budget_usd"] = opts.keyBudgetUSD
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: orgs create: %v\n", err)
		return 1
	}
	status, resp, err := cli.do(http.MethodPost, "/api/org", payload)
	if err != nil {
		return gatewayUnreachable("orgs create", cli.base, err)
	}
	return reportGatewayAnswer("orgs create", status, resp)
}

// runOrgsTeamCreate creates a team under an org via POST /api/org/teams.
func runOrgsTeamCreate(opts options, teamID, orgID, name string) int {
	cli, rc := gatewayClientOrExit("orgs team-create", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("orgs team-create", cli.key); rc != 0 {
		return rc
	}
	body := map[string]any{"id": teamID, "org_id": orgID, "name": name}
	if opts.keyBudgetUSD > 0 {
		body["budget_usd"] = opts.keyBudgetUSD
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: orgs team-create: %v\n", err)
		return 1
	}
	status, resp, err := cli.do(http.MethodPost, "/api/org/teams", payload)
	if err != nil {
		return gatewayUnreachable("orgs team-create", cli.base, err)
	}
	return reportGatewayAnswer("orgs team-create", status, resp)
}

// runOrgsBind binds a gateway key to a team via
// POST /api/org/teams/{team}/bind. The body carries both ids so the
// route works whether or not the mux resolved the {id} placeholder.
func runOrgsBind(opts options, teamID, keyID string) int {
	cli, rc := gatewayClientOrExit("orgs bind", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("orgs bind", cli.key); rc != 0 {
		return rc
	}
	payload, err := json.Marshal(map[string]any{"team_id": teamID, "key_id": keyID})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: orgs bind: %v\n", err)
		return 1
	}
	status, body, err := cli.do(http.MethodPost, "/api/org/teams/"+urlPathEscape(teamID)+"/bind", payload)
	if err != nil {
		return gatewayUnreachable("orgs bind", cli.base, err)
	}
	return reportGatewayAnswer("orgs bind", status, body)
}

// runOrgsUnbind removes the binding of a key from a team via
// POST /api/org/teams/{team}/unbind?key_id={key} (the route reads the
// key from the query, not the body).
func runOrgsUnbind(opts options, teamID, keyID string) int {
	cli, rc := gatewayClientOrExit("orgs unbind", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("orgs unbind", cli.key); rc != 0 {
		return rc
	}
	path := "/api/org/teams/" + urlPathEscape(teamID) + "/unbind?key_id=" + url.QueryEscape(keyID)
	status, body, err := cli.do(http.MethodPost, path, nil)
	if err != nil {
		return gatewayUnreachable("orgs unbind", cli.base, err)
	}
	return reportGatewayAnswer("orgs unbind", status, body)
}

// runOrgsRoleSet sets the role of a member on a team via
// POST /api/org/teams/{team}/roles.
func runOrgsRoleSet(opts options, teamID, member, role string) int {
	cli, rc := gatewayClientOrExit("orgs role-set", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("orgs role-set", cli.key); rc != 0 {
		return rc
	}
	payload, err := json.Marshal(map[string]any{"member": member, "role": role})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: orgs role-set: %v\n", err)
		return 1
	}
	status, body, err := cli.do(http.MethodPost, "/api/org/teams/"+urlPathEscape(teamID)+"/roles", payload)
	if err != nil {
		return gatewayUnreachable("orgs role-set", cli.base, err)
	}
	return reportGatewayAnswer("orgs role-set", status, body)
}

// runOrgsRoleList lists the roles on a team via
// GET /api/org/teams/{team}/roles.
func runOrgsRoleList(opts options, teamID string) int {
	cli, rc := gatewayClientOrExit("orgs role-list", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/api/org/teams/"+urlPathEscape(teamID)+"/roles", nil)
	if err != nil {
		return gatewayUnreachable("orgs role-list", cli.base, err)
	}
	return reportGatewayAnswer("orgs role-list", status, body)
}

// runOrgsAudit shows the org audit-log tail from GET /api/org/audit.
// A zero limit omits ?limit= so the gateway applies its own default.
func runOrgsAudit(opts options, limit int) int {
	cli, rc := gatewayClientOrExit("orgs audit", opts)
	if cli == nil {
		return rc
	}
	path := "/api/org/audit"
	if limit > 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	status, body, err := cli.do(http.MethodGet, path, nil)
	if err != nil {
		return gatewayUnreachable("orgs audit", cli.base, err)
	}
	return reportGatewayAnswer("orgs audit", status, body)
}
