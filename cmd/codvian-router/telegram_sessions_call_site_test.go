package main

// G32 call-site guard: the SHIPPED serve stack must install the
// Telegram session-persistence path itself, so a committed Telegram
// session is durable across a gateway restart in production.
//
// The guard parses the production source (main.go) and asserts the
// server.WithTelegramSessionsPath(...) call site is present inside
// runServe, with the data-dir session file as its argument. Removing
// that line from main.go makes this test FAIL — it is the regression
// guard for the production call site itself, not for a test seam.
//
// Bite proof (executed against the production call site):
//
//  1. Delete the server.WithTelegramSessionsPath(...) line from
//     cmd/codvian-router/main.go (the production construction path).
//  2. Run: go test ./cmd/codvian-router/ -run TestTelegramSessionsPathCallSite -v
//     → FAILS (exit 1): the guard detects the removal.
//  3. Restore the line.
//  4. Run the same test → PASSES (exit 0).

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
	"testing"
)

func TestTelegramSessionsPathCallSite(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parsing main.go: %v", err)
	}

	// Find the production serve path: runServe builds the server.
	var runServe *ast.FuncDecl
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runServe" {
			continue
		}
		runServe = fn
		break
	}
	if runServe == nil {
		t.Fatal("runServe not found in main.go")
	}

	// Walk runServe for the server.WithTelegramSessionsPath(...) call.
	found := false
	arg := ""
	ast.Inspect(runServe.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "WithTelegramSessionsPath" {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "server" {
			return true
		}
		found = true
		if len(call.Args) == 1 {
			var b strings.Builder
			if err := printer.Fprint(&b, fset, call.Args[0]); err == nil {
				arg = b.String()
			}
		}
		return false
	})

	if !found {
		t.Fatal("call-site guard: runServe no longer calls server.WithTelegramSessionsPath — the Telegram session persistence path is not installed in production, so committed sessions do not survive a restart")
	}
	if !strings.Contains(arg, "telegram-sessions.json") {
		t.Errorf("call-site guard: server.WithTelegramSessionsPath(%s) does not point at the telegram-sessions.json file", arg)
	}
	if !strings.Contains(arg, "DataDir") {
		t.Errorf("call-site guard: server.WithTelegramSessionsPath(%s) is not rooted in the configured data dir", arg)
	}
}
