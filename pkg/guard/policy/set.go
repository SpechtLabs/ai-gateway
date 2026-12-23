package policy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

const (
	// requestDirectory and requestPolicy name the policy about requests.
	requestDirectory = "request"
	requestPolicy    = "gateway.request"

	// secretDirectory and secretPolicy name the policy about secrets.
	secretDirectory = "secrets"
	secretPolicy    = "gateway.secrets"

	// toolDirectory and toolPolicy name the policy about tools of MCP
	// servers.
	toolDirectory = "tool"
	toolPolicy    = "gateway.tool"

	// extension is that of policies. Everything else is ignored.
	extension = ".sigil"

	// maxSize bounds all policies together, unpacked.
	maxSize = 8 << 20

	// versionLength is in hexadecimal digits.
	versionLength = 12

	checkAdvice = "Run `aigw policy check` and `aigw policy test` before you publish policies."
)

// Set is a compiled set of policies. It never changes, so one can be
// evaluated next to another to compare them. The zero value has no policies
// and gives the defaults.
type Set struct {
	version  string
	requests *policy.Policy[RequestInput]
	secrets  *policy.Policy[SecretInput]
	tools    *policy.Policy[ToolInput]
}

// sources are the policies of each directory by path, before they are
// compiled.
type sources struct {
	requests map[string]string
	secrets  map[string]string
	tools    map[string]string
}

// Open compiles a directory or a zip file.
func Open(location string) (*Set, humane.Error) {
	info, statErr := os.Stat(location)
	if statErr != nil {
		return nil, humane.Wrap(statErr, fmt.Sprintf("The policies at %q can't be read.", location), "Check the setting `policies`.")
	}

	if info.IsDir() {
		return Compile(os.DirFS(location))
	}

	if info.Size() > maxSize {
		return nil, newSizeError()
	}

	packed, readErr := os.ReadFile(location) //nolint:gosec // The path comes from the configuration.
	if readErr != nil {
		return nil, humane.Wrap(readErr, fmt.Sprintf("The policies at %q can't be read.", location), "Check the permissions of the file.")
	}

	return Unpack(packed)
}

// Unpack compiles a zip file. Its directories `request`, `secrets` and `tool` are
// at the top.
func Unpack(packed []byte) (*Set, humane.Error) {
	archive, zipErr := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if zipErr != nil {
		return nil, humane.Wrap(zipErr, "The policies are not a valid zip file.", "Pack the directory with `zip -r policies.zip request secrets tool`.")
	}

	return Compile(archive)
}

// Compile compiles the policies of a file system. Everything has to compile,
// or nothing is returned.
func Compile(files fs.FS) (*Set, humane.Error) {
	found, readErr := readAll(files)
	if readErr != nil {
		return nil, readErr
	}

	set := &Set{version: versionOf(found.requests, found.secrets, found.tools)}

	if len(found.requests) > 0 {
		compiled, loadErr := GatewayRequest.Load(policy.MapFS(found.requests), requestPolicy)
		if loadErr != nil {
			return nil, humane.Wrap(loadErr, "The request policies don't compile.", checkAdvice)
		}

		set.requests = compiled
	}

	if len(found.secrets) > 0 {
		compiled, loadErr := SecretFinding.Load(policy.MapFS(found.secrets), secretPolicy)
		if loadErr != nil {
			return nil, humane.Wrap(loadErr, "The policies about secrets don't compile.", checkAdvice)
		}

		set.secrets = compiled
	}

	if len(found.tools) > 0 {
		compiled, loadErr := GatewayTool.Load(policy.MapFS(found.tools), toolPolicy)
		if loadErr != nil {
			return nil, humane.Wrap(loadErr, "The policies about tools don't compile.", checkAdvice)
		}

		set.tools = compiled
	}

	return set, nil
}

// readAll returns the policies of all directories by path.
func readAll(files fs.FS) (sources, humane.Error) {
	requests, requestErr := read(files, requestDirectory)
	if requestErr != nil {
		return sources{}, requestErr
	}

	secrets, secretErr := read(files, secretDirectory)
	if secretErr != nil {
		return sources{}, secretErr
	}

	tools, toolErr := read(files, toolDirectory)
	if toolErr != nil {
		return sources{}, toolErr
	}

	if len(requests) == 0 && len(secrets) == 0 && len(tools) == 0 {
		// Most likely the wrong directory, or a zip file with one directory
		// around everything. Without this check it would switch off all rules.
		return sources{}, humane.New("There are no policies.",
			"Put them into the directories `request`, `secrets` and `tool`, or remove the setting `policies`.")
	}

	return sources{requests: requests, secrets: secrets, tools: tools}, nil
}

// read returns the policies of one directory by path. A missing directory
// has none. They are read into memory first, so a change during the
// compilation can't mix two versions.
func read(files fs.FS, directory string) (map[string]string, humane.Error) {
	found := map[string]string{}
	size := int64(0)

	walkErr := fs.WalkDir(files, directory, func(name string, item fs.DirEntry, itemErr error) error {
		switch {
		case itemErr != nil && name == directory && errors.Is(itemErr, fs.ErrNotExist):
			return fs.SkipAll
		case itemErr != nil:
			return itemErr
		case name != directory && strings.HasPrefix(path.Base(name), "."):
			if item.IsDir() {
				return fs.SkipDir
			}

			return nil
		case item.IsDir() || path.Ext(name) != extension:
			return nil
		}

		content, readErr := readFile(files, name, maxSize-size)
		if readErr != nil {
			return readErr
		}

		size += int64(len(content))
		found[name] = string(content)

		return nil
	})
	if walkErr != nil {
		return nil, humane.Wrap(walkErr, fmt.Sprintf("The policies in %q can't be read.", directory), "Check the files and their permissions.")
	}

	return found, nil
}

// readFile reads at most the given number of bytes. The size in a zip file
// is only a claim.
func readFile(files fs.FS, name string, most int64) ([]byte, humane.Error) {
	file, openErr := files.Open(name)
	if openErr != nil {
		return nil, humane.Wrap(openErr, fmt.Sprintf("The policy %q can't be opened.", name), "Check its permissions.")
	}

	defer func() { _ = file.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(file, most+1))
	if readErr != nil {
		return nil, humane.Wrap(readErr, fmt.Sprintf("The policy %q can't be read.", name), "Check whether the file is damaged.")
	}

	if int64(len(content)) > most {
		return nil, newSizeError()
	}

	return content, nil
}

func newSizeError() humane.Error {
	return humane.New("The policies are too large.", fmt.Sprintf("Keep all of them together below %d MB.", maxSize>>20))
}

// versionOf returns a hash of all policies.
func versionOf(bundles ...map[string]string) string {
	sum := sha256.New()

	for _, bundle := range bundles {
		for _, name := range slices.Sorted(maps.Keys(bundle)) {
			// A hash never returns an error.
			_, _ = fmt.Fprintf(sum, "%q %q\n", name, bundle[name])
		}
	}

	return hex.EncodeToString(sum.Sum(nil))[:versionLength]
}

// Version identifies the content of the policies.
func (set *Set) Version() string {
	return set.version
}

// Request decides about a request. With an error the verdict is a deny, and
// the request has to be refused: a rule that can't be evaluated might have
// been the one that forbids it.
func (set *Set) Request(ctx context.Context, input RequestInput) (Verdict, humane.Error) {
	if set.requests == nil {
		return Verdict{Decision: DecisionAllow, Reason: "no_rule_matched"}, nil
	}

	result, evalErr := set.requests.Eval(ctx, input)

	return verdictOf(result, evalErr, DecisionDeny)
}

// Secret decides about one secret. With an error the verdict is a block.
func (set *Set) Secret(ctx context.Context, input SecretInput) (Verdict, humane.Error) {
	if set.secrets == nil {
		return Verdict{Decision: DecisionFlag, Reason: "secret_found"}, nil
	}

	result, evalErr := set.secrets.Eval(ctx, input)

	return verdictOf(result, evalErr, DecisionBlock)
}

// Tool decides about one tool of an MCP server, for a list or for a call.
// With an error the verdict is a deny: the tool has to stay hidden, and the
// call has to be refused.
func (set *Set) Tool(ctx context.Context, input ToolInput) (Verdict, humane.Error) {
	if set == nil || set.tools == nil {
		return Verdict{Decision: DecisionAllow, Reason: "no_rule_matched"}, nil
	}

	result, evalErr := set.tools.Eval(ctx, input)

	return verdictOf(result, evalErr, DecisionDeny)
}

// verdictOf translates a result of Sigil.
func verdictOf(result *policy.Result, evalErr error, refusal Decision) (Verdict, humane.Error) {
	if conflict, isConflict := errors.AsType[*policy.ConflictError](evalErr); isConflict && len(conflict.Candidates) > 0 {
		// Two rules agree on the decision and the reason, but have different
		// messages. That is no reason to refuse a request which both only
		// wanted to flag, so the first message counts.
		first := conflict.Candidates[0]
		message, _ := first.Payload["message"].(string)

		return newVerdict(first.Decision, first.Reason, message, first.Position), nil
	}

	if evalErr != nil {
		return Verdict{Decision: refusal, Reason: ReasonFailed, Message: "The gateway could not evaluate its policies. Try again later."},
			humane.Wrap(evalErr, "A policy could not be evaluated.", checkAdvice)
	}

	var position policy.Position
	if len(result.Outcome) > 0 {
		position = result.Outcome[0].Position
	}

	message, _ := result.Payload["message"].(string)

	return newVerdict(result.Decision, result.Reason, message, position), nil
}

func newVerdict(decision, reason, message string, position policy.Position) Verdict {
	verdict := Verdict{Decision: Decision(decision), Reason: reason, Message: message}

	if position.IsValid() {
		verdict.Rule = fmt.Sprintf("%s:%d", position.File, position.Line)
	}

	return verdict
}
