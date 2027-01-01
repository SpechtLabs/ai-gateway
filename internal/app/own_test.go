package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// earlierPolicies returns the document a deployment before this one
// published: its rules give every model to everybody.
func earlierPolicies(t *testing.T) state.Document {
	t.Helper()

	tree := t.TempDir()
	for name, rules := range map[string]string{"access.sigil": everyone, "models.sigil": policytest.Route("mock"), "translation.sigil": policytest.AnyFormat} {
		if writeErr := os.WriteFile(filepath.Join(tree, name), []byte(rules), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	packed, packErr := policy.Pack(tree)
	if packErr != nil {
		t.Fatal(packErr.Display())
	}

	return state.Document{Name: state.DocumentPolicies, Version: worker.Version(packed), Content: packed}
}

// A rollout brings new rules that take a model away. The deployment before
// left its rules in the shared state, and its last process publishes them
// again while it still runs. The new process decides with the rules of its
// own files from its first request on, and keeps them.
func TestAllDecidesWithItsOwnPolicies(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	earlier := earlierPolicies(t)

	running := launch(t, func(content string) string { return content }, onlyEngineers, func(shared *redis.Store) {
		if publishErr := shared.Publish(t.Context(), earlier); publishErr != nil {
			t.Fatal(publishErr.Display())
		}
	})
	running.awaitReady(t)

	bearer := running.token(t, "eva")
	question := `{"model":"claude-haiku-5-5","max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`

	if status, answer := running.send(t, http.MethodPost, running.address+"/v1/messages", bearer, question, ""); status != http.StatusForbidden {
		t.Fatalf("the first request was answered with %d, so the rules of the deployment before decided: %s", status, answer)
	}

	shared := redis.New(redis.Settings{Address: running.redis})
	defer func() { _ = shared.Close() }()

	// The process of the deployment before takes its turn.
	if publishErr := shared.Publish(t.Context(), earlier); publishErr != nil {
		t.Fatal(publishErr.Display())
	}

	// Long enough for many looks at the shared state.
	for deadline := time.Now().Add(20 * refresh); time.Now().Before(deadline); time.Sleep(refresh) {
		if status, answer := running.send(t, http.MethodPost, running.address+"/v1/messages", bearer, question, ""); status != http.StatusForbidden {
			t.Fatalf("a request was answered with %d after the deployment before published its rules again: %s", status, answer)
		}
	}

	if status, _ := running.get(t, "/readyz", ""); status != http.StatusOK {
		t.Errorf("/readyz answered %d", status)
	}
}

// A tree that doesn't compile stops the start. With the rules of the
// deployment before in the shared state, the process would otherwise decide
// with them under its new configuration.
func TestAllDoesNotStartWithPoliciesThatDoNotCompile(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	earlier := earlierPolicies(t)

	running := launch(t, func(content string) string { return content }, "policy test.access: GatewayAccess@1\n\nwhen true {\n  models(reason: everyone, names: [\n", func(shared *redis.Store) {
		if publishErr := shared.Publish(t.Context(), earlier); publishErr != nil {
			t.Fatal(publishErr.Display())
		}
	})
	t.Cleanup(running.stop)

	select {
	case runErr := <-running.ended:
		if runErr == nil || !strings.Contains(runErr.Display(), "so the gateway doesn't start") {
			t.Errorf("the gateway ended with %v", runErr)
		}
	case <-time.After(patience):
		t.Fatal("the gateway started with policies that don't compile")
	}
}
