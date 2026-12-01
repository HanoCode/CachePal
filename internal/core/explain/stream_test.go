package explain

import (
	"testing"
	"time"
)

func TestSSEStreamSplitReasoningAndText(t *testing.T) {
	var st streamState
	chunks := []string{
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"思考\"}}]}\n\n",
		"data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"what\\\":\"}}]}\n\n",
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":7}}\n\ndata: [DONE]\n\n",
	}
	var text, reasoning string
	for _, c := range chunks {
		if err := st.feedSSE([]byte(c), func(d Delta) {
			if d.Kind == "reasoning" {
				reasoning += d.Text
			} else {
				text += d.Text
			}
		}); err != nil {
			t.Fatalf("feed: %v", err)
		}
	}
	if reasoning != "思考" || text != "{\"what\":" {
		t.Fatalf("split failed: text=%q reasoning=%q", text, reasoning)
	}
	if !st.done {
		t.Fatal("stream should be done")
	}
	if st.usage.PromptTokens == nil || *st.usage.PromptTokens != 11 {
		t.Fatalf("prompt tokens wrong: %+v", st.usage)
	}
	if st.usage.CompletionTokens == nil || *st.usage.CompletionTokens != 7 {
		t.Fatalf("completion tokens wrong: %+v", st.usage)
	}
}

func TestSSEStreamDedupesReasoningAlias(t *testing.T) {
	var st streamState
	var got []string
	err := st.feedSSE([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"a\",\"reasoning\":\"b\"}}]}\n\n"), func(d Delta) {
		got = append(got, d.Text)
	})
	if err != nil || len(got) != 1 || got[0] != "a" {
		t.Fatalf("alias dedupe failed: err=%v got=%v", err, got)
	}
}

func TestNDJSONStreamOllama(t *testing.T) {
	var st streamState
	var text string
	err := st.feedNDJSON([]byte("{\"response\":\"hello\"}\n{\"response\":\" world\",\"prompt_eval_count\":3,\"eval_count\":5}\n{\"done\":true}\n"), func(d Delta) {
		text += d.Text
	})
	if err != nil || text != "hello world" || !st.done {
		t.Fatalf("ndjson failed: err=%v text=%q done=%v", err, text, st.done)
	}
	if st.usage.PromptTokens == nil || *st.usage.PromptTokens != 3 || st.usage.CompletionTokens == nil || *st.usage.CompletionTokens != 5 {
		t.Fatalf("usage wrong: %+v", st.usage)
	}
}

func TestExpandHeaderValuePlaceholders(t *testing.T) {
	now := time.UnixMilli(1700000000000)
	v := expandHeaderValue("sess-{uuid}-{timestamp}-{timestamp}", now, "abc-123")
	if v != "sess-abc-123-1700000000000-1700000000000" {
		t.Fatalf("expand wrong: %q", v)
	}
}
