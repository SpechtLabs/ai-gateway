package execute

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// Once the answer begins, nothing may hold the conversation anymore: its
// bytes count as free then, and the next request takes them.
func TestFreeLetsGoOfTheBody(t *testing.T) {
	t.Parallel()

	released := 0
	job := &Job{Request: &protocol.Request{Format: protocol.FormatMessages, Model: "opus"}, Release: func() { released++ }, Sent: func(protocol.Format, []byte) {}}
	run := &run{job: job, body: []byte(`{"model":"opus"}`)}

	run.free(decide.Candidate{Format: protocol.FormatMessages})

	if released != 1 || run.body != nil || job.Sent != nil {
		t.Errorf("released %d times, body held: %t, copy held: %t; want once and neither", released, run.body != nil, job.Sent != nil)
	}
}
