package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

func main() {
	// Verify the FourPart template produces prompts with required guardrails.
	m := explain.AiExplainContext{
		Name: "test", Kind: "cache", Risk: "safe", Category: "test",
		SizeMB: 100, ItemCount: 10, Impact: "test impact",
	}
	p := explain.FourPart.Prompt(m)

	required := []string{
		"只输出 JSON",
		"what/purpose/risk/keepImpact",
		"禁止输出",
		"不要执行命令",
		"不要访问文件",
		"若信息不足",
	}
	var missing []string
	for _, r := range required {
		if !strings.Contains(p, r) {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "prompt missing required phrases: %v\n", missing)
		os.Exit(1)
	}

	// Verify Validate rejects execution advice
	base := explain.Explanation{What: "a", Purpose: "b", Risk: "c", KeepImpact: "d"}
	if !explain.FourPart.Validate(base) {
		fmt.Fprintln(os.Stderr, "valid explanation rejected")
		os.Exit(1)
	}
	bad := base
	bad.KeepImpact = "建议清理"
	if explain.FourPart.Validate(bad) {
		fmt.Fprintln(os.Stderr, "execution advice not rejected")
		os.Exit(1)
	}

	fmt.Println("AI prompt guard: OK")
}
