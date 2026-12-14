package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestTrafficBodyIsRedacted: secret-shaped keys are replaced with
// [redacted] at any depth, everything else survives verbatim.
func TestTrafficBodyIsRedacted(t *testing.T) {
	l, err := Open(t.TempDir() + "/redact.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}],"api_key":"sk-live-secret","stream":false,"nested":{"creds":{"private_key":"-----BEGIN secret-----","temperature":0.7}},"plain":"keep me"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{Provider: "prov-a", Model: "gpt-4o", Strategy: "cheapest", Reason: "cheapest"})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	if id != 1 {
		t.Fatalf("RecordTraffic id = %d, want 1", id)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "sk-live-secret") {
		t.Fatalf("stored body leaks the api_key: %s", stored)
	}
	if strings.Contains(stored, "-----BEGIN secret-----") {
		t.Fatalf("stored body leaks the nested private_key: %s", stored)
	}
	if !strings.Contains(stored, `"api_key":"[redacted]"`) {
		t.Fatalf("stored body did not redact api_key: %s", stored)
	}
	if !strings.Contains(stored, `"private_key":"[redacted]"`) {
		t.Fatalf("stored body did not redact nested private_key: %s", stored)
	}
	if !strings.Contains(stored, `"plain":"keep me"`) || !strings.Contains(stored, `"model":"gpt-4o"`) {
		t.Fatalf("stored body lost non-secret fields: %s", stored)
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d", got.BodySize, len(body))
	}
	if got.BodyTruncated {
		t.Fatalf("small body marked truncated")
	}
	if got.Decision.Provider != "prov-a" || got.Decision.Reason != "cheapest" {
		t.Fatalf("decision not round-tripped: %+v", got.Decision)
	}
}

// TestTrafficBodySizeBound: an oversized body is truncated to the bound
// and flagged; a small body is stored intact.
func TestTrafficBodySizeBound(t *testing.T) {
	l, err := Open(t.TempDir() + "/bound.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	oversize := strings.Repeat("x", MaxTrafficBodyBytes+1000)
	body := []byte(`{"model":"gpt-4o","padding":"` + oversize + `"}`)
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	if len(got.RequestBody) != MaxTrafficBodyBytes {
		t.Fatalf("stored body = %d bytes, want %d (bound)", len(got.RequestBody), MaxTrafficBodyBytes)
	}
	if !got.BodyTruncated {
		t.Fatal("oversized body not marked truncated")
	}
	if got.BodySize != len(body) {
		t.Fatalf("BodySize = %d, want %d (original size)", got.BodySize, len(body))
	}

	small := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	id2, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", small, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got2, err := l.TrafficGet(context.Background(), id2)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	var smallBack map[string]any
	if err := json.Unmarshal(got2.RequestBody, &smallBack); err != nil {
		t.Fatalf("stored small body is not valid JSON: %v", err)
	}
	var smallWant map[string]any
	if err := json.Unmarshal(small, &smallWant); err != nil {
		t.Fatalf("test body is not valid JSON: %v", err)
	}
	if fmt.Sprintf("%v", smallBack) != fmt.Sprintf("%v", smallWant) {
		t.Fatalf("small body altered: %s", got2.RequestBody)
	}
	if got2.BodyTruncated {
		t.Fatal("small body marked truncated")
	}
}

// TestTrafficNonJSONRedactsHeaders: an opaque body still has its
// Authorization-style header lines redacted before storage.
func TestTrafficNonJSONRedactsHeaders(t *testing.T) {
	l, err := Open(t.TempDir() + "/headers.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	body := []byte("POST /v1/chat/completions HTTP/1.1\r\nAuthorization: Bearer sk-live-secret\r\nx-api-key: super-secret\r\nContent-Length: 12\r\n\r\nhello world")
	id, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", "gpt-4o", body, RouterDecision{})
	if err != nil {
		t.Fatalf("RecordTraffic: %v", err)
	}
	got, err := l.TrafficGet(context.Background(), id)
	if err != nil {
		t.Fatalf("TrafficGet: %v", err)
	}
	stored := string(got.RequestBody)
	if strings.Contains(stored, "sk-live-secret") || strings.Contains(stored, "super-secret") {
		t.Fatalf("stored opaque body leaks secrets: %s", stored)
	}
	if !strings.Contains(stored, "Authorization: [redacted]") || !strings.Contains(stored, "x-api-key: [redacted]") {
		t.Fatalf("stored opaque body did not redact header lines: %s", stored)
	}
	if !strings.Contains(stored, "hello world") {
		t.Fatalf("stored opaque body lost its payload: %s", stored)
	}
}

// TestTrafficList: rows list oldest-first and paginate by afterID.
func TestTrafficList(t *testing.T) {
	l, err := Open(t.TempDir() + "/list.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer l.Close()
	want := []string{"alpha", "beta", "gamma"}
	for _, m := range want {
		if _, err := l.RecordTraffic(context.Background(), "k1", "POST", "/v1/chat/completions", m, []byte(`{"model":"`+m+`"}`), RouterDecision{Provider: "p"}); err != nil {
			t.Fatalf("RecordTraffic: %v", err)
		}
	}
	all, err := l.TrafficList(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("TrafficList: %v", err)
	}
	got := make([]string, 0, len(all))
	for _, r := range all {
		got = append(got, r.Model)
		if r.ID != int64(len(got)) {
			t.Fatalf("row %d id = %d, want sequential ids", len(got), r.ID)
		}
	}
	if len(got) != 3 || got[0] != "alpha" || got[2] != "gamma" {
		t.Fatalf("TrafficList order = %v, want %v", got, want)
	}
	page, err := l.TrafficList(context.Background(), all[1].ID, 10)
	if err != nil {
		t.Fatalf("TrafficList(afterID): %v", err)
	}
	if len(page) != 1 || page[0].Model != "gamma" {
		t.Fatalf("TrafficList(after beta) = %v, want [gamma]", page)
	}
	empty, err := l.TrafficList(context.Background(), all[2].ID, 10)
	if err != nil {
		t.Fatalf("TrafficList(tail): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("TrafficList(tail) = %d rows, want 0", len(empty))
	}
}
