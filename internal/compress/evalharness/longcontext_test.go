package evalharness

import (
	"strings"
	"testing"
)

// TestLongContextDocumentShape pins the deterministic long document:
// exactly 90 numbered sections, first and last markers present, no
// section past the end, and byte-identical output across calls. The
// benchmark's long-context numbers are only reproducible while this
// shape holds.
func TestLongContextDocumentShape(t *testing.T) {
	doc := longContextDocument()
	if again := longContextDocument(); again != doc {
		t.Fatal("longContextDocument is not deterministic across calls")
	}
	paras := strings.Split(doc, "\n")
	if len(paras) != 90 {
		t.Fatalf("document has %d paragraphs, want 90", len(paras))
	}
	if !strings.HasPrefix(paras[0], "Section 0. ") {
		t.Fatalf("first paragraph = %q, want Section 0 prefix", paras[0][:40])
	}
	if !strings.HasPrefix(paras[89], "Section 89. ") {
		t.Fatalf("last paragraph = %q, want Section 89 prefix", paras[89][:40])
	}
	if strings.Contains(doc, "Section 90.") {
		t.Fatal("document contains Section 90 — paragraph count overran")
	}
	cases := LongContextCorpus()
	if len(cases) != 2 {
		t.Fatalf("LongContextCorpus has %d cases, want 2", len(cases))
	}
	for _, c := range cases {
		if c.LossyBudget != LongContextBudget {
			t.Fatalf("case %s LossyBudget = %d, want %d", c.Name, c.LossyBudget, LongContextBudget)
		}
	}
}
