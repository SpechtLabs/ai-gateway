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
	"regexp"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

const (
	// root is the top of the tree of policies.
	root = "."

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
// and gives the defaults of every kind.
type Set struct {
	version      string
	requests     *policy.Policy[RequestInput]
	secrets      *policy.Policy[SecretInput]
	tools        *policy.Policy[ToolInput]
	access       *policy.Policy[AccessInput]
	models       *policy.Policy[ModelInput]
	translations *policy.Policy[TranslationInput]
	servers      *policy.Policy[ServerInput]
	budgets      *policy.Policy[BudgetInput]
	groups       []string
}

// groupTest is how a rule asks whether a person is in a group.
var groupTest = regexp.MustCompile(`"([^"\n]+)"\s+(?:not\s+)?in\s+user\.groups`)

// groupsIn returns the groups of people that the text of policies tests
// with `"name" in user.groups`, sorted. Comments don't count.
func groupsIn(found map[string]string) []string {
	var groups []string

	for _, source := range found {
		for line := range strings.SplitSeq(source, "\n") {
			code, _, _ := strings.Cut(line, "//")

			for _, match := range groupTest.FindAllStringSubmatch(code, -1) {
				groups = append(groups, match[1])
			}
		}
	}

	slices.Sort(groups)

	return slices.Compact(groups)
}

// Groups returns the groups of people the rules test with
// `"name" in user.groups`, sorted. They are read from the text of the
// policies, because rules can't be listed: a group that a rule finds any
// other way, such as in a list or by a pattern, is not among them.
func (set *Set) Groups() []string {
	if set == nil {
		return nil
	}

	return slices.Clone(set.groups)
}

// Open compiles a directory or a zip file.
func Open(location string) (*Set, humane.Error) {
	files, openErr := open(location)
	if openErr != nil {
		return nil, openErr
	}

	return Compile(files)
}

// open returns the files of a directory or a zip file.
func open(location string) (fs.FS, humane.Error) {
	info, statErr := os.Stat(location)
	if statErr != nil {
		return nil, humane.Wrap(statErr, fmt.Sprintf("The policies at %q can't be read.", location), "Check the setting `policies`.")
	}

	if info.IsDir() {
		return os.DirFS(location), nil
	}

	if info.Size() > maxSize {
		return nil, newSizeError()
	}

	packed, readErr := os.ReadFile(location) //nolint:gosec // The path comes from the configuration.
	if readErr != nil {
		return nil, humane.Wrap(readErr, fmt.Sprintf("The policies at %q can't be read.", location), "Check the permissions of the file.")
	}

	return unzip(packed)
}

// Unpack compiles a zip file with the tree of policies.
func Unpack(packed []byte) (*Set, humane.Error) {
	archive, zipErr := unzip(packed)
	if zipErr != nil {
		return nil, zipErr
	}

	return Compile(archive)
}

func unzip(packed []byte) (fs.FS, humane.Error) {
	archive, zipErr := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if zipErr != nil {
		return nil, humane.Wrap(zipErr, "The policies are not a valid zip file.", "Pack the directory with `aigw policy pack <directory> --out policies.zip`, or with `zip -r policies.zip .` inside it.")
	}

	return archive, nil
}

// Compile compiles the policies of a file system. The tree holds policies of
// every kind in any layout: each file says in its header which kind it is
// for, and every policy of a kind that no other policy invokes takes part.
// Everything has to compile, or nothing is returned.
func Compile(files fs.FS) (*Set, humane.Error) {
	set, failed, compileErr := compile(files)
	if compileErr != nil {
		return nil, compileErr
	}

	if len(failed) > 0 {
		return nil, failed[0].problem
	}

	return set, nil
}

// failure is a kind whose policies don't compile.
type failure struct {
	kind    string
	problem humane.Error
}

// bundleOf reads the policies of a file system and checks that each is
// written for a kind the gateway has.
func bundleOf(files fs.FS) (map[string]string, *policy.Bundle, humane.Error) {
	found, readErr := read(files)
	if readErr != nil {
		return nil, nil, readErr
	}

	if len(found) == 0 {
		// Most likely the wrong directory. Without this check it would
		// switch off all rules.
		return nil, nil, humane.New("There are no policies.", "Point the setting `policies` at the directory with the `.sigil` files, or remove it.")
	}

	bundle, bundleErr := policy.ReadBundle(policy.MapFS(found))
	if bundleErr != nil {
		return nil, nil, humane.Wrap(bundleErr, "The policies can't be read.", checkAdvice)
	}

	if kindErr := bundle.CheckKinds(KindNames()...); kindErr != nil {
		return nil, nil, humane.Wrap(kindErr, "A policy is written for a kind that the gateway doesn't have.",
			"Use one of the kinds "+strings.Join(KindNames(), ", ")+" in the header.")
	}

	return found, bundle, nil
}

// compile compiles each kind on its own. A kind that doesn't compile is
// left out of the set and returned with its problem. The error is for what
// breaks every kind: files that can't be read, no policies at all, or a
// header that names a kind the gateway doesn't have.
func compile(files fs.FS) (*Set, []failure, humane.Error) {
	found, bundle, readErr := bundleOf(files)
	if readErr != nil {
		return nil, nil, readErr
	}

	set := &Set{version: versionOf(found), groups: groupsIn(found)}
	present := bundle.Kinds()

	var failed []failure

	load := func(name, problem string, loader func() error) {
		if !slices.Contains(present, name) {
			return
		}

		if loadErr := loader(); loadErr != nil {
			failed = append(failed, failure{kind: name, problem: humane.Wrap(loadErr, problem, checkAdvice)})
		}
	}

	load(GatewayRequest.Name(), "The request policies don't compile.", func() (loadErr error) {
		set.requests, loadErr = GatewayRequest.LoadRoots(bundle)

		return loadErr
	})
	load(SecretFinding.Name(), "The policies about secrets don't compile.", func() (loadErr error) {
		set.secrets, loadErr = SecretFinding.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayTool.Name(), "The policies about tools don't compile.", func() (loadErr error) {
		set.tools, loadErr = GatewayTool.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayAccess.Name(), "The policies about access don't compile.", func() (loadErr error) {
		set.access, loadErr = GatewayAccess.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayModel.Name(), "The policies about models don't compile.", func() (loadErr error) {
		set.models, loadErr = GatewayModel.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayTranslation.Name(), "The policies about translation don't compile.", func() (loadErr error) {
		set.translations, loadErr = GatewayTranslation.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayServerRoute.Name(), "The policies about routes to MCP servers don't compile.", func() (loadErr error) {
		set.servers, loadErr = GatewayServerRoute.LoadRoots(bundle)

		return loadErr
	})
	load(GatewayBudget.Name(), "The policies about budgets don't compile.", func() (loadErr error) {
		set.budgets, loadErr = GatewayBudget.LoadRoots(bundle)

		return loadErr
	})

	return set, failed, nil
}

// KindNames returns the names of the gateway's kinds, as headers write them.
func KindNames() []string {
	return []string{
		GatewayRequest.Name(), SecretFinding.Name(), GatewayTool.Name(), GatewayAccess.Name(),
		GatewayModel.Name(), GatewayTranslation.Name(), GatewayServerRoute.Name(), GatewayBudget.Name(),
	}
}

// Kinds returns the names of the kinds the set has policies for, sorted.
func (set *Set) Kinds() []string {
	if set == nil {
		return nil
	}

	loaded := map[string]bool{
		GatewayRequest.Name(): set.requests != nil, SecretFinding.Name(): set.secrets != nil, GatewayTool.Name(): set.tools != nil,
		GatewayAccess.Name(): set.access != nil, GatewayModel.Name(): set.models != nil, GatewayTranslation.Name(): set.translations != nil,
		GatewayServerRoute.Name(): set.servers != nil, GatewayBudget.Name(): set.budgets != nil,
	}

	var names []string

	for _, name := range slices.Sorted(maps.Keys(loaded)) {
		if loaded[name] {
			names = append(names, name)
		}
	}

	return names
}

// keep fills the kinds that failed with the policies of an earlier set, so
// that a mistake in one kind doesn't stop the others. It reports false when
// the earlier set has no policies of a failed kind: then nothing would be
// left of the kind but its default, which may allow what the broken policy
// forbids.
func (set *Set) keep(earlier *Set, failed []failure) bool {
	for _, broken := range failed {
		switch broken.kind {
		case GatewayRequest.Name():
			set.requests = earlier.requests
		case SecretFinding.Name():
			set.secrets = earlier.secrets
		case GatewayTool.Name():
			set.tools = earlier.tools
		case GatewayAccess.Name():
			set.access = earlier.access
		case GatewayModel.Name():
			set.models = earlier.models
		case GatewayTranslation.Name():
			set.translations = earlier.translations
		case GatewayServerRoute.Name():
			set.servers = earlier.servers
		case GatewayBudget.Name():
			set.budgets = earlier.budgets
		}

		if !slices.Contains(set.Kinds(), broken.kind) {
			return false
		}
	}

	return true
}

// read returns the policies of the tree by path. They are read into memory
// first, so a change during the compilation can't mix two versions.
func read(files fs.FS) (map[string]string, humane.Error) {
	found := map[string]string{}
	size := int64(0)

	walkErr := fs.WalkDir(files, root, func(name string, item fs.DirEntry, itemErr error) error {
		switch {
		case itemErr != nil:
			return itemErr
		case name != root && strings.HasPrefix(path.Base(name), "."):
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
		return nil, humane.Wrap(walkErr, "The policies can't be read.", "Check the files and their permissions.")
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
func versionOf(found map[string]string) string {
	sum := sha256.New()

	for _, name := range slices.Sorted(maps.Keys(found)) {
		// A hash never returns an error.
		_, _ = fmt.Fprintf(sum, "%q %q\n", name, found[name])
	}

	return hex.EncodeToString(sum.Sum(nil))[:versionLength]
}

// Version identifies the content of the policies.
func (set *Set) Version() string {
	if set == nil {
		return ""
	}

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
	return Verdict{Decision: Decision(decision), Reason: reason, Message: message, Rule: ruleOf(position)}
}

// ruleOf names the place of a rule as `file:line`, or nothing.
func ruleOf(position policy.Position) string {
	if !position.IsValid() {
		return ""
	}

	return fmt.Sprintf("%s:%d", position.File, position.Line)
}
