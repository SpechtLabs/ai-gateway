// Package status implements `aigw status`, which says whether a person is
// signed in, whether their gateway answers, and whether their coding agents
// are connected to it.
package status

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// connection says how a program stands to the gateway.
type connection string

// The states of a program.
const (
	// connected means the program's file is as `aigw setup` writes it.
	connected connection = "connected"

	// outdated means `aigw setup` wrote the file and would change it now.
	outdated connection = "outdated"

	// unconnected means the program is there and its file lacks the gateway.
	unconnected connection = "unconnected"

	// absent means the program isn't on the machine.
	absent connection = "absent"
)

// report is the machine-readable result.
type report struct {
	// SignedIn is set when the session yields a token.
	SignedIn bool `json:"signedIn"`

	// User is who the session belongs to.
	User string `json:"user,omitempty"`

	// SessionFile is the file that keeps the session, on a machine without
	// a keychain.
	SessionFile string `json:"sessionFile,omitempty"`

	// Gateway is the gateway of the session.
	Gateway gatewayReport `json:"gateway"`

	// Clients are the programs `aigw setup` knows.
	Clients []clientReport `json:"clients"`

	// Problems are the steps that are left, one sentence each. The command
	// fails while there is one.
	Problems []string `json:"problems"`

	// Notes are worth knowing and keep nothing from working.
	Notes []string `json:"notes"`

	signIn string
}

// gatewayReport is what is known about the gateway.
type gatewayReport struct {
	// Address is empty when no gateway is known.
	Address string `json:"address,omitempty"`

	// Reachable is set when the gateway answered.
	Reachable bool `json:"reachable"`

	// Models is how many models the person may use.
	Models int `json:"models"`

	problem string
}

// clientReport is the state of one program.
type clientReport struct {
	// Client is the name for `aigw setup`.
	Client string `json:"client"`

	// Title is the program's name in sentences.
	Title string `json:"title"`

	// Path is the program's file.
	Path string `json:"path"`

	// State is connected, outdated, unconnected or absent.
	State connection `json:"state"`

	// Findings are what the program's own checks noticed beside its file,
	// each a problem or a note.
	Findings []setup.Finding `json:"findings,omitempty"`
}

// NewCommand returns the `aigw status` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	named := ""

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Check the sign-in, the gateway and your coding agents",
		Long: "Show whether you are signed in, whether your gateway answers, and which of\n" +
			"your coding agents are connected to it:\n" + setup.Listed() + ".\n\n" +
			"Each line that isn't as it should be comes with the command that fixes it.\n" +
			"The command fails while a step is left, so a script can test it. A note\n" +
			"doesn't make it fail: a program that needs its model named, one that is on\n" +
			"this machine and not connected while another is, or a file that an aigw\n" +
			"from before the setup header wrote.\n\n" +
			"A program is connected when its file is what `aigw setup` would write now.\n" +
			"The version of aigw in the file doesn't count: a file that an older aigw\n" +
			"wrote and that differs in nothing else is connected.",
		Example: "  aigw status\n  aigw status --output json\n  aigw status || aigw login",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd, cfg, named)
		},
	}

	cmd.Flags().StringVar(&named, "gateway", "", "address of the gateway, if not the one you signed in for ("+support.EnvGateway+")")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, named string) error {
	store, storeErr := cfg.sessions()
	if storeErr != nil {
		return storeErr
	}

	machine, machineErr := support.Machine(cfg.application.Lookup)
	if machineErr != nil {
		return machineErr
	}

	found := &report{Problems: []string{}, Notes: []string{}}

	token, freshErr := store.Fresh(cmd.Context())
	if freshErr != nil {
		found.signIn = lower(strings.TrimSuffix(freshErr.Error(), "."))
		found.Problems = append(found.Problems, "Sign in: `aigw login https://ai.example.com`, with the address of your gateway.")
	} else {
		found.SignedIn, found.User = true, support.Identify(token).Name
		found.SessionFile, _ = store.File()
	}

	client, clientErr := support.Gateway(named, cfg.application.Lookup, store)
	if clientErr != nil {
		return clientErr
	}

	plan := found.ask(cmd.Context(), client, token, cfg.application.Build().Version)

	for _, program := range setup.Clients() {
		found.Clients = append(found.Clients, found.look(cmd.Context(), machine, program, plan))
	}

	if plan != nil {
		found.invite()
	}

	if emitErr := support.Emit(cmd, found, found.describe()); emitErr != nil {
		return emitErr
	}

	if len(found.Problems) > 0 {
		return humane.New("aigw isn't ready to use yet.", found.Problems...)
	}

	return nil
}

// ask finds out whether the gateway answers and what `aigw setup` would
// write for it. Without a plan the programs can't be compared.
func (found *report) ask(ctx context.Context, client *gateway.Client, token, version string) *setup.Plan {
	if client == nil {
		found.Gateway.problem = "not known"

		if found.SignedIn {
			found.Problems = append(found.Problems, "Tell aigw your gateway: `aigw login https://ai.example.com`, or pass `--gateway`.")
		}

		return nil
	}

	found.Gateway.Address = client.Address()

	if token == "" {
		if _, discoverErr := client.Discover(ctx); discoverErr != nil {
			found.Gateway.problem = "doesn't answer"
			found.Problems = append(found.Problems, discoverErr.Error()+" "+strings.Join(discoverErr.Advice(), " "))

			return nil
		}

		found.Gateway.Reachable = true

		return nil
	}

	plan, planErr := support.Plan(ctx, client, token, version)
	if planErr != nil {
		found.Gateway.problem = "doesn't answer"
		found.Problems = append(found.Problems, planErr.Error()+" "+strings.Join(planErr.Advice(), " "))

		return nil
	}

	found.Gateway.Reachable, found.Gateway.Models = true, len(plan.Models)

	// Without the list, the entries for MCP servers count as up to date.
	if servers, serversErr := support.Servers(ctx, client, token); serversErr == nil {
		plan.Servers, plan.ServersKnown = servers, true
	}

	return &plan
}

// look compares the file of one program with what `aigw setup` would write.
func (found *report) look(ctx context.Context, machine setup.Machine, program setup.Client, plan *setup.Plan) clientReport {
	state := clientReport{Client: program.Name(), Title: program.Title(), Path: program.Path(machine.Home, machine.Lookup), State: unconnected}

	switch {
	case !machine.Installed(program):
		state.State = absent

		return state
	case plan == nil && machine.Known(program):
		// Without the gateway's answer, the Record is all there is to go by.
		state.State = connected

		return state
	case plan == nil:
		return state
	}

	result, updateErr := update(ctx, machine, program, *plan)

	switch {
	case updateErr != nil:
		found.Problems = append(found.Problems, updateErr.Error()+" "+strings.Join(updateErr.Advice(), " "))
	case !result.Changed:
		state.State, state.Findings = connected, result.Findings
		found.sort(result.Findings)
	case result.Unversioned && machine.Known(program):
		state.State, state.Findings = connected, unversioned(program, result.Findings)
		found.sort(state.Findings)
	case machine.Known(program):
		state.State = outdated
		found.Problems = append(found.Problems, fmt.Sprintf("Bring %s up to date: `aigw setup %s`. `aigw setup --dry-run` shows what changes.", program.Title(), program.Name()))
	}

	return state
}

// update says what `aigw setup` would do to the files of one program. A
// program with a file of its own for its MCP servers is behind when either
// file is.
func update(ctx context.Context, machine setup.Machine, program setup.Client, plan setup.Plan) (setup.Result, humane.Error) {
	files := setup.Files(program)

	result, updateErr := machine.Update(ctx, files[0], plan, true)
	if updateErr != nil {
		return result, updateErr
	}

	for _, file := range files[1:] {
		other, otherErr := machine.Update(ctx, file, plan, true)
		if otherErr != nil {
			return result, otherErr
		}

		result.Changed = result.Changed || other.Changed
		result.Unversioned = result.Unversioned && !other.Changed
	}

	return result, nil
}

// unversioned adds the note for a file that lacks nothing but the setup
// header. The program works as it is; only an admin who asks for a version
// of the setup would refuse it.
func unversioned(program setup.Client, findings []setup.Finding) []setup.Finding {
	return append(slices.Clone(findings), setup.Finding{Severity: setup.Note, Text: fmt.Sprintf(
		"%s was set up by an aigw that didn't yet write its version into the file. `aigw setup %s` adds it, which matters once your admin asks for a version.", program.Title(), program.Name())})
}

// invite names the programs that are on the machine and not connected.
// While none is connected that is the step that is left. Next to one that
// is, it is a choice: not everyone wants the gateway in their editor.
func (found *report) invite() {
	chosen := slices.ContainsFunc(found.Clients, func(program clientReport) bool { return program.State == connected || program.State == outdated })

	for _, program := range found.Clients {
		switch {
		case program.State != unconnected:
		case chosen:
			found.Notes = append(found.Notes, fmt.Sprintf("%s is on this machine and not connected. `aigw setup %s` connects it.", program.Title, program.Client))
		default:
			found.Problems = append(found.Problems, fmt.Sprintf("Connect %s: `aigw setup %s`.", program.Title, program.Client))
		}
	}
}

// sort files what a program noticed under problems or notes.
func (found *report) sort(findings []setup.Finding) {
	for _, finding := range findings {
		if finding.Severity == setup.Problem {
			found.Problems = append(found.Problems, finding.Text)

			continue
		}

		found.Notes = append(found.Notes, finding.Text)
	}
}

// describe writes the report for a person.
func (found *report) describe() string {
	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)

	signIn := found.signIn
	if found.SignedIn {
		signIn = "signed in"
		if found.User != "" {
			signIn += " as " + found.User
		}
	}

	if found.SessionFile != "" {
		signIn += ", kept in " + found.SessionFile + " for lack of a keychain"
	}

	_, _ = fmt.Fprintf(table, "Sign-in\t%s\n", signIn)
	_, _ = fmt.Fprintf(table, "Gateway\t%s\n", found.Gateway.describe(found.SignedIn))

	for _, program := range found.Clients {
		_, _ = fmt.Fprintf(table, "%s\t%s\n", program.Title, program.describe())
	}

	_ = table.Flush()

	for _, note := range found.Notes {
		text.WriteString("Note: " + note + "\n")
	}

	return strings.TrimRight(text.String(), "\n")
}

// lower starts a sentence small, for the middle of a line.
func lower(text string) string {
	if text == "" {
		return text
	}

	return strings.ToLower(text[:1]) + text[1:]
}

func (asked gatewayReport) describe(signedIn bool) string {
	switch {
	case asked.Address == "":
		return asked.problem
	case asked.problem != "":
		return asked.Address + " " + asked.problem
	case signedIn:
		return fmt.Sprintf("%s answers, with %d models for you", asked.Address, asked.Models)
	default:
		return asked.Address + " answers"
	}
}

func (program clientReport) describe() string {
	switch program.State {
	case connected:
		if slices.ContainsFunc(program.Findings, func(finding setup.Finding) bool { return finding.Severity == setup.Problem }) {
			return "connected, but something is in the way (see below): " + program.Path
		}

		return "connected: " + program.Path
	case outdated:
		return "connected, but not up to date: " + program.Path
	case absent:
		return "not on this machine"
	default:
		return "not connected"
	}
}
