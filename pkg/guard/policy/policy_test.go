package policy_test

import (
	"archive/zip"
	"bytes"
	"context"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policytest"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

var update = flag.Bool("update", false, "write the kind files")

const (
	planned  = "testdata/plan"
	defaults = "../../../policies"
)

// The kind files are for editors, reviewers and the stock Sigil CLI.
func TestKindFiles(t *testing.T) {
	t.Parallel()

	kinds := map[string]interface {
		Schema() string
	}{
		"gateway_request.sigil": policy.GatewayRequest, "secret_finding.sigil": policy.SecretFinding, "gateway_tool.sigil": policy.GatewayTool,
		"gateway_access.sigil": policy.GatewayAccess, "gateway_model.sigil": policy.GatewayModel, "gateway_translation.sigil": policy.GatewayTranslation,
		"gateway_server_route.sigil": policy.GatewayServerRoute, "gateway_budget.sigil": policy.GatewayBudget,
	}

	for name, kind := range kinds {
		file := filepath.Join(defaults, "kinds", name)

		if *update {
			if writeErr := os.WriteFile(file, []byte(kind.Schema()), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
		}

		exported, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}

		if string(exported) != kind.Schema() {
			t.Errorf("%s is not current. Run `go test ./pkg/guard/policy -update`.", file)
		}
	}
}

func TestPolicyFiles(t *testing.T) {
	t.Parallel()

	for _, directory := range []string{defaults, planned} {
		t.Run(directory, func(t *testing.T) {
			t.Parallel()
			policytest.Run(t, policy.GatewayRequest, os.DirFS(filepath.Join(directory, "request")))
			policytest.Run(t, policy.SecretFinding, os.DirFS(filepath.Join(directory, "secrets")))
			policytest.Run(t, policy.GatewayTool, os.DirFS(filepath.Join(directory, "tool")))
		})
	}
}

func claude(version string, groups ...string) policy.RequestInput {
	return policy.RequestInput{
		User:    policy.User{ID: "corp:eva", Groups: groups},
		Client:  policy.Client{Name: "claude-code", Version: version},
		Model:   policy.Model{Name: "claude-fable-5-2", Requested: "best"},
		Request: policy.Request{Format: protocol.FormatMessages},
	}
}

func TestRequest(t *testing.T) {
	t.Parallel()

	engine := policy.New()
	if loadErr := engine.Load(planned); loadErr != nil {
		t.Fatal(loadErr)
	}

	conflict := policy.RequestInput{Client: policy.Client{Name: "codex"}, Request: policy.Request{
		Format: protocol.FormatResponses, Headers: map[string]string{"x-old-setup": "1"},
	}}
	broken := claude("3.0.0")
	broken.Request.Format = "telepathy"

	cases := []struct {
		name    string
		input   policy.RequestInput
		want    policy.Verdict
		refuses bool
		fails   bool
	}{
		{
			name: "deny", input: claude("2.1.0"), refuses: true,
			want: policy.Verdict{Decision: policy.DecisionDeny, Reason: "client_too_old", Message: "Run `claude update`. This gateway needs Claude Code 2.1.347 or later.", Rule: "request/main.sigil:6"},
		},
		{name: "allow", input: claude("3.0.0"), want: policy.Verdict{Decision: policy.DecisionAllow, Reason: "no_rule_matched"}},
		{
			name: "two messages for the same flag", input: conflict,
			want: policy.Verdict{Decision: policy.DecisionFlag, Reason: "not_configured", Message: "Set Codex up with the company's setup tool.", Rule: "request/main.sigil:18"},
		},
		{
			name: "a failed evaluation refuses", input: broken, refuses: true, fails: true,
			want: policy.Verdict{Decision: policy.DecisionDeny, Reason: policy.ReasonFailed, Message: "The gateway could not evaluate its policies. Try again later."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verdict, evalErr := engine.Request(context.Background(), tc.input)
			if (evalErr != nil) != tc.fails {
				t.Fatalf("Request = %v", evalErr)
			}

			if verdict != tc.want || verdict.Refuses() != tc.refuses {
				t.Errorf("verdict = %+v, want %+v", verdict, tc.want)
			}
		})
	}
}

func TestSecret(t *testing.T) {
	t.Parallel()

	set, openErr := policy.Open(planned)
	if openErr != nil {
		t.Fatal(openErr)
	}

	verdict, evalErr := set.Secret(context.Background(), policy.SecretInput{Finding: policy.Finding{Detector: "private-key"}})
	want := policy.Verdict{Decision: policy.DecisionBlock, Reason: "high_risk", Message: "Your prompt contains a private key. Remove it and rotate the key.", Rule: "secrets/main.sigil:4"}

	if evalErr != nil || verdict != want || !verdict.Refuses() {
		t.Errorf("Secret = %+v, %v", verdict, evalErr)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if failed, failure := set.Secret(canceled, policy.SecretInput{}); failure == nil || failed.Decision != policy.DecisionBlock {
		t.Errorf("a failed evaluation gave %+v, %v", failed, failure)
	}
}

func merge(server, base string, groups ...string) policy.ToolInput {
	return policy.ToolInput{
		User:   policy.User{ID: "corp:eva", Groups: groups},
		Client: policy.Client{Name: "claude-code", Version: "3.0.0"},
		Server: policy.Server{Name: server, Groups: []string{"engineering"}, Auth: "user"},
		Tool:   policy.Tool{Name: "merge_pull_request"},
		Call:   policy.Call{Arguments: policy.Arguments([]byte(`{"base":"` + base + `","pull_number":7}`))},
	}
}

func TestTool(t *testing.T) {
	t.Parallel()

	engine := policy.New()
	if loadErr := engine.Load(planned); loadErr != nil {
		t.Fatal(loadErr)
	}

	listed := merge("github", "main")
	listed.Call = policy.Call{Listing: true}

	deletion := merge("github", "main", "contractors")
	deletion.Tool = policy.Tool{Name: "delete_file", Destructive: true}
	deletion.Call = policy.Call{Listing: true}

	write := merge("jira", "main")
	write.Tool = policy.Tool{Name: "create_issue"}

	cases := []struct {
		name    string
		input   policy.ToolInput
		want    policy.Verdict
		refuses bool
	}{
		{
			name: "an argument denies the call", input: merge("github", "main"), refuses: true,
			want: policy.Verdict{Decision: policy.DecisionDeny, Reason: "tool_not_allowed", Message: "Merging to main goes through the merge queue.", Rule: "tool/main.sigil:10"},
		},
		{name: "another argument", input: merge("github", "release-1"), want: policy.Verdict{Decision: policy.DecisionAllow, Reason: "no_rule_matched"}},
		{name: "the tool is still listed", input: listed, want: policy.Verdict{Decision: policy.DecisionAllow, Reason: "no_rule_matched"}},
		{
			name: "a tool that is not listed", input: deletion, refuses: true,
			want: policy.Verdict{Decision: policy.DecisionDeny, Reason: "tool_not_allowed", Message: "Contractors can't run tools that delete or overwrite.", Rule: "tool/main.sigil:6"},
		},
		{
			name: "flag", input: write,
			want: policy.Verdict{Decision: policy.DecisionFlag, Reason: "write_access", Message: "A write to Jira.", Rule: "tool/main.sigil:14"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verdict, evalErr := engine.Tool(context.Background(), tc.input)
			if evalErr != nil {
				t.Fatalf("Tool = %v", evalErr)
			}

			if verdict != tc.want || verdict.Refuses() != tc.refuses {
				t.Errorf("verdict = %+v, want %+v", verdict, tc.want)
			}
		})
	}
}

func TestToolFailsClosed(t *testing.T) {
	t.Parallel()

	set, openErr := policy.Open(planned)
	if openErr != nil {
		t.Fatal(openErr)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	verdict, evalErr := set.Tool(canceled, merge("github", "main"))
	want := policy.Verdict{Decision: policy.DecisionDeny, Reason: policy.ReasonFailed, Message: "The gateway could not evaluate its policies. Try again later."}

	if evalErr == nil || verdict != want || !verdict.Refuses() {
		t.Errorf("a failed evaluation gave %+v, %v", verdict, evalErr)
	}
}

func TestToolReasons(t *testing.T) {
	t.Parallel()

	// Every pair of neighbors: the reason that comes first wins.
	order := []string{
		"client_too_old", "server_not_allowed", "tool_not_allowed", "argument_not_allowed",
		"destructive", "write_access", "open_world", "not_allowed",
	}

	for index := range len(order) - 1 {
		first, second := order[index], order[index+1]

		t.Run(first+" before "+second, func(t *testing.T) {
			t.Parallel()

			set, compileErr := policy.Compile(fstest.MapFS{"tool/a.sigil": &fstest.MapFile{Data: []byte(
				"policy gateway.tool: GatewayTool@1\n" +
					"when call.listing { deny(reason: " + second + ", message: \"second\") }\n" +
					"when call.listing { deny(reason: " + first + ", message: \"first\") }\n" +
					"when true { flag(reason: " + first + ", message: \"flag\") }\n")}})
			if compileErr != nil {
				t.Fatal(compileErr)
			}

			denied, deniedErr := set.Tool(context.Background(), policy.ToolInput{Call: policy.Call{Listing: true}})
			flagged, flaggedErr := set.Tool(context.Background(), policy.ToolInput{})

			if deniedErr != nil || denied.Decision != policy.DecisionDeny || denied.Reason != first || denied.Message != "first" {
				t.Errorf("deny = %+v, %v", denied, deniedErr)
			}

			if flaggedErr != nil || flagged.Decision != policy.DecisionFlag || flagged.Reason != first {
				t.Errorf("flag = %+v, %v", flagged, flaggedErr)
			}
		})
	}
}

func TestArguments(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		arguments string
		want      map[string]string
	}{
		{name: "strings", arguments: `{"base":"main","note":"a \"b\" \/ \u00e9"}`, want: map[string]string{"base": "main", "note": `a "b" / é`}},
		{name: "numbers and booleans", arguments: `{"n":7,"f":1.50,"e":1e3,"neg":-2,"yes":true,"no":false}`, want: map[string]string{"n": "7", "f": "1.50", "e": "1e3", "neg": "-2", "yes": "true", "no": "false"}},
		{name: "nested values and nulls are left out", arguments: `{"a":{"b":"c"},"l":["x"],"z":null,"kept":"k"}`, want: map[string]string{"kept": "k"}},
		{name: "an empty string stays", arguments: ` { "a" : "" } `, want: map[string]string{"a": ""}},
		{name: "long values are cut off", arguments: `{"a":"` + strings.Repeat("x", 5000) + `"}`, want: map[string]string{"a": strings.Repeat("x", 4096)}},
		{name: "no arguments", arguments: ``, want: map[string]string{}},
		{name: "an empty object", arguments: `{}`, want: map[string]string{}},
		{name: "null", arguments: `null`, want: map[string]string{}},
		{name: "a list", arguments: `["base","main"]`, want: map[string]string{}},
		{name: "not JSON", arguments: `{"base":"main"`, want: map[string]string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := policy.Arguments([]byte(tc.arguments)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Arguments = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWithoutPolicies(t *testing.T) {
	t.Parallel()

	engine := policy.New()

	request, requestErr := engine.Request(context.Background(), policy.RequestInput{})
	secret, secretErr := engine.Secret(context.Background(), policy.SecretInput{})
	tool, toolErr := engine.Tool(context.Background(), policy.ToolInput{Tool: policy.Tool{Destructive: true}})

	if requestErr != nil || request.Decision != policy.DecisionAllow || secretErr != nil || secret.Decision != policy.DecisionFlag || engine.Version() != "" {
		t.Errorf("got %+v, %+v", request, secret)
	}

	if want := (policy.Verdict{Decision: policy.DecisionAllow, Reason: "no_rule_matched"}); toolErr != nil || tool != want {
		t.Errorf("Tool = %+v, %v", tool, toolErr)
	}

	var missing *policy.Set

	if verdict, evalErr := missing.Tool(context.Background(), policy.ToolInput{}); evalErr != nil || verdict.Decision != policy.DecisionAllow {
		t.Errorf("Tool without a set = %+v, %v", verdict, evalErr)
	}
}

// A set without the directory `tool` gives the default, and one with only
// that directory leaves the other kinds at theirs.
func TestToolDirectoryIsOptional(t *testing.T) {
	t.Parallel()

	const tool = "policy gateway.tool: GatewayTool@1\nwhen tool.destructive { deny(reason: destructive, message: \"m\") }\n"

	input := policy.ToolInput{Tool: policy.Tool{Name: "delete_file", Destructive: true}}

	cases := []struct {
		name  string
		files map[string]string
		want  policy.Decision
	}{
		{name: "without the directory", files: map[string]string{"request/a.sigil": "policy gateway.request: GatewayRequest@1\n"}, want: policy.DecisionAllow},
		{name: "only the directory", files: map[string]string{"tool/a.sigil": tool}, want: policy.DecisionDeny},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			files := fstest.MapFS{}
			for name, content := range tc.files {
				files[name] = &fstest.MapFile{Data: []byte(content)}
			}

			set, compileErr := policy.Compile(files)
			if compileErr != nil {
				t.Fatal(compileErr)
			}

			verdict, toolErr := set.Tool(context.Background(), input)
			request, requestErr := set.Request(context.Background(), policy.RequestInput{})
			secret, secretErr := set.Secret(context.Background(), policy.SecretInput{})

			if toolErr != nil || verdict.Decision != tc.want {
				t.Errorf("Tool = %+v, %v", verdict, toolErr)
			}

			if requestErr != nil || request.Decision != policy.DecisionAllow || secretErr != nil || secret.Decision != policy.DecisionFlag {
				t.Errorf("Request = %+v, Secret = %+v", request, secret)
			}
		})
	}
}

func TestCompile(t *testing.T) {
	t.Parallel()

	const (
		request = "policy gateway.request: GatewayRequest@1\n"
		secrets = "policy gateway.secrets: SecretFinding@1\n"
		tool    = "policy gateway.tool: GatewayTool@1\n"
	)

	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{name: "both", files: map[string]string{"request/a.sigil": request, "secrets/a.sigil": secrets}},
		{name: "all three", files: map[string]string{"request/a.sigil": request, "secrets/a.sigil": secrets, "tool/a.sigil": tool}},
		{name: "only tools", files: map[string]string{"tool/a.sigil": tool}},
		{name: "a broken tool policy", files: map[string]string{"request/a.sigil": request, "tool/a.sigil": tool + "when true"}, want: "about tools don't compile"},
		{name: "an unknown field of a tool", files: map[string]string{"tool/a.sigil": tool + `when tool.readonly { deny(reason: not_allowed, message: "m") }`}, want: "about tools don't compile"},
		{name: "any layout", files: map[string]string{"tool/a.sigil": request, "b.sigil": tool, "deep/er/c.sigil": secrets}},
		{name: "one kind", files: map[string]string{"secrets/a.sigil": secrets}},
		{name: "other files and hidden ones", files: map[string]string{"request/a.sigil": request, "request/a_test.yaml": "x", "request/..data/a.sigil": request + "when true", "kinds/a.sigil": policy.GatewayRequest.Schema()}},
		{name: "no policies", files: map[string]string{"request/a_test.yaml": "x", "README.md": "x"}, want: "There are no policies."},
		{name: "a kind the gateway doesn't have", files: map[string]string{"request/a.sigil": request, "b.sigil": "policy b: GatewayRequests@1\n"}, want: "a kind that the gateway doesn't have"},
		{name: "two policies of one kind", files: map[string]string{"a.sigil": request, "b.sigil": "policy other: GatewayRequest@1\n"}},
		{name: "every kind", files: map[string]string{"a.sigil": request + "---\n" + secrets + "---\n" + tool, "b.sigil": "policy a: GatewayAccess@1\n---\npolicy m: GatewayModel@1\n---\npolicy t: GatewayTranslation@1\n---\npolicy s: GatewayServerRoute@1\n---\npolicy b: GatewayBudget@1\n"}},
		{name: "a module without a kind", files: map[string]string{"names.sigil": "module names\npub let fable = \"claude-fable-*\"\n", "a.sigil": "policy m: GatewayModel@1\nuse names.{fable}\nmatch model.name {\n  like \"claude-fable-*\" if fable != \"\" => route(reason: must_not_be_stored, via: [Step(upstream: \"bedrock-zdr\")], retention: none)\n}\n"}},
		{name: "one of two is broken", files: map[string]string{"request/a.sigil": request, "secrets/a.sigil": secrets + "when true"}, want: "about secrets don't compile"},
		{name: "unknown field", files: map[string]string{"request/a.sigil": request + `when client.nme == "x" { deny(reason: not_allowed, message: "m") }`}, want: "don't compile"},
		{name: "kinds in one file", files: map[string]string{"request/a.sigil": request + "---\n" + secrets}},
		{name: "too large", files: map[string]string{"request/a.sigil": request + strings.Repeat("// x\n", 2<<20)}, want: "can't be read"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			files := fstest.MapFS{}

			var packed bytes.Buffer

			archive := zip.NewWriter(&packed)

			for name, content := range tc.files {
				files[name] = &fstest.MapFile{Data: []byte(content)}

				writer, createErr := archive.Create(name)
				if createErr != nil {
					t.Fatal(createErr)
				}

				_, _ = writer.Write([]byte(content))
			}

			if closeErr := archive.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}

			set, compileErr := policy.Compile(files)
			unpacked, unpackErr := policy.Unpack(packed.Bytes())

			if (compileErr == nil) != (tc.want == "") || (unpackErr == nil) != (tc.want == "") {
				t.Fatalf("Compile = %v, Unpack = %v", compileErr, unpackErr)
			}

			if tc.want != "" {
				if !strings.Contains(compileErr.Error(), tc.want) || set != nil {
					t.Errorf("Compile = %v", compileErr)
				}

				return
			}

			if set.Version() == "" || set.Version() != unpacked.Version() {
				t.Errorf("version %q as a directory and %q as a zip file", set.Version(), unpacked.Version())
			}
		})
	}
}

func TestPack(t *testing.T) {
	t.Parallel()

	first, firstErr := policy.Pack(planned)
	second, secondErr := policy.Pack(planned)

	if firstErr != nil || secondErr != nil || !bytes.Equal(first, second) {
		t.Fatalf("packing twice gave different files: %v, %v", firstErr, secondErr)
	}

	set, openErr := policy.Open(planned)
	unpacked, unpackErr := policy.Unpack(first)

	if openErr != nil || unpackErr != nil || set.Version() != unpacked.Version() {
		t.Errorf("Open = %v, Unpack = %v", openErr, unpackErr)
	}

	for _, location := range []string{t.TempDir(), filepath.Join(planned, "missing")} {
		if packed, packErr := policy.Pack(location); packErr == nil || packed != nil {
			t.Errorf("packing %s succeeded", location)
		}
	}
}

func TestLoadKeepsTheLastValidPolicies(t *testing.T) {
	t.Parallel()

	engine := policy.New()
	if loadErr := engine.Load(planned); loadErr != nil {
		t.Fatal(loadErr)
	}

	before := engine.Version()
	broken := filepath.Join(t.TempDir(), "policies.zip")

	if writeErr := os.WriteFile(broken, []byte("no zip"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	for _, location := range []string{broken, broken + ".missing", t.TempDir()} {
		if loadErr := engine.Load(location); loadErr == nil {
			t.Errorf("loading %s succeeded", location)
		}
	}

	if verdict, _ := engine.Request(context.Background(), claude("1.0")); engine.Version() != before || verdict.Decision != policy.DecisionDeny {
		t.Errorf("version %s, verdict %+v", engine.Version(), verdict)
	}
}

func TestReplaceWhileEvaluating(t *testing.T) {
	t.Parallel()

	set, openErr := policy.Open(planned)
	if openErr != nil {
		t.Fatal(openErr)
	}

	engine := policy.New()

	var group sync.WaitGroup

	for range 4 {
		group.Go(func() {
			for range 200 {
				if _, evalErr := engine.Request(context.Background(), claude("1.0")); evalErr != nil {
					t.Error(evalErr)
				}
			}
		})
	}

	for range 200 {
		engine.Use(set)
		engine.Use(nil)
	}

	group.Wait()
}

func TestOlderThan(t *testing.T) {
	t.Parallel()

	cases := []struct {
		version string
		minimum string
		want    policy.Decision
	}{
		{version: "2.1.346", minimum: "2.1.347", want: "deny"},
		{version: "2.1.347", minimum: "2.1.347", want: "allow"},
		{version: "2.10.0", minimum: "2.9.9", want: "allow"},
		{version: "v3", minimum: "2.1.347", want: "allow"},
		{version: "2.1", minimum: "2.1.0", want: "allow"},
		{version: "2.1", minimum: "2.1.1", want: "deny"},
		{version: "2.1.347-beta.2", minimum: "2.1.347", want: "deny"},
		{version: "2.1.348-beta", minimum: "2.1.347", want: "allow"},
		{version: "2.1.347+build.5", minimum: "2.1.347", want: "allow"},
		{version: "", minimum: "1", want: "deny"},
		{version: "latest", minimum: "0", want: "deny"},
		{version: "1.x", minimum: "0", want: "deny"},
		{version: "99999999999999999999999", minimum: "1", want: "deny"},
		{version: "1.0", minimum: "one", want: "failed"},
	}

	for _, tc := range cases {
		t.Run(tc.version+" and "+tc.minimum, func(t *testing.T) {
			t.Parallel()

			set, compileErr := policy.Compile(fstest.MapFS{"request/a.sigil": &fstest.MapFile{Data: []byte(
				"policy gateway.request: GatewayRequest@1\nwhen older_than(client.version, \"" + tc.minimum + "\") { deny(reason: not_allowed, message: \"m\") }")}})
			if compileErr != nil {
				t.Fatal(compileErr)
			}

			verdict, evalErr := set.Request(context.Background(), policy.RequestInput{Client: policy.Client{Version: tc.version}})
			if evalErr != nil {
				verdict.Decision = "failed"
			}

			if verdict.Decision != tc.want {
				t.Errorf("decision = %s, want %s", verdict.Decision, tc.want)
			}
		})
	}
}

func TestHeaders(t *testing.T) {
	t.Parallel()

	got := policy.Headers(http.Header{
		"User-Agent": {"claude-cli/2.1"}, "X-Session-Id": {"a", "b"}, "X-Long": {strings.Repeat("x", 5000)}, "Empty": nil,
		"Authorization": {"s"}, "Proxy-Authorization": {"s"}, "Cookie": {"s"}, "X-Api-Key": {"s"}, "X-Amz-Security-Token": {"s"}, "X-Goog-Iap-Jwt-Assertion": {"s"},
	})
	want := map[string]string{"user-agent": "claude-cli/2.1", "x-session-id": "a", "x-long": strings.Repeat("x", 1024)}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("Headers = %v", got)
	}
}

func BenchmarkRequest(b *testing.B) {
	set, openErr := policy.Open(planned)
	if openErr != nil {
		b.Fatal(openErr)
	}

	input := claude("3.0.0", "engineering")

	b.ReportAllocs()

	for b.Loop() {
		if _, evalErr := set.Request(context.Background(), input); evalErr != nil {
			b.Fatal(evalErr)
		}
	}
}

func BenchmarkTool(b *testing.B) {
	set, openErr := policy.Open(planned)
	if openErr != nil {
		b.Fatal(openErr)
	}

	listed := merge("github", "release-1", "engineering")
	listed.Call = policy.Call{Listing: true}

	cases := []struct {
		name  string
		set   *policy.Set
		input policy.ToolInput
	}{
		{name: "listing", set: set, input: listed},
		{name: "call", set: set, input: merge("github", "release-1", "engineering")},
		{name: "denied", set: set, input: merge("github", "main", "engineering")},
		{name: "no_policies", set: &policy.Set{}, input: listed},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				if _, evalErr := tc.set.Tool(context.Background(), tc.input); evalErr != nil {
					b.Fatal(evalErr)
				}
			}
		})
	}
}

func BenchmarkArguments(b *testing.B) {
	arguments := []byte(`{"owner":"spechtlabs","repo":"ai-gateway","pull_number":7,"base":"main","squash":true,"labels":["a","b"]}`)

	b.ReportAllocs()

	for b.Loop() {
		if len(policy.Arguments(arguments)) != 5 {
			b.Fatal("arguments are missing")
		}
	}
}

// pack returns the files as the zip file replicas get.
func pack(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var packed bytes.Buffer

	archive := zip.NewWriter(&packed)

	for name, content := range files {
		writer, createErr := archive.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}

		_, _ = writer.Write([]byte(content))
	}

	if closeErr := archive.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	return packed.Bytes()
}

// A worker never shares a tree of which a kind doesn't compile. A replica
// that gets one all the same keeps what it has of that kind and takes the
// rest. One that starts has nothing to keep, so it takes nothing and says
// why.
func TestPackedPolicies(t *testing.T) {
	t.Parallel()

	const (
		access   = "policy a: GatewayAccess@1\n\nwhen true {\n  models(reason: everyone, groups: [\"general\"])\n}\n"
		narrower = "policy a: GatewayAccess@1\n\nwhen \"engineering\" in user.groups {\n  models(reason: engineers, groups: [\"general\"])\n}\n"
		models   = "policy m: GatewayModel@1\n\nwhen true {\n  route(reason: first, via: [Step(upstream: \"one\")])\n}\n"
		moved    = "policy m: GatewayModel@1\n\nwhen true {\n  route(reason: second, via: [Step(upstream: \"two\")])\n}\n"
	)

	good := pack(t, map[string]string{"access.sigil": access, "models.sigil": models})
	half := pack(t, map[string]string{"access.sigil": narrower + "when true", "models.sigil": moved})

	// A worker shares a tree only when all of it compiles.
	if _, unpackErr := policy.Unpack(half); unpackErr == nil || !strings.Contains(unpackErr.Error(), "about access don't compile") {
		t.Errorf("Unpack of a half broken tree = %v", unpackErr)
	}

	if _, unpackErr := policy.Unpack([]byte("policy a: GatewayAccess@1")); unpackErr == nil || !strings.Contains(unpackErr.Display(), "zip") {
		t.Errorf("Unpack of something else than a zip file = %v", unpackErr)
	}

	upstream := func(engine *policy.Engine) string {
		plan, planErr := engine.Current().Model(t.Context(), policy.User{}, "m", func(string) []string { return nil })
		if planErr != nil || len(plan.Steps) != 1 {
			return ""
		}

		return plan.Steps[0].Upstream
	}

	granted := func(engine *policy.Engine) int {
		access, accessErr := engine.Current().Access(t.Context(), policy.AccessInput{})
		if accessErr != nil {
			t.Fatal(accessErr)
		}

		return len(access.Models)
	}

	running := policy.New()
	if loadErr := running.LoadPacked(good); loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if loadErr := running.LoadPacked(half); loadErr == nil || !strings.Contains(loadErr.Error(), "about access don't compile") {
		t.Fatalf("LoadPacked of a half broken tree = %v", loadErr)
	}

	// The rules about models are the new ones, the ones about access the
	// last that compiled.
	if upstream(running) != "two" || granted(running) != 1 {
		t.Errorf("a running replica routes to %q and grants %d groups, want the new route and the old grant", upstream(running), granted(running))
	}

	// Whoever remembers versions hears that the half broken tree was
	// taken, and what is wrong with it. Then the tree before it is a new
	// version again, and comes back.
	var kept []string

	follow := running.Follow(func(problem humane.Error) { kept = append(kept, problem.Error()) })
	if followErr := follow(half); followErr != nil || len(kept) != 1 || !strings.Contains(kept[0], "about access don't compile") {
		t.Errorf("Follow of a half broken tree = %v, told %q", followErr, kept)
	}

	if followErr := follow(good); followErr != nil || upstream(running) != "one" || len(kept) != 1 {
		t.Errorf("Follow of the tree before = %v, routes to %q, told %q", followErr, upstream(running), kept)
	}

	if followErr := policy.New().Follow(nil)(half); followErr == nil {
		t.Error("a starting replica counts a half broken tree as loaded")
	}

	starting := policy.New()
	if loadErr := starting.LoadPacked(half); loadErr == nil {
		t.Fatal("a starting replica took a half broken tree without a word")
	}

	if upstream(starting) != "" || len(starting.Current().Kinds()) != 0 {
		t.Errorf("a starting replica routes to %q with the kinds %v, want nothing", upstream(starting), starting.Current().Kinds())
	}
}

// The groups a tree tests are read from its text, so that a check can ask
// the rules for each of them.
func TestGroupsOfATree(t *testing.T) {
	t.Parallel()

	set, compileErr := policy.Compile(fstest.MapFS{
		"a.sigil": &fstest.MapFile{Data: []byte("policy a: GatewayAccess@1\n\nwhen \"sales\" not in user.groups {\n  models(reason: everyone, groups: [\"general\"])\n}\n\n" +
			"when \"engineering\" in user.groups or \"sre\"  in  user.groups {\n  models(reason: builders, groups: [\"fable\"])\n}\n")},
		"b.sigil": &fstest.MapFile{Data: []byte("policy b: GatewayBudget@1\n\nwhen \"engineering\" in user.groups {\n  limit(reason: plan, budget: \"weekly\", dollars: 600)\n}\n")},
	})
	if compileErr != nil {
		t.Fatal(compileErr.Display())
	}

	if got := strings.Join(set.Groups(), " "); got != "engineering sales sre" {
		t.Errorf("groups = %q", got)
	}

	if got := (&policy.Set{}).Groups(); len(got) != 0 {
		t.Errorf("groups of no policies = %v", got)
	}
}
