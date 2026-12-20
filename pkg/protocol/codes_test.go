package protocol_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// declared reads the codes out of codes.go, so that a new constant can't be
// forgotten in Codes.
func declared(t *testing.T) []string {
	t.Helper()

	file, parseErr := parser.ParseFile(token.NewFileSet(), "codes.go", nil, 0)
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	var codes []string

	ast.Inspect(file, func(node ast.Node) bool {
		spec, isValue := node.(*ast.ValueSpec)
		if !isValue {
			return true
		}

		if kind, isNamed := spec.Type.(*ast.Ident); isNamed && kind.Name == "Code" {
			literal, _ := spec.Values[0].(*ast.BasicLit)

			text, unquoteErr := strconv.Unquote(literal.Value)
			if unquoteErr != nil {
				t.Fatal(unquoteErr)
			}

			codes = append(codes, text)
		}

		return true
	})

	slices.Sort(codes)

	return codes
}

// Programs match on these codes, and people look them up. The list in the
// code, the list in the documentation and the constants have to be the same.
func TestCodesAreDocumented(t *testing.T) {
	t.Parallel()

	listed := make([]string, 0, len(protocol.Codes()))
	for _, code := range protocol.Codes() {
		listed = append(listed, string(code))
	}

	slices.Sort(listed)

	if constants := declared(t); !slices.Equal(listed, constants) {
		t.Errorf("Codes() returns %v, codes.go declares %v", listed, constants)
	}

	if len(slices.Compact(slices.Clone(listed))) != len(listed) {
		t.Errorf("a code is listed twice: %v", listed)
	}

	page, readErr := os.ReadFile("../../docs/guides/troubleshooting.md")
	if readErr != nil {
		t.Fatal(readErr)
	}

	rows := regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| [^|]+ \\| [^|]+ \\| \\[").FindAllSubmatch(page, -1)

	documented := make([]string, 0, len(rows))
	for _, row := range rows {
		documented = append(documented, string(row[1]))
	}

	slices.Sort(documented)

	if !slices.Equal(listed, documented) {
		t.Errorf("the gateway answers with %v,\ndocs/guides/troubleshooting.md lists %v", listed, documented)
	}
}

func TestErrorCode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		failure protocol.Failure
		want    protocol.Code
	}{
		{name: "its own", failure: protocol.Failure{Status: 403, Code: protocol.CodeSecret}, want: protocol.CodeSecret},
		{name: "a budget", failure: protocol.Failure{Status: 429, Budget: true}, want: protocol.CodeBudget},
		{name: "no sign-in", failure: protocol.Failure{Status: 401}, want: protocol.CodeSignIn},
		{name: "refused", failure: protocol.Failure{Status: 403}, want: protocol.CodePolicyDenied},
		{name: "nothing there", failure: protocol.Failure{Status: 404}, want: protocol.CodeUnknownEndpoint},
		{name: "too large", failure: protocol.Failure{Status: 413}, want: protocol.CodeTooLarge},
		{name: "too many", failure: protocol.Failure{Status: 429}, want: protocol.CodeConcurrency},
		{name: "inside the gateway", failure: protocol.Failure{Status: 500}, want: protocol.CodeGatewayError},
		{name: "anything else", failure: protocol.Failure{Status: 422}, want: protocol.CodeInvalidRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.failure.ErrorCode(); got != tc.want {
				t.Errorf("code = %q, want %q", got, tc.want)
			}
		})
	}
}
