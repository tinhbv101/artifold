package ai

import (
	"testing"
)

func TestIsAsk(t *testing.T) {
	for in, want := range map[string]string{"@ai Tóm tắt?": "Tóm tắt?", "  @AI\nvì sao": "vì sao", "@ai": "", "@aider x": "", "hỏi @ai x": ""} {
		q, ok := IsAsk(in)
		if q != want || ok != (want != "") {
			t.Errorf("%q: %q %v", in, q, ok)
		}
	}
}
