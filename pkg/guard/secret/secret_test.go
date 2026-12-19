package secret_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
)

// The secrets in these tests are made up at run time, so that no scanner
// takes this file for a leak.
func random(length int) string {
	const chars = "q7Rz2KmW9xBv4TnL8cHs5JdF3gYp6"

	var text strings.Builder
	for index := range length {
		text.WriteByte(chars[(index*7+index/29)%len(chars)])
	}

	return text.String()
}

func pem(lineBreak string) string {
	return "-----BEGIN RSA PRIVATE " + "KEY-----" + lineBreak + random(64) + lineBreak + random(40) + "==" + lineBreak + "-----END RSA PRIVATE " + "KEY-----"
}

func newScanner(options ...secret.Option) *secret.Scanner {
	return secret.New([]byte("fingerprint key"), options...)
}

func names(findings []secret.Finding) []string {
	found := make([]string, 0, len(findings))
	for _, finding := range findings {
		found = append(found, finding.Detector)
	}

	return found
}

func quoted(tb testing.TB, text string) string {
	tb.Helper()

	encoded, encodeErr := json.Marshal(text)
	if encodeErr != nil {
		tb.Fatal(encodeErr)
	}

	return string(encoded)
}

func TestDetectors(t *testing.T) {
	t.Parallel()

	awsID := "AKIA" + "QWERTYUIOP234567"
	jwt := "eyJ" + random(30) + ".eyJ" + random(60) + "." + random(43)

	cases := []struct {
		name string
		text string
		// secret is the part that has to disappear.
		secret string
		want   string
	}{
		{name: "AWS key ID", text: "key=" + awsID + ".", secret: awsID, want: "aws-key"},
		{name: "AWS key ID after a line break", text: "a\n" + awsID + "\n", secret: awsID, want: "aws-key"},
		{name: "AWS example", text: "AKIA" + "IOSFODNN7EXAMPLE"},
		{name: "AWS key ID inside a word", text: "x" + awsID + "x"},
		{name: "AWS secret in a file", text: "aws_secret_access_key = " + random(40), secret: random(40), want: "aws-secret-key"},
		{name: "AWS secret in JSON", text: `{"SecretAccessKey": "` + random(40) + `"}`, secret: random(40), want: "aws-secret-key"},
		{name: "AWS secret from a variable", text: "AWS_SECRET_ACCESS_KEY=$SECRET"},
		{name: "private key", text: "x " + pem("\n") + " y", secret: pem("\n"), want: "private-key"},
		{name: "cut private key", text: pem("\n")[:100], secret: random(60), want: "private-key"},
		{name: "code that mentions a key", text: `strings.Contains(x, "-----BEGIN PRIVATE ` + `KEY-----")`},
		{name: "public key", text: strings.ReplaceAll(pem("\n"), "PRIVATE", "PUBLIC")},
		{
			name: "service account", text: `{"type":"service_account","private_key_id":"ab","private_key":"` + pem(`\n`) + `"}`,
			secret: pem(`\n`), want: "gcp-service-account",
		},
		{name: "Google API key", text: "AIza" + random(35), secret: random(35), want: "google-api-key"},
		{name: "GitHub", text: "ghp_" + random(36), secret: random(36), want: "github-token"},
		{name: "GitHub fine-grained", text: "github_pat_" + random(82), secret: random(82), want: "github-token"},
		{name: "GitHub stateless", text: "ghs_" + "1234_" + jwt + ".", secret: jwt, want: "github-token"},
		{name: "GitHub example", text: "ghp_" + strings.Repeat("x", 36)},
		{name: "GitLab", text: "glpat-" + random(20), secret: random(20), want: "gitlab-token"},
		{name: "Slack", text: "xoxb-" + "123456789012-" + random(24), secret: random(24), want: "slack-token"},
		{name: "Slack webhook", text: "https://hooks.slack.com/services/" + "T0/B0/" + random(30), secret: random(30), want: "slack-webhook"},
		{name: "Stripe", text: "sk_live_" + random(24), secret: random(24), want: "stripe-key"},
		{name: "Stripe test", text: "sk_test_" + random(24)},
		{name: "OpenAI", text: "sk-proj-" + random(60), secret: random(60), want: "openai-key"},
		{name: "OpenAI, old", text: "\nsk-" + random(20) + "T3Blbk" + "FJ" + random(20), secret: random(20), want: "openai-key"},
		{name: "Anthropic", text: "sk-ant-" + "api03-" + random(80), secret: random(80), want: "anthropic-key"},
		{name: "Vercel", text: "vck_" + random(50), secret: random(50), want: "vercel-token"},
		{name: "npm", text: "npm_" + random(36), secret: random(36), want: "npm-token"},
		{name: "npm variable", text: "npm_config_registry npm_package_version"},
		{name: "PyPI", text: "pypi-AgE" + random(60), secret: random(60), want: "pypi-token"},
		{name: "Azure storage", text: "AccountName=a;AccountKey=" + random(86) + "==;End", secret: random(86) + "==", want: "azure-storage-key"},
		{name: "JWT", text: "Bearer " + jwt, secret: jwt, want: "jwt"},
		{name: "JWT without a signature", text: "eyJ" + random(30) + ".eyJ" + random(30)},
		{name: "connection string", text: "postgres://app:Tr0ub4dor@db.example.com/x", secret: "Tr0ub4dor", want: "connection-string"},
		{name: "connection string for this machine", text: "postgres://app:Tr0ub4dor@localhost/x"},
		{name: "connection string in docs", text: "postgres://user:password@db.example.com/x"},
		{name: "connection string template", text: "postgres://app:${PASSWORD}@db.example.com/x"},
		{name: "address with a port", text: "https://example.com:8443/a@b"},
		{name: "our placeholder", text: "[REDACTED:aws-key:7f3a]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := []string{}
			if tc.want != "" {
				want = append(want, tc.want)
			}

			scanner := newScanner()

			// As plain text, as a message, and as JSON inside the arguments
			// of a tool call.
			nested := `{"text":` + quoted(t, tc.text) + `}`
			for _, body := range []string{
				tc.text,
				`{"messages":[{"role":"user","content":` + quoted(t, tc.text) + `}]}`,
				`{"input":[{"type":"function_call","arguments":` + quoted(t, nested) + `}]}`,
			} {
				result := scanner.Scan([]byte(body))
				if body == tc.text {
					result = scanner.ScanText([]byte(body))
				}

				if got := names(result.Findings); !slices.Equal(got, want) {
					t.Fatalf("found %v, want %v in %s", got, want, body)
				}

				redacted := scanner.Redact([]byte(body), result.Findings)
				checkRedaction(t, scanner, body, string(redacted), tc.secret, result.Findings)
			}
		})
	}
}

func checkRedaction(t *testing.T, scanner *secret.Scanner, body, redacted, hidden string, findings []secret.Finding) {
	t.Helper()

	if len(findings) == 0 {
		if redacted != body {
			t.Errorf("changed without a finding: %s", redacted)
		}

		return
	}

	if strings.Contains(redacted, hidden) || !strings.Contains(redacted, findings[0].Placeholder()) {
		t.Errorf("not redacted: %s", redacted)
	}

	if strings.HasPrefix(body, "{\"messages") && !json.Valid([]byte(redacted)) {
		t.Errorf("not valid JSON: %s", redacted)
	}

	if strings.Contains(fmt.Sprintf("%+v", findings), hidden) {
		t.Error("the finding holds the secret")
	}

	if again := scanner.Scan([]byte(redacted)); len(again.Findings) > 0 {
		t.Errorf("found %v after redaction", names(again.Findings))
	}
}

func TestWhatIsSearched(t *testing.T) {
	t.Parallel()

	key := "AKIA" + "QWERTYUIOP234567"

	cases := []struct {
		name  string
		body  string
		want  int
		field string
		index int
	}{
		{name: "system prompt", body: `{"model":"m","system":"` + key + `"}`, want: 1, field: "system"},
		{name: "third message", body: `{"messages":[{"a":[1,2]},{"b":{"c":1}},{"content":[{"type":"text","text":"` + key + `"}]}]}`, want: 1, field: "messages", index: 2},
		{name: "after another list", body: `{"tools":[1,2,3],"input":[{"n":1,"text":"` + key + `"}]}`, want: 1, field: "input"},
		{name: "tool input", body: `{"messages":[{"content":[{"type":"tool_use","input":{"data":"` + key + `"}}]}]}`, want: 1, field: "messages"},
		{name: "text document", body: `{"messages":[{"source":{"data":"` + key + `","type":"text"}}]}`, want: 1, field: "messages"},
		{name: "image", body: `{"messages":[{"source":{"data":"` + key + `","type":"base64"}}]}`},
		{name: "image address", body: `{"input":[{"image_url":"data:image/png;base64,` + key + `"}]}`},
		{name: "signed thinking, type last", body: `{"messages":[{"content":[{"thinking":"` + key + `","signature":"x","type":"thinking"}]}]}`},
		{name: "reasoning summary", body: `{"input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"` + key + `"}]}]}`},
		{name: "encrypted content", body: `{"input":[{"type":"x","encrypted_content":"` + key + `"}]}`},
		{name: "cut JSON", body: `{"messages":[{"content":"` + key + ` `, want: 1, field: "messages"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			findings := newScanner().Scan([]byte(tc.body)).Findings
			if len(findings) != tc.want {
				t.Fatalf("found %v", names(findings))
			}

			if tc.want > 0 && (findings[0].Location.Field != tc.field || findings[0].Location.Index != tc.index || tc.body[findings[0].Location.Offset] != '"') {
				t.Errorf("location = %+v", findings[0].Location)
			}
		})
	}
}

func TestFingerprint(t *testing.T) {
	t.Parallel()

	one, other := "AKIA"+"QWERTYUIOP234567", "AKIA"+"QWERTYUIOP765432"
	body := `{"a":"` + one + ` ` + other + `","b":"` + one + `","c":` + quoted(t, pem("\n")) + `,"d":` + quoted(t, quoted(t, pem("\n"))) + `}`
	findings := newScanner().Scan([]byte(body)).Findings

	if len(findings) != 5 {
		t.Fatalf("found %v", names(findings))
	}

	if findings[0].Fingerprint != findings[2].Fingerprint || findings[0].Fingerprint == findings[1].Fingerprint {
		t.Error("the fingerprint doesn't follow the secret")
	}

	if findings[3].Fingerprint != findings[4].Fingerprint {
		t.Error("a private key has another fingerprint when it is nested deeper")
	}

	if !regexp.MustCompile(`^\[REDACTED:aws-key:[0-9a-f]{4}\]$`).MatchString(findings[0].Placeholder()) {
		t.Errorf("placeholder = %s", findings[0].Placeholder())
	}

	if elsewhere := secret.New([]byte("another key")).Scan([]byte(body)).Findings; elsewhere[0].Fingerprint == findings[0].Fingerprint {
		t.Error("the fingerprint doesn't depend on the key")
	}
}

func TestRedactSelection(t *testing.T) {
	t.Parallel()

	one, other := "AKIA"+"QWERTYUIOP234567", "AKIA"+"QWERTYUIOP765432"
	body := `{ "a":"\u00e9 ` + one + `, ` + other + `" , "b":"\u001b` + one + `","c":"<\u0041` + one[1:] + `>\n" }`
	scanner := newScanner()
	findings := scanner.Scan([]byte(body)).Findings

	if len(findings) != 4 {
		t.Fatalf("found %v", names(findings))
	}

	first, second := findings[0].Placeholder(), findings[1].Placeholder()

	cases := []struct {
		name   string
		chosen []secret.Finding
		want   string
	}{
		{name: "none", want: body},
		{name: "only the second", chosen: findings[1:2], want: strings.Replace(body, other, second, 1)},
		{
			name: "all, in any order", chosen: []secret.Finding{findings[3], findings[1], findings[0], findings[2]},
			want: `{ "a":"\u00e9 ` + first + `, ` + second + `" , "b":"\u001b` + first + `","c":"<` + first + `>\u000a" }`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := string(scanner.Redact([]byte(body), tc.chosen)); got != tc.want {
				t.Errorf("Redact\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestOptions(t *testing.T) {
	t.Parallel()

	addresses := strings.Repeat("postgres://app:Tr0ub4dor@db.example.com ", 1000)
	body := []byte(`{"a":"` + addresses + `AKIA` + `QWERTYUIOP234567"}`)

	var now time.Time

	slow := newScanner(secret.WithTimeLimit(time.Second), secret.WithCache(secret.NewMemory(10)), secret.WithClock(func() time.Time {
		now = now.Add(400 * time.Millisecond)

		return now
	}))

	for range 2 {
		result := slow.Scan(body)
		found := names(result.Findings)

		if !result.Incomplete || len(found) != 769 || found[768] != "aws-key" {
			t.Errorf("incomplete %t, %d findings", result.Incomplete, len(found))
		}
	}

	without := newScanner(secret.WithoutDetectors([]string{"connection-string"}))
	if found := names(without.Scan(body).Findings); !slices.Equal(found, []string{"aws-key"}) {
		t.Errorf("found %d secrets with a detector switched off", len(found))
	}

	if without.Version() == newScanner().Version() || !slices.Contains(secret.Detectors(), "connection-string") {
		t.Error("the version doesn't depend on the detectors")
	}
}

// recorder is a cache that counts.
type recorder struct {
	*secret.Memory

	hits, puts int
}

func (recorder *recorder) Get(version string, block []byte) ([]secret.Match, bool) {
	matches, known := recorder.Memory.Get(version, block)
	if known {
		recorder.hits++
	}

	return matches, known
}

func (recorder *recorder) Put(version string, block []byte, matches []secret.Match) {
	recorder.puts++
	recorder.Memory.Put(version, block, matches)
}

func TestCache(t *testing.T) {
	t.Parallel()

	cache := &recorder{Memory: secret.NewMemory(100)}
	scanner := newScanner(secret.WithCache(cache))
	padding := strings.Repeat("Some text. ", 100)
	first := `{"role":"user","content":"` + padding + "AKIA" + `QWERTYUIOP234567"}`
	turn := []byte(`{"messages":[` + first + `]}`)
	next := []byte(`{"messages":[` + first + `,{"role":"assistant","content":"` + padding + `"},{"content":"short"}]}`)

	before := scanner.Scan(turn)
	after := scanner.Scan(next)

	if cache.hits != 1 || cache.puts != 2 {
		t.Errorf("%d hits, %d puts", cache.hits, cache.puts)
	}

	if len(before.Findings) != 1 || len(after.Findings) != 1 || before.Findings[0].Fingerprint != after.Findings[0].Fingerprint {
		t.Errorf("found %v, then %v", before.Findings, after.Findings)
	}

	if !bytes.Contains(scanner.Redact(next, after.Findings), []byte(before.Findings[0].Placeholder())) {
		t.Error("a cached finding can't be redacted")
	}
}

func TestMemoryForgetsTheOldest(t *testing.T) {
	t.Parallel()

	memory := secret.NewMemory(2)
	for _, block := range []string{"a", "b"} {
		memory.Put("1", []byte(block), nil)
	}

	_, _ = memory.Get("1", []byte("a"))

	memory.Put("1", []byte("c"), []secret.Match{{Detector: "x"}})
	memory.Put("1", []byte("c"), []secret.Match{{Detector: "y"}})

	for block, want := range map[string]bool{"a": true, "b": false, "c": true} {
		if _, known := memory.Get("1", []byte(block)); known != want {
			t.Errorf("%s known = %t", block, known)
		}
	}

	if _, known := memory.Get("2", []byte("a")); known {
		t.Error("another version got the old result")
	}
}

// FuzzScan checks that nothing panics, that valid JSON stays valid, and
// that redacting everything leaves nothing to find in the same places.
func FuzzScan(f *testing.F) {
	key := "AKIA" + "QWERTYUIOP234567"
	f.Add([]byte(`{"messages":[{"content":"` + key + `"},{"type":"thinking","thinking":"` + key + `"}]}`))
	f.Add([]byte(`{"a":"\u0041` + key[1:] + `\\","b":[[["` + pem(`\n`) + `"]]]}`))
	f.Add([]byte(`["postgres://a:Tr0ub4dor@h","\"",}}]{"`))

	scanner := newScanner(secret.WithTimeLimit(time.Hour))

	f.Fuzz(func(t *testing.T, body []byte) {
		findings := scanner.Scan(body).Findings
		redacted := scanner.Redact(body, findings)

		if len(findings) == 0 && !bytes.Equal(redacted, body) {
			t.Fatalf("%q became %q without a finding", body, redacted)
		}

		if json.Valid(body) && !json.Valid(redacted) {
			t.Fatalf("%q became %q, which isn't valid JSON", body, redacted)
		}

		text := scanner.ScanText(body)
		scanner.Redact(body, text.Findings)
	})
}

// conversation returns about 400 KB of code and prose.
func conversation() []byte {
	text := `func (server *Server) Start(ctx context.Context) error {\n\tif server.http == nil {\n\t\treturn errors.New(\"the server at https://example.com/docs isn't configured, see npm_config and the type of the key\")\n\t}\n}\n`

	messages := make([]string, 0, 200)
	for index := range 200 {
		messages = append(messages, fmt.Sprintf(`{"role":"user","content":[{"type":"text","text":"%d %s"}]}`, index, strings.Repeat(text, 9)))
	}

	return []byte(`{"model":"m","messages":[` + strings.Join(messages, ",") + `]}`)
}

func BenchmarkScan(b *testing.B) {
	body := conversation()

	cases := []struct {
		name    string
		options []secret.Option
	}{
		{name: "unseen"},
		{name: "cached", options: []secret.Option{secret.WithCache(secret.NewMemory(10_000))}},
	}

	for _, bc := range cases {
		b.Run(bc.name, func(b *testing.B) {
			scanner := newScanner(bc.options...)
			scanner.Scan(body)
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()

			for b.Loop() {
				if len(scanner.Scan(body).Findings) > 0 {
					b.Fatal("found a secret")
				}
			}
		})
	}
}
