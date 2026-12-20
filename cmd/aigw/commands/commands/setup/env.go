package setup

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// environment is what a program for the OpenAI or the Anthropic API needs
// to know, and the machine-readable result of `aigw setup --env`.
type environment struct {
	// OpenAI is the base URL for the OpenAI API, with `/v1`.
	OpenAI string `json:"openaiBaseUrl"`

	// Anthropic is the base URL for the Anthropic API, without `/v1`.
	Anthropic string `json:"anthropicBaseUrl"`

	// TokenCommand prints a fresh token.
	TokenCommand []string `json:"tokenCommand"`

	// Variables are the names the SDKs read, with what goes into them: an
	// address, or `token` for the output of the command.
	Variables []variable `json:"variables"`
}

// variable is one line for the shell.
type variable struct {
	Name string `json:"name"`

	// Value is an address. It is empty for a variable that takes the token.
	Value string `json:"value,omitempty"`

	// Token is set for a variable that takes the output of the command.
	Token bool `json:"token,omitempty"`
}

// printEnv prints the variables for programs `aigw setup` writes no file
// for. Nothing is written, and no token is asked for: the lines run
// `aigw token` when the shell reads them.
func printEnv(cmd *cobra.Command, cfg *config, chosen *flags, names []string) error { //nolint:golint-sl,nolintlint // RunE returns error.
	if len(names) > 0 || chosen.remove {
		return support.Usage("`aigw setup --env` prints lines for your shell and takes neither a program nor `--remove`.",
			"Run `aigw setup --env` alone, or with `--gateway`.")
	}

	store, storeErr := cfg.sessions()
	if storeErr != nil {
		return storeErr
	}

	client, clientErr := support.NeedGateway(chosen.gateway, cfg.application.Lookup, store)
	if clientErr != nil {
		return clientErr
	}

	program, programErr := support.Program()
	if programErr != nil {
		return programErr
	}

	address := strings.TrimSuffix(client.Address(), "/")
	result := environment{
		OpenAI: address + "/v1", Anthropic: address, TokenCommand: []string{program, "token"},
		Variables: []variable{
			{Name: "OPENAI_BASE_URL", Value: address + "/v1"},
			{Name: "OPENAI_API_KEY", Token: true},
			{Name: "ANTHROPIC_BASE_URL", Value: address},
			{Name: "ANTHROPIC_AUTH_TOKEN", Token: true},
		},
	}

	shell, _ := cfg.application.Lookup("SHELL")

	if emitErr := support.Emit(cmd, result, result.lines(filepath.Base(shell) == "fish")); emitErr != nil {
		return emitErr
	}

	return nil
}

// lines writes the variables for a shell: fish, or one that reads `export`.
// What isn't a line of code is a comment, so the output can be evaluated.
func (result environment) lines(fish bool) string {
	var text strings.Builder

	text.WriteString("# For a program that speaks the OpenAI or the Anthropic API and that `aigw setup`\n" +
		"# writes no file for. The token is the one of your sign-in and lasts as long as\n" +
		"# your identity provider says, often an hour, so set the variables where you\n" +
		"# start the program and not in your shell's profile. A program that can run a\n" +
		"# command for its key should run `" + strings.Join(result.TokenCommand, " ") + "`.\n")

	command := quote(result.TokenCommand[0]) + " token"

	for _, entry := range result.Variables {
		value := quote(entry.Value)

		switch {
		case entry.Token && fish:
			value = "(" + command + ")"
		case entry.Token:
			value = `"$(` + command + `)"`
		}

		if fish {
			fmt.Fprintf(&text, "set -gx %s %s\n", entry.Name, value)

			continue
		}

		fmt.Fprintf(&text, "export %s=%s\n", entry.Name, value)
	}

	return strings.TrimRight(text.String(), "\n")
}

// quote makes a value one word for a shell.
func quote(value string) string {
	if !strings.ContainsAny(value, " \t'\"\\$`&;()<>|*?~#!") {
		return value
	}

	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
