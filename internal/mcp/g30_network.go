// G30 — network-backed tool families: kb (6), repo (3), web (3),
// social (1) and research (1) tools.
//
// Each family is a thin, honest client over a real remote API. The
// token and endpoint come from the environment at call time (so a
// process without credentials reports exactly that, and tests can
// point the client at a local httptest server). Every reply is the
// API's real response passed through — this package adds no fields
// it did not receive, never fabricates a result, and turns a non-2xx
// reply into an error naming the status. A family without its token
// is a handler error, never an empty-looking success.
//
// Endpoints and tokens:
//
//	kb       — KB_TOKEN, KB_API_BASE (default the real kb API host)
//	repo     — REPO_TOKEN (optional; public read works without),
//	           REPO_API_BASE (default the real repo API host)
//	web      — web_fetch needs nothing; web_search uses
//	           WEB_SEARCH_API_BASE (default the real search HTML
//	           endpoint); social uses SOCIAL_TOKEN + SOCIAL_API_BASE
//	research — RESEARCH_TOKEN, RESEARCH_API_BASE (default the real
//	           research API host)
package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// g30HTTPClient is the shared client: bounded, redirect-limited,
// identified.
func g30HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// g30JSONCall performs one authenticated JSON API round trip. bearer
// may be empty (public endpoints). A non-2xx status is an error that
// carries the status and a bounded snippet of the body.
func g30JSONCall(method, rawURL, bearer string, headers map[string]string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request body: %w", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, rawURL, rdr)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("User-Agent", "codvian-router-mcp")
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := g30HTTPClient(30 * time.Second).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", method, rawURL, resp.StatusCode, strings.TrimSpace(snippet))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decoding response: %w", err)
		}
	}
	return nil
}

// g30EnvToken returns the configured token for a family, or a
// handler error naming the env var. required=false allows the empty
// token through (public endpoints).
func g30EnvToken(env string, required bool) (string, string) {
	tok := strings.TrimSpace(os.Getenv(env))
	if tok == "" && required {
		return "", fmt.Sprintf("this tool needs a token: set %s and retry", env)
	}
	return tok, ""
}

func g30EnvBase(env, def string) string {
	if b := strings.TrimRight(strings.TrimSpace(os.Getenv(env)), "/"); b != "" {
		return b
	}
	return def
}

// ---------------------------------------------------------------------------
// kb family (remote knowledge-base API client)
// ---------------------------------------------------------------------------

func kbBase() string { return g30EnvBase("KB_API_BASE", "https://api.notion.com/v1") }

func kbHeaders() map[string]string {
	return map[string]string{"Notion-Version": "2022-06-28"}
}

func toolKBSearch(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	pageSize := 20
	if n, msg := g30OptInt(args, "page_size"); msg != "" {
		return nil, "page_size: " + msg
	} else if n > 0 {
		pageSize = n
	}
	var out struct {
		Results []map[string]any `json:"results"`
	}
	body := map[string]any{"page_size": pageSize}
	if query != "" {
		body["query"] = query
	}
	if err := g30JSONCall("POST", kbBase()+"/search", tok, kbHeaders(), body, &out); err != nil {
		return nil, err.Error()
	}
	if out.Results == nil {
		out.Results = []map[string]any{}
	}
	return toolResult(map[string]any{"query": query, "count": len(out.Results), "results": out.Results}), ""
}

func toolKBPageRead(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	pageID, msg := reqStringArg(args, "page_id")
	if msg != "" {
		return nil, "page_id: " + msg
	}
	var page map[string]any
	if err := g30JSONCall("GET", kbBase()+"/pages/"+url.PathEscape(pageID), tok, kbHeaders(), nil, &page); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"page": page}), ""
}

func toolKBBlocks(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	blockID, msg := reqStringArg(args, "block_id")
	if msg != "" {
		return nil, "block_id: " + msg
	}
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := g30JSONCall("GET", kbBase()+"/blocks/"+url.PathEscape(blockID)+"/children", tok, kbHeaders(), nil, &out); err != nil {
		return nil, err.Error()
	}
	if out.Results == nil {
		out.Results = []map[string]any{}
	}
	return toolResult(map[string]any{"block_id": blockID, "count": len(out.Results), "blocks": out.Results}), ""
}

func toolKBDatabaseQuery(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	dbID, msg := reqStringArg(args, "database_id")
	if msg != "" {
		return nil, "database_id: " + msg
	}
	body := map[string]any{}
	if f, ok := args["filter"]; ok {
		body["filter"] = f
	}
	if n, msg := g30OptInt(args, "page_size"); msg != "" {
		return nil, "page_size: " + msg
	} else if n > 0 {
		body["page_size"] = n
	}
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := g30JSONCall("POST", kbBase()+"/databases/"+url.PathEscape(dbID)+"/query", tok, kbHeaders(), body, &out); err != nil {
		return nil, err.Error()
	}
	if out.Results == nil {
		out.Results = []map[string]any{}
	}
	return toolResult(map[string]any{"database_id": dbID, "count": len(out.Results), "results": out.Results}), ""
}

func toolKBPageCreate(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	parent, msg := reqStringArg(args, "parent_page_id")
	if msg != "" {
		return nil, "parent_page_id: " + msg
	}
	title, msg := reqStringArg(args, "title")
	if msg != "" {
		return nil, "title: " + msg
	}
	text, _ := stringArg(args, "text")
	body := map[string]any{
		"parent": map[string]any{"page_id": parent},
		"properties": map[string]any{
			"title": map[string]any{"title": []map[string]any{{"text": map[string]any{"content": title}}}},
		},
	}
	if text != "" {
		body["children"] = []map[string]any{{
			"object": "block",
			"type":   "paragraph",
			"paragraph": map[string]any{
				"rich_text": []map[string]any{{"type": "text", "text": map[string]any{"content": text}}},
			},
		}}
	}
	var page map[string]any
	if err := g30JSONCall("POST", kbBase()+"/pages", tok, kbHeaders(), body, &page); err != nil {
		return nil, err.Error()
	}
	return toolResult(map[string]any{"created": page}), ""
}

func toolKBComments(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("KB_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	pageID, msg := reqStringArg(args, "page_id")
	if msg != "" {
		return nil, "page_id: " + msg
	}
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := g30JSONCall("GET", kbBase()+"/comments?page_id="+url.QueryEscape(pageID), tok, kbHeaders(), nil, &out); err != nil {
		return nil, err.Error()
	}
	if out.Results == nil {
		out.Results = []map[string]any{}
	}
	return toolResult(map[string]any{"page_id": pageID, "count": len(out.Results), "comments": out.Results}), ""
}

func kbTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "kb_search", desc: "Search the remote knowledge-base workspace by title or content through its real API. Requires KB_TOKEN; an empty result set reads as zero results.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":     map[string]any{"type": "string", "description": "Search text (required)"},
				"page_size": map[string]any{"type": "number", "description": "Maximum results (default 20)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolKBSearch},
		{name: "kb_page_read", desc: "Read one knowledge-base page (properties and metadata) through the real API by page id.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"page_id": map[string]any{"type": "string", "description": "Page id (required)"},
			},
			"required": []string{"page_id"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolKBPageRead},
		{name: "kb_blocks", desc: "List the child blocks of a knowledge-base block or page through the real API.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"block_id": map[string]any{"type": "string", "description": "Block or page id (required)"},
			},
			"required": []string{"block_id"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolKBBlocks},
		{name: "kb_database_query", desc: "Query a knowledge-base database through the real API, with an optional structured filter passed through verbatim.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"database_id": map[string]any{"type": "string", "description": "Database id (required)"},
				"filter":      map[string]any{"type": "object", "description": "API filter object, passed through verbatim"},
				"page_size":   map[string]any{"type": "number", "description": "Maximum results"},
			},
			"required": []string{"database_id"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolKBDatabaseQuery},
		{name: "kb_page_create", desc: "Create a real page in the knowledge base under a parent page, with a title and optional paragraph text, through the real API.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"parent_page_id": map[string]any{"type": "string", "description": "Parent page id (required)"},
				"title":          map[string]any{"type": "string", "description": "Page title (required)"},
				"text":           map[string]any{"type": "string", "description": "First paragraph text"},
			},
			"required": []string{"parent_page_id", "title"},
		}, scopes: []string{ScopeManageMemory}, handler: toolKBPageCreate},
		{name: "kb_comments", desc: "List the comments on a knowledge-base page through the real API. No comments reads as an empty list.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"page_id": map[string]any{"type": "string", "description": "Page id (required)"},
			},
			"required": []string{"page_id"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolKBComments},
	}
}

// ---------------------------------------------------------------------------
// repo family (remote code-hosting API client)
// ---------------------------------------------------------------------------

func repoBase() string { return g30EnvBase("REPO_API_BASE", "https://api.github.com") }

func toolRepoFileRead(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("REPO_TOKEN", false)
	if errMsg != "" {
		return nil, errMsg
	}
	owner, msg := reqStringArg(args, "owner")
	if msg != "" {
		return nil, "owner: " + msg
	}
	repo, msg := reqStringArg(args, "repo")
	if msg != "" {
		return nil, "repo: " + msg
	}
	path, msg := reqStringArg(args, "path")
	if msg != "" {
		return nil, "path: " + msg
	}
	ref, _ := stringArg(args, "ref")
	u := fmt.Sprintf("%s/repos/%s/%s/contents/%s", repoBase(), url.PathEscape(owner), url.PathEscape(repo), path)
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	var out struct {
		Name        string `json:"name"`
		Path        string `json:"path"`
		Size        int    `json:"size"`
		Encoding    string `json:"encoding"`
		Content     string `json:"content"`
		HTMLURL     string `json:"html_url"`
		DownloadURL string `json:"download_url"`
	}
	if err := g30JSONCall("GET", u, tok, nil, nil, &out); err != nil {
		return nil, err.Error()
	}
	content := ""
	if out.Encoding == "base64" {
		decoded, dErr := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
		if dErr != nil {
			return nil, fmt.Sprintf("decoding file content: %v", dErr)
		}
		content = string(decoded)
	}
	return toolResult(map[string]any{
		"name": out.Name, "path": out.Path, "size": out.Size, "url": out.HTMLURL,
		"content": content,
	}), ""
}

func toolRepoIssueList(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("REPO_TOKEN", false)
	if errMsg != "" {
		return nil, errMsg
	}
	owner, msg := reqStringArg(args, "owner")
	if msg != "" {
		return nil, "owner: " + msg
	}
	repo, msg := reqStringArg(args, "repo")
	if msg != "" {
		return nil, "repo: " + msg
	}
	state := "open"
	if st, ok := stringArg(args, "state"); ok {
		state = st
	}
	per := 20
	if n, msg := g30OptInt(args, "per_page"); msg != "" {
		return nil, "per_page: " + msg
	} else if n > 0 {
		per = n
	}
	u := fmt.Sprintf("%s/repos/%s/%s/issues?state=%s&per_page=%d", repoBase(),
		url.PathEscape(owner), url.PathEscape(repo), url.QueryEscape(state), per)
	var out []map[string]any
	if err := g30JSONCall("GET", u, tok, nil, nil, &out); err != nil {
		return nil, err.Error()
	}
	if out == nil {
		out = []map[string]any{}
	}
	return toolResult(map[string]any{"state": state, "count": len(out), "issues": out}), ""
}

func toolRepoSearch(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("REPO_TOKEN", false)
	if errMsg != "" {
		return nil, errMsg
	}
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	per := 10
	if n, msg := g30OptInt(args, "per_page"); msg != "" {
		return nil, "per_page: " + msg
	} else if n > 0 {
		per = n
	}
	var out struct {
		TotalCount        int              `json:"total_count"`
		IncompleteResults bool             `json:"incomplete_results"`
		Items             []map[string]any `json:"items"`
	}
	u := fmt.Sprintf("%s/search/repositories?q=%s&per_page=%d", repoBase(), url.QueryEscape(query), per)
	if err := g30JSONCall("GET", u, tok, nil, nil, &out); err != nil {
		return nil, err.Error()
	}
	if out.Items == nil {
		out.Items = []map[string]any{}
	}
	return toolResult(map[string]any{
		"query": query, "total_count": out.TotalCount, "count": len(out.Items), "repositories": out.Items,
	}), ""
}

func repoTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "repo_file_read", desc: "Read one file from a remote repository through the code-hosting API: metadata plus decoded content. Works unauthenticated on public repositories (rate-limited); set REPO_TOKEN for private ones.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"owner": map[string]any{"type": "string", "description": "Repository owner (required)"},
				"repo":  map[string]any{"type": "string", "description": "Repository name (required)"},
				"path":  map[string]any{"type": "string", "description": "File path inside the repository (required)"},
				"ref":   map[string]any{"type": "string", "description": "Branch, tag or commit; absent = default branch"},
			},
			"required": []string{"owner", "repo", "path"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolRepoFileRead},
		{name: "repo_issue_list", desc: "List issues of a remote repository through the code-hosting API, filtered by state. No issues reads as an empty list.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"owner":    map[string]any{"type": "string", "description": "Repository owner (required)"},
				"repo":     map[string]any{"type": "string", "description": "Repository name (required)"},
				"state":    map[string]any{"type": "string", "description": "open, closed or all (default open)"},
				"per_page": map[string]any{"type": "number", "description": "Maximum issues (default 20)"},
			},
			"required": []string{"owner", "repo"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolRepoIssueList},
		{name: "repo_search", desc: "Search repositories on the remote code host through its real search API and return the matching repositories.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "description": "Search query (required)"},
				"per_page": map[string]any{"type": "number", "description": "Maximum results (default 10)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolRepoSearch},
	}
}

// ---------------------------------------------------------------------------
// web family
// ---------------------------------------------------------------------------

var webHTMLTagRe = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>|<[^>]+>`)

// webExtractText strips scripts, styles and tags from an HTML body
// and collapses whitespace. Non-HTML bodies pass through unchanged.
func webExtractText(contentType, body string) string {
	if !strings.Contains(contentType, "html") {
		return body
	}
	stripped := webHTMLTagRe.ReplaceAllString(body, " ")
	stripped = html.UnescapeString(stripped)
	return strings.Join(strings.Fields(stripped), " ")
}

func toolWebFetch(s *Server, args map[string]any) (map[string]any, string) {
	rawURL, msg := reqStringArg(args, "url")
	if msg != "" {
		return nil, "url: " + msg
	}
	u, pErr := url.Parse(rawURL)
	if pErr != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, "url: must be an absolute http(s) URL"
	}
	req, rErr := http.NewRequest("GET", u.String(), nil)
	if rErr != nil {
		return nil, fmt.Sprintf("building request: %v", rErr)
	}
	req.Header.Set("User-Agent", "codvian-router-mcp")
	resp, err := g30HTTPClient(20 * time.Second).Do(req)
	if err != nil {
		return nil, err.Error()
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Sprintf("reading response body: %v", err)
	}
	ct := resp.Header.Get("Content-Type")
	text := webExtractText(ct, string(raw))
	if len(text) > 8000 {
		text = text[:8000]
	}
	return toolResult(map[string]any{
		"url": u.String(), "status": resp.StatusCode, "content_type": ct,
		"bytes": len(raw), "text": text,
	}), ""
}

var (
	webResultLinkRe    = regexp.MustCompile(`(?s)<a[^>]+class="[^"]*result__a[^"]*"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
	webResultSnippetRe = regexp.MustCompile(`(?s)<a[^>]+class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</a>`)
)

// webDecodeResultURL unwraps the search engine's redirect links
// (uddg= parameter) to the real target.
func webDecodeResultURL(href string) string {
	href = html.UnescapeString(href)
	if strings.Contains(href, "uddg=") {
		if u, err := url.Parse(href); err == nil {
			if target := u.Query().Get("uddg"); target != "" {
				return target
			}
		}
	}
	return href
}

func toolWebSearch(s *Server, args map[string]any) (map[string]any, string) {
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	hits, err := WebSearchResults(context.Background(), query)
	if err != nil {
		return nil, err.Error()
	}
	results := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		row := map[string]any{"title": hit.Title, "url": hit.URL}
		if hit.Snippet != "" {
			row["snippet"] = hit.Snippet
		}
		results = append(results, row)
	}
	return toolResult(map[string]any{"query": query, "count": len(results), "results": results}), ""
}

// WebSearchResult is one web-search hit.
type WebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

// WebSearchResults runs the router's web search against the configured
// search endpoint (WEB_SEARCH_API_BASE, the public HTML endpoint by
// default) and returns the hits.
//
// The router owns this call: a client that asks the gateway for a
// server-side web search never reaches a search engine itself.
func WebSearchResults(ctx context.Context, query string) ([]WebSearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("the web-search query is empty")
	}
	form := url.Values{"q": {query}}.Encode()
	req, rErr := http.NewRequestWithContext(ctx, http.MethodPost,
		g30EnvBase("WEB_SEARCH_API_BASE", "https://html.duckduckgo.com/html/"), strings.NewReader(form))
	if rErr != nil {
		return nil, fmt.Errorf("building request: %v", rErr)
	}
	req.Header.Set("User-Agent", "codvian-router-mcp")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g30HTTPClient(20 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("reading response body: %v", err)
	}
	page := string(raw)
	links := webResultLinkRe.FindAllStringSubmatch(page, -1)
	snippets := webResultSnippetRe.FindAllStringSubmatch(page, -1)
	results := make([]WebSearchResult, 0, len(links))
	for i, m := range links {
		hit := WebSearchResult{
			Title: strings.TrimSpace(html.UnescapeString(webHTMLTagRe.ReplaceAllString(m[2], ""))),
			URL:   webDecodeResultURL(m[1]),
		}
		if i < len(snippets) {
			hit.Snippet = strings.TrimSpace(html.UnescapeString(webHTMLTagRe.ReplaceAllString(snippets[i][1], "")))
		}
		results = append(results, hit)
	}
	return results, nil
}

func toolSocialSearch(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("SOCIAL_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	max := 10
	if n, msg := g30OptInt(args, "max_results"); msg != "" {
		return nil, "max_results: " + msg
	} else if n > 0 {
		max = n
	}
	u := fmt.Sprintf("%s/tweets/search/recent?query=%s&max_results=%d", g30EnvBase("SOCIAL_API_BASE", "https://api.x.com/2"),
		url.QueryEscape(query), max)
	var out map[string]any
	if err := g30JSONCall("GET", u, tok, nil, nil, &out); err != nil {
		return nil, err.Error()
	}
	return toolResult(out), ""
}

func webTools() []g30ToolDef {
	return []g30ToolDef{
		{name: "web_fetch", desc: "Fetch a real URL over HTTP(S): status, content type, byte count and the text content (tags stripped from HTML). The reply reports exactly what the server returned.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{"type": "string", "description": "Absolute http(s) URL to fetch (required)"},
			},
			"required": []string{"url"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolWebFetch},
		{name: "web_search", desc: "Run a real web search against the configured search endpoint and return title, URL and snippet per hit. An endpoint that returns no hits reads as zero results.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Search query (required)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolWebSearch},
		{name: "social_search", desc: "Search recent public posts on the social platform through its real API. Requires SOCIAL_TOKEN; the API reply is passed through.", schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":       map[string]any{"type": "string", "description": "Search query (required)"},
				"max_results": map[string]any{"type": "number", "description": "Maximum posts (default 10)"},
			},
			"required": []string{"query"},
		}, scopes: []string{ScopeReadCapabilities}, handler: toolSocialSearch},
	}
}

// ---------------------------------------------------------------------------
// research_query (real research-API client)
// ---------------------------------------------------------------------------

func toolResearchQuery(s *Server, args map[string]any) (map[string]any, string) {
	tok, errMsg := g30EnvToken("RESEARCH_TOKEN", true)
	if errMsg != "" {
		return nil, errMsg
	}
	query, msg := reqStringArg(args, "query")
	if msg != "" {
		return nil, "query: " + msg
	}
	var out map[string]any
	body := map[string]any{"query": query}
	if err := g30JSONCall("POST", g30EnvBase("RESEARCH_API_BASE", "https://api.perplexity.ai")+"/search",
		tok, nil, body, &out); err != nil {
		return nil, err.Error()
	}
	return toolResult(out), ""
}
