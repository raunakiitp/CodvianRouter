// The `codvian api` entry point over the generated wrapper surface
// (lane G34 item 3): list the per-endpoint wrappers, or call one
// against a running gateway. The wrappers themselves are GENERATED
// (api_wrappers.go) from the single route table; this command only
// dispatches to them.
package cli

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// RunAPI is the `codvian api list|call <WRAPPER>` entry point.
func RunAPI(opts CLIOptions, args []string) int {
	rest, configPath := consumeGlobalFlags(args)
	opts.ConfigPath = configPath
	out := opts.outw()
	errOut := opts.errw()
	if len(rest) == 0 || rest[0] == "--help" || rest[0] == "-h" || rest[0] == "help" {
		fmt.Fprintf(out, `codvian api — the generated per-endpoint gateway wrappers

Usage:
  codvian api list                 list every live route and its wrapper
  codvian api call <WRAPPER> [--arg NAME=VALUE]... [--data JSON]

One wrapper per live route exists, generated from the single route
table (regenerate with: go run ./internal/cli/gen_api_wrappers).
Wrapper names are also plain Go methods on cli.GatewayClient.
`)
		if len(rest) == 0 {
			return 2
		}
		return 0
	}
	switch rest[0] {
	case "list":
		keys := make([]string, 0, len(apiWrapperIndex))
		for k := range apiWrapperIndex {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(out, "%-64s %s\n", k, apiWrapperIndex[k])
		}
		fmt.Fprintf(out, "\n%d routes, %d wrappers\n", len(keys), len(apiWrapperIndex))
		return 0
	case "call":
		return apiCall(opts, rest[1:])
	default:
		fmt.Fprintf(errOut, "codvian api: unknown action %q — supported: list, call\n", rest[0])
		return 2
	}
}

// apiCall resolves one wrapper (by method name or "METHOD PATH" key)
// and calls it against the running gateway with the given path
// parameters and JSON body.
func apiCall(opts CLIOptions, args []string) int {
	errOut := opts.errw()
	if len(args) == 0 {
		fmt.Fprintln(errOut, "codvian api call: needs a wrapper name — `codvian api list` shows them")
		return 2
	}
	var target string
	var params = map[string]string{}
	var data []byte
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--arg":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian api call: --arg needs NAME=VALUE")
				return 2
			}
			k, v, ok := strings.Cut(args[i], "=")
			if !ok {
				fmt.Fprintf(errOut, "codvian api call: --arg %q is not NAME=VALUE\n", args[i])
				return 2
			}
			params[k] = v
		case a == "--data":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian api call: --data needs a JSON value")
				return 2
			}
			if !json.Valid([]byte(args[i])) {
				fmt.Fprintf(errOut, "codvian api call: --data %q is not valid JSON\n", args[i])
				return 2
			}
			data = []byte(args[i])
		default:
			if target != "" {
				fmt.Fprintln(errOut, "codvian api call: only one wrapper can be called at a time")
				return 2
			}
			target = a
		}
	}
	// Accept either the wrapper method name or the "METHOD PATH" key.
	name := apiWrapperIndex[target]
	if name == "" {
		name = target
		if !strings.HasPrefix(name, "Api") {
			fmt.Fprintf(errOut, "codvian api call: unknown wrapper %q — `codvian api list` shows every wrapper and route key\n", target)
			return 2
		}
	}
	gc, _, path, err := gatewayClientFor(opts)
	if err != nil {
		fmt.Fprintf(errOut, "codvian api call: cannot load config %s: %v\n", path, err)
		return 1
	}
	resp, err := invokeWrapper(gc, name, params, data)
	if err != nil {
		fmt.Fprintf(errOut, "codvian api call: %v\n", err)
		return 1
	}
	fmt.Fprintf(opts.outw(), "HTTP %d\n%s\n", resp.Status, string(resp.Body))
	if !resp.OK() {
		return 1
	}
	return 0
}

// invokeWrapper calls the named wrapper via reflection: every
// generated wrapper takes (string path params..., []byte body) and
// returns (*APIResponse, error).
func invokeWrapper(gc *GatewayClient, name string, params map[string]string, data []byte) (*APIResponse, error) {
	m := reflect.ValueOf(gc).MethodByName(name)
	if !m.IsValid() {
		return nil, fmt.Errorf("no wrapper named %s exists (the generated surface may have changed — re-run go run ./internal/cli/gen_api_wrappers)", name)
	}
	t := m.Type()
	in := []reflect.Value{reflect.ValueOf(gc)}
	// Walk the signature: string params in declared order, optional
	// trailing []byte body.
	strParams := make([]string, 0)
	wantBody := false
	for i := 1; i < t.NumIn(); i++ {
		if t.In(i).Kind() == reflect.String {
			strParams = append(strParams, t.In(i).Name())
		} else if t.In(i).Kind() == reflect.Slice {
			wantBody = true
		}
	}
	used := map[string]bool{}
	for _, p := range strParams {
		v, ok := params[p]
		if !ok {
			return nil, fmt.Errorf("wrapper %s needs the path parameter %s — pass --arg %s=VALUE", name, p, p)
		}
		used[p] = true
		in = append(in, reflect.ValueOf(v))
	}
	for k := range params {
		if !used[k] {
			return nil, fmt.Errorf("wrapper %s has no path parameter %s", name, k)
		}
	}
	if wantBody {
		in = append(in, reflect.ValueOf(data))
	}
	out := m.Call(in)
	if len(out) != 2 {
		return nil, fmt.Errorf("wrapper %s returned an unexpected signature", name)
	}
	if e := out[1].Interface(); e != nil {
		return nil, e.(error)
	}
	resp, _ := out[0].Interface().(*APIResponse)
	if resp == nil {
		return nil, fmt.Errorf("wrapper %s returned no response", name)
	}
	return resp, nil
}

// lenBodyParam reports whether t's signature carries a []byte body
// parameter.
func lenBodyParam(t reflect.Type) int {
	for i := 1; i < t.NumIn(); i++ {
		if t.In(i).Kind() == reflect.Slice {
			return 1
		}
	}
	return 0
}
