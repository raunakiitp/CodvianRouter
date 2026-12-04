package main

// A10.2 item 5 + drift test: every flag parseArgs accepts must be
// documented in usage(), and that must never drift again. The options
// struct carries a `flag:"--x"` tag on every field ( "-" = companion
// field with no direct flag); the tests below close the loop:
//
//	options field tags  ->  usage() output   (no undocumented flag)
//	usage() output      ->  parseArgs        (no documented-but-dead flag)
//	options fields      ->  tags             (no untagged new field)

import (
	"bytes"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func usageText() string {
	var buf bytes.Buffer
	usage(&buf)
	return buf.String()
}

func flagTagNames(f reflect.StructField) []string {
	tag := strings.TrimSpace(f.Tag.Get("flag"))
	if tag == "-" || tag == "" {
		return nil
	}
	var names []string
	for _, n := range strings.Split(tag, ",") {
		names = append(names, strings.TrimSpace(n))
	}
	return names
}

// acceptedByParseArgs reports whether parseArgs accepts the flag at
// all: a probe that errors with "unknown flag" fails, any other
// outcome (including "requires a value", "must be a number", ...) —
// or no error — proves the flag is registered.
func acceptedByParseArgs(name string) bool {
	for _, probe := range [][]string{
		{name, "1"},
		{name + "=1"},
	} {
		_, _, err := parseArgs(probe)
		if err == nil || !strings.Contains(err.Error(), "unknown flag") {
			return true
		}
	}
	return false
}

// TestOptionsEveryFieldHasFlagTag: a field added to options without a
// flag tag would silently escape the usage-drift guarantee, so the
// tag itself is mandatory (flag:"-"" marks deliberate companions such
// as the *Set booleans).
func TestOptionsEveryFieldHasFlagTag(t *testing.T) {
	typ := reflect.TypeOf(options{})
	if typ.NumField() == 0 {
		t.Fatal("options has no fields")
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Tag.Get("flag") == "" {
			t.Errorf("options.%s has no flag tag — add flag:\"--x\" (or flag:\"-\" if it is a companion field) so the usage drift test can see it", f.Name)
		}
	}
}

// usageFlagsSectionText returns only the Flags: section of the usage
// output — the part that actually documents each flag (the Usage
// lines mention some flags too, which is not a substitute).
func usageFlagsSectionText() string {
	text := usageText()
	idx := strings.Index(text, "\nFlags:")
	if idx < 0 {
		return ""
	}
	rest := text[idx:]
	if end := strings.Index(rest, "\n  run <cli> reads"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// TestUsageDocumentsEveryParseArgsFlag is the drift test: every flag
// registered on the options struct must be listed in the Flags
// section of usage() output, and must be accepted by parseArgs.
// Deleting a flag entry from usage() or dropping a flag from
// parseArgs makes this fail.
func TestUsageDocumentsEveryParseArgsFlag(t *testing.T) {
	flagsSection := usageFlagsSectionText()
	if flagsSection == "" {
		t.Fatal("usage() output has no Flags: section")
	}
	typ := reflect.TypeOf(options{})
	count := 0
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		for _, name := range flagTagNames(f) {
			count++
			if !strings.Contains(flagsSection, name) {
				t.Errorf("the usage() Flags section does not document %s (options.%s) — every accepted flag must be listed there", name, f.Name)
			}
			if !acceptedByParseArgs(name) {
				t.Errorf("options.%s documents %s but parseArgs rejects it as an unknown flag", f.Name, name)
			}
		}
	}
	if count < 40 {
		t.Fatalf("only %d tagged flags found — the tag walk is broken", count)
	}
}

// TestUsageFlagsAcceptedByParseArgs walks the usage() text itself and
// proves every documented --flag is really accepted by parseArgs: a
// flag documented but never parsed is dead documentation.
func TestUsageFlagsAcceptedByParseArgs(t *testing.T) {
	text := usageText()
	re := regexp.MustCompile(`--[a-z0-9][a-z0-9-]*`)
	seen := map[string]bool{}
	for _, m := range re.FindAllString(text, -1) {
		seen[m] = true
	}
	if len(seen) < 40 {
		t.Fatalf("only %d distinct flags found in usage() — the extraction is broken", len(seen))
	}
	for name := range seen {
		if !acceptedByParseArgs(name) {
			t.Errorf("usage() documents %s but parseArgs rejects it: unknown flag", name)
		}
	}
}
