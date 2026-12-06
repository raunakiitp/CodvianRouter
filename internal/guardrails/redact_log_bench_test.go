package guardrails

import "testing"

func BenchmarkRedactLogLineRequest(b *testing.B) {
	line := `2026/12/06 18:15:22 method=POST path=/v1/chat/completions model=model-a status=200 latency_ms=45 request_id=req-70b11fec54b895578b35e5c0cf46ae32 cache=hit`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = RedactLogLine(line)
	}
}

func BenchmarkRedactLogLineClean(b *testing.B) {
	line := `plain log line with words only and no shapes at all`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = RedactLogLine(line)
	}
}

func BenchmarkRedactLogLineSensitive(b *testing.B) {
	line := `upstream error: api_key=AKIAIO EXAMPLE and password=hunter2secret leaked`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = RedactLogLine(line)
	}
}
