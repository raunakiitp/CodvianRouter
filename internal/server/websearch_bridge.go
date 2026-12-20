package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/mcp"
	"github.com/raunakiitp/codvian-router/internal/translate"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// bridgeClaudeWebSearch answers a Claude client request that asks for
// the server-side web-search tool: the ROUTER runs the search (the
// client never reaches a search engine directly) and returns the
// Anthropic response shape with the tool_use block, the tool_result
// block and a text answer built from the hits.
//
// It reports handled=true when it answered the request. A request that
// does not ask for the web-search tool is left alone (handled=false)
// so the caller continues with the normal relay path; a search that
// cannot be completed is an honest 503, never a partial answer.
func (s *Server) bridgeClaudeWebSearch(w http.ResponseWriter, raw []byte) bool {
	var probe claudeWebSearchBody
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	if !probe.asksForWebSearch() {
		return false
	}
	var req wire.AnthropicRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return false
	}
	resp, err := translate.BridgeClaudeWebSearch(&req, func(call translate.WebSearchCall) ([]translate.WebSearchResult, error) {
		hits, sErr := mcp.WebSearchResults(context.Background(), call.Query)
		if sErr != nil {
			return nil, sErr
		}
		out := make([]translate.WebSearchResult, 0, len(hits))
		for _, hit := range hits {
			out = append(out, translate.WebSearchResult{Title: hit.Title, URL: hit.URL, Snippet: hit.Snippet})
		}
		return out, nil
	})
	if err != nil {
		if errors.Is(err, translate.ErrWebSearchUnavailable) {
			writeAnthropicError(w, http.StatusServiceUnavailable, "the server-side web search is unavailable")
			return true
		}
		return false
	}
	body, mErr := json.Marshal(resp)
	if mErr != nil {
		writeAnthropicError(w, http.StatusInternalServerError, "the web-search response could not be encoded")
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return true
}

// claudeWebSearchBody is the part of a Claude request that decides
// whether the server-side web-search tool was asked for. The raw body
// is read (not the canonical request) because the server-side tool
// carries its own "type", which the canonical tool definition does
// not keep.
type claudeWebSearchBody struct {
	ToolChoice *struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"tool_choice"`
	Tools []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"tools"`
}

// asksForWebSearch reports whether the request asks for the
// server-side web-search tool: the tool choice names it AND the
// request carries the tool itself.
func (b claudeWebSearchBody) asksForWebSearch() bool {
	if b.ToolChoice == nil {
		return false
	}
	switch b.ToolChoice.Type {
	case "web_search_20250305", "web_search":
	default:
		return false
	}
	for _, tool := range b.Tools {
		if tool.Name == "web_search" || strings.HasPrefix(tool.Type, "web_search") {
			return true
		}
	}
	return false
}
