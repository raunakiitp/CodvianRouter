package guardrails

import (
	"reflect"
	"testing"
)

func TestNormalizeDisableNames(t *testing.T) {
	got := NormalizeDisableNames([]string{"  PII ", "personal_data", "personal-data", "pii", "secret"})
	want := []string{"pii", "personal-data", "secret"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if NormalizeDisableNames(nil) != nil {
		t.Fatal("nil input must give nil")
	}
}

func TestApplyDisablesRemovesPiiKeepsInjection(t *testing.T) {
	got := ApplyDisables(nil, []string{"personal-data"})
	if strIn(got, KindPII) {
		t.Fatalf("pii was not disabled: %v", got)
	}
	if !strIn(got, KindInjection) || !strIn(got, KindSecret) {
		t.Fatalf("injection and secret must stay: %v", got)
	}
}

func TestApplyDisablesInjectionNeverRemovable(t *testing.T) {
	got := ApplyDisables([]string{KindPII, KindInjection}, []string{"injection", "pii"})
	if !strIn(got, KindInjection) {
		t.Fatalf("injection was disabled: %v", got)
	}
	if strIn(got, KindPII) {
		t.Fatalf("pii should be removable: %v", got)
	}
}

func TestApplyDisablesAllKeepsInjection(t *testing.T) {
	got := ApplyDisables(nil, []string{"all"})
	if !strIn(got, KindInjection) {
		t.Fatalf("all must not disable injection: %v", got)
	}
}
