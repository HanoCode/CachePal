package explain

import "testing"

func TestFromRuleCoversFourFields(t *testing.T) {
	e := FromRule(Meta{Name: "Codex cache", Kind: "session", Risk: "sensitive", Impact: "deletes local history"})
	if e.What == "" || e.Purpose == "" || e.Risk == "" || e.KeepImpact != "deletes local history" {
		t.Fatalf("four fields must be populated: %+v", e)
	}
	if e.Source != "rule" {
		t.Fatalf("source = %s, want rule", e.Source)
	}
}

func TestAIDisabledWithoutModel(t *testing.T) {
	c := &Client{Provider: "ollama", Endpoint: "http://127.0.0.1:11434"}
	if _, ok := c.Explain(t.Context(), Meta{Name: "x"}); ok {
		t.Fatal("no model configured must not produce an AI explanation")
	}
}
