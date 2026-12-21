package decide_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestWhy checks that a decision says, in codes, why each upstream was
// ruled out and what let the person in, and keeps the order of the route.
func TestWhy(t *testing.T) {
	t.Parallel()

	model := func(formats ...string) []config.UpstreamModel {
		return []config.UpstreamModel{{Model: "opus", ID: "opus-there", Formats: formats}, {Model: "helper", ID: "helper-there"}}
	}
	settings := &config.Config{
		Upstreams: map[string]config.Upstream{
			"broken": {Models: model()}, "abroad": {Models: model(), Residency: "us"}, "unproven": {Models: model(), Residency: "eu"},
			"chatty": {Models: model("chat"), Residency: "eu"}, "alone": {Models: model()[:1], Residency: "eu"}, "fine": {Models: model(), Residency: "eu"},
		},
		Routes:       []config.Route{{Models: []string{"*"}, Upstreams: []string{"broken", "abroad", "unproven", "chatty", "alone", "fine"}}},
		ModelGroups:  map[string][]string{"all": {"*"}, "big": {"opus"}},
		ModelAccess:  config.ModelAccess{Restricted: []string{"big"}, Default: []string{"all"}, Grants: []config.Grant{{Group: "research", Models: []string{"all", "big"}}}},
		Models:       []config.Model{{Name: "opus"}, {Name: "helper"}},
		DataPolicies: []config.DataPolicy{{Retention: "none", Residency: "eu"}},
	}

	gate := retention.NewGate(map[string]string{"broken": "eu", "abroad": "us", "unproven": "eu", "chatty": "eu", "alone": "eu", "fine": "eu"})
	proven := func(upstream string) retention.Proof {
		return retention.Proof{Upstream: upstream, Level: retention.LevelNone, CheckedAt: time.Now()}
	}
	gate.Update([]retention.Proof{proven("broken"), proven("abroad"), proven("chatty"), proven("alone"), proven("fine")})

	decider := decide.New(settings, gate, map[string]string{"broken": "it has no credential"})

	decision, refusal := decider.Decide(decide.Request{
		Principal: identity.Principal{ID: "test:eva", Groups: []string{"research"}}, Model: "opus", OtherModels: []string{"helper"},
		Format: protocol.FormatMessages, Operation: protocol.OperationCountTokens,
	})
	if refusal != nil {
		t.Fatal(refusal.Problem.Display())
	}

	// The restricted group is what lets them in, not the one for everybody.
	if want := (state.Reason{Code: state.ReasonGrantGroup, Name: "big", Detail: "research"}); decision.Allowed != want {
		t.Errorf("allowed = %+v, want %+v", decision.Allowed, want)
	}

	want := []decide.Drop{
		{Upstream: "broken", Position: 0, Why: state.Reason{Code: state.ReasonUnavailable}},
		{Upstream: "abroad", Position: 1, Why: state.Reason{Code: state.ReasonResidency, Name: "eu"}},
		{Upstream: "unproven", Position: 2, Why: state.Reason{Code: state.ReasonRetention, Name: "none"}},
		{Upstream: "chatty", Position: 3, Why: state.Reason{Code: state.ReasonFormat, Name: "messages"}},
		{Upstream: "alone", Position: 4, Why: state.Reason{Code: state.ReasonOtherModel, Name: "helper"}},
	}

	if len(decision.Dropped) != len(want) {
		t.Fatalf("dropped = %+v", decision.Dropped)
	}

	for index, drop := range decision.Dropped {
		if drop.Upstream != want[index].Upstream || drop.Position != want[index].Position || drop.Why != want[index].Why || drop.Reason == "" {
			t.Errorf("dropped[%d] = %+v, want %+v", index, drop, want[index])
		}
	}

	if len(decision.Candidates) != 1 || decision.Candidates[0].Target.Upstream != "fine" {
		t.Errorf("candidates = %+v", decision.Candidates)
	}
}

func TestRenamed(t *testing.T) {
	t.Parallel()

	with := true
	settings := &config.Config{
		Aliases:     map[string]config.Alias{"best": {Model: "opus"}},
		ModelGroups: map[string][]string{"all": {"*"}}, ModelAccess: config.ModelAccess{Default: []string{"all"}},
		Models: []config.Model{{Name: "opus"}, {Name: "haiku"}, {Name: "auto", Auto: &config.AutoModel{
			Default: "haiku", Rules: []config.AutoRule{{Model: "haiku", MaxPromptBytes: 10}, {Model: "opus", Tools: &with}},
		}}},
	}
	decider := decide.New(settings, nil, nil)

	if got := decider.Renamed("best"); got != (state.Reason{Code: state.ReasonAlias, Name: "opus"}) {
		t.Errorf("Renamed(best) = %+v", got)
	}

	if got := decider.Renamed("opus"); got != (state.Reason{}) {
		t.Errorf("Renamed(opus) = %+v, want nothing", got)
	}

	_, picked, _ := decider.Pick(identity.Principal{}, "auto", decide.Facts{PromptBytes: 500, Tools: true, Effort: "high"})
	if want := (state.Reason{Code: state.ReasonAutoRule, Name: "opus", Number: 2, Used: 500, Detail: "tools,effort high"}); picked != want {
		t.Errorf("picked = %+v, want %+v", picked, want)
	}

	if got, want := picked.Sentence(), `Rule 2 of the automatic model picked "opus": the request has 500 bytes, tools, effort high.`; got != want {
		t.Errorf("sentence = %q, want %q", got, want)
	}

	if _, fallback, _ := decider.Pick(identity.Principal{}, "auto", decide.Facts{PromptBytes: 500}); fallback != (state.Reason{Code: state.ReasonAutoDefault, Name: "haiku"}) {
		t.Errorf("fallback = %+v", fallback)
	}
}
