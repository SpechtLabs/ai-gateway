package policy_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The documentation highlights Sigil code with a copy of the grammar that
// the Sigil editor extension ships. The copy has to be the grammar of the
// Sigil version this module uses, or new syntax is not highlighted.
//
// To update the copy after a new Sigil version:
//
//	cp "$(go list -m -f '{{.Dir}}' github.com/spechtlabs/sigil)/editors/vscode/syntaxes/sigil.tmLanguage.json" docs/.vuepress/
func TestDocsGrammarMatchesSigil(t *testing.T) {
	t.Parallel()

	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/spechtlabs/sigil").Output()
	if err != nil {
		t.Fatalf("find the Sigil module: %v", err)
	}

	want, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "editors", "vscode", "syntaxes", "sigil.tmLanguage.json"))
	if err != nil {
		t.Fatalf("read the grammar of the Sigil module: %v", err)
	}

	got, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", ".vuepress", "sigil.tmLanguage.json"))
	if err != nil {
		t.Fatalf("read the grammar of the documentation: %v", err)
	}

	if string(want) != string(got) {
		t.Fatal("docs/.vuepress/sigil.tmLanguage.json differs from the grammar of the Sigil version in go.mod; copy it again as the comment above says")
	}
}
