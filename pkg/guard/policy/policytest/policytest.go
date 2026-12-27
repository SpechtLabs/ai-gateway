// Package policytest compiles policies for tests from their text.
package policytest

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
)

// Everyone gives every person the model group `all` and the group of MCP
// servers `all`.
const Everyone = `policy test.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["all"])
  servers(reason: everyone, groups: ["all"])
}
`

// AnyFormat forwards a request that has the upstream's format and allows
// every translation the gateway has.
const AnyFormat = `policy test.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == messages and to == responses {
  translate(reason: any_pair, with: messages_to_responses)
}

when from == messages and to == chat {
  translate(reason: any_pair, with: messages_to_chat)
}

when from == responses and to == messages {
  translate(reason: any_pair, with: responses_to_messages)
}

when from == responses and to == chat {
  translate(reason: any_pair, with: responses_to_chat)
}

when from == chat and to == messages {
  translate(reason: any_pair, with: chat_to_messages)
}

when from == chat and to == responses {
  translate(reason: any_pair, with: chat_to_responses)
}
`

// Route returns a policy that routes every model to the upstreams, in
// order.
func Route(upstreams ...string) string {
	steps := make([]string, 0, len(upstreams))
	for _, upstream := range upstreams {
		steps = append(steps, fmt.Sprintf("Step(upstream: %q)", upstream))
	}

	return "policy test.models: GatewayModel@1\n\nwhen true {\n  route(reason: every_model, via: [" + strings.Join(steps, ", ") + "])\n}\n"
}

// Set compiles the sources, each a file of its own named `a.sigil`,
// `b.sigil` and so on, so that a test can name the place of a rule.
func Set(tb testing.TB, sources ...string) *policy.Set {
	tb.Helper()

	set, compileErr := policy.Compile(files(sources))
	if compileErr != nil {
		tb.Fatal(compileErr.Display())
	}

	return set
}

// Compiled is Engine for a helper that has no test at hand.
func Compiled(sources ...string) (*policy.Engine, humane.Error) {
	set, compileErr := policy.Compile(files(sources))
	if compileErr != nil {
		return nil, compileErr
	}

	engine := policy.New()
	engine.Use(set)

	return engine, nil
}

// files names the sources `a.sigil`, `b.sigil` and so on.
func files(sources []string) fstest.MapFS {
	named := fstest.MapFS{}
	for index, source := range sources {
		named[string(rune('a'+index))+".sigil"] = &fstest.MapFile{Data: []byte(source)}
	}

	return named
}

// Engine returns an engine with the compiled sources. Without sources it
// has no policies.
func Engine(tb testing.TB, sources ...string) *policy.Engine {
	tb.Helper()

	engine := policy.New()
	if len(sources) > 0 {
		engine.Use(Set(tb, sources...))
	}

	return engine
}
