package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "transcript.jsonl")
	content := ""
	for _, l := range lines {
		content += l + "\n"
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScanTranscriptClaudeUsageDedup(t *testing.T) {
	p := writeTranscript(t,
		`{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":10,"cache_creation_input_tokens":5}}}`,
		// 同一 message.id 的流式重复：只保留最后一次，不重复累加。
		`{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"input_tokens":100,"output_tokens":60,"cache_read_input_tokens":10,"cache_creation_input_tokens":5}}}`,
		`{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-5-5","usage":{"input_tokens":200,"output_tokens":80}}}`,
		`{"type":"user","cwd":"/tmp/proj"}`,
	)
	st := scanTranscript(p)
	if st.tokens.Input != 300 || st.tokens.Output != 140 || st.tokens.CacheRead != 10 || st.tokens.CacheWrite != 5 {
		t.Fatalf("tokens = %+v", st.tokens)
	}
	if st.tokensByModel["claude-sonnet-5-5"].Total() != st.tokens.Total() {
		t.Fatalf("tokensByModel = %+v", st.tokensByModel)
	}
	if st.cwd != "/tmp/proj" {
		t.Fatalf("cwd = %q", st.cwd)
	}
}

func TestScanTranscriptDayBuckets(t *testing.T) {
	p := writeTranscript(t,
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00","message":{"id":"a","model":"m","usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"assistant","timestamp":"2026-01-03T10:00:00","message":{"id":"b","model":"m","usage":{"input_tokens":20,"output_tokens":2}}}`,
	)
	st := scanTranscript(p)
	if st.tokens.Input != 30 || st.tokens.Output != 3 {
		t.Fatalf("tokens = %+v", st.tokens)
	}
	if st.tokensByModelDay["m"]["2026-01-02"].Input != 10 ||
		st.tokensByModelDay["m"]["2026-01-03"].Input != 20 {
		t.Fatalf("tokensByModelDay = %+v", st.tokensByModelDay)
	}
}

func TestScanTranscriptCodexCumulative(t *testing.T) {
	p := writeTranscript(t,
		`{"type":"turn_context","payload":{"model":"gpt-6"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":200,"cache_write_input_tokens":100,"output_tokens":300}}}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1500,"cached_input_tokens":300,"cache_write_input_tokens":100,"output_tokens":400}}}}`,
	)
	st := scanTranscript(p)
	// 取最大累计值，并把 input 里的缓存读写扣掉。
	if st.tokens.Input != 1100 || st.tokens.Output != 400 || st.tokens.CacheRead != 300 || st.tokens.CacheWrite != 100 {
		t.Fatalf("tokens = %+v", st.tokens)
	}
	if _, ok := st.tokensByModel["gpt-6"]; !ok {
		t.Fatalf("tokensByModel = %+v", st.tokensByModel)
	}
}
