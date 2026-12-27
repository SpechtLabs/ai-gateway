package adminapi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.yaml.in/yaml/v4"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// maxWarnings keeps thousands of unknown names from filling the page.
	maxWarnings = 50

	// hidden replaces a secret someone wrote into the file.
	hidden = "(hidden)"
)

// ConfigView is the configuration as the API shows it.
type ConfigView struct {
	// YAML is the file without comments and secrets. See Redact.
	YAML string

	// People returns the names of single users and where they appear. See
	// NamedUsers. It is asked every time, because the limits file changes.
	People func() map[string]string

	// Groups are the groups the configuration names, each with the places
	// that name it. See NamedGroups.
	Groups map[string][]string

	// Rules returns the rules of the current policies that give the people
	// of a group something a person without groups doesn't get, each as
	// its kind and place, such as `access access/main.sigil:21`. Without
	// it, nothing is said about rules.
	Rules func(ctx context.Context, group string) []string

	// Tested returns the groups the current policies test a person for.
	// See policy.Set.Groups. Without it, no rule is warned about.
	Tested func() []string

	// KnownGroup reports whether an identity provider sent a group with
	// this name or ID. Without it, rules for groups nobody has aren't
	// looked for.
	KnownGroup func(group string) bool

	// OnlyNamed reports whether this is the display name of a group an
	// identity provider sent, and not the ID of one. Such a name gives no
	// role. Without it, nothing is said about names in the role lists.
	OnlyNamed func(group string) bool

	// Warnings are shown as they are.
	Warnings []string
}

// Redact prepares a configuration file for reading. References to secrets
// stay, because they say where a secret is. Anything else in their place is
// hidden, and so are the comments.
func Redact(file []byte) (string, humane.Error) {
	var document yaml.Node

	if parseErr := yaml.Unmarshal(file, &document); parseErr != nil {
		// The cause quotes the file, so it stays out.
		return "", humane.New("The configuration can't be read as YAML.", "Run `aigw config validate`.")
	}

	redact(&document, false)

	if len(document.Content) == 0 {
		return "", nil
	}

	written, writeErr := yaml.Marshal(&document)
	if writeErr != nil {
		return "", humane.Wrap(writeErr, "The configuration can't be written as YAML.", "This is a bug. Please report it.")
	}

	return string(written), nil
}

// redact walks the file. Everything below the key of a secret is secret.
func redact(node *yaml.Node, secret bool) {
	node.HeadComment, node.LineComment, node.FootComment = "", "", ""

	if node.Kind == yaml.ScalarNode && secret && node.Value != "" && !isReference(node.Value) {
		node.SetString(hidden)
	}

	for index, child := range node.Content {
		isValue := node.Kind == yaml.MappingNode && index%2 == 1
		redact(child, secret || (isValue && isSecret(node.Content[index-1].Value)))
	}
}

func isSecret(key string) bool {
	key = strings.ToLower(key)

	return strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "secret") || strings.HasSuffix(key, "password") || strings.HasSuffix(key, "token")
}

// isReference recognizes `env://NAME` and its siblings. A URL with a login
// in it is none.
func isReference(value string) bool {
	scheme, rest, found := strings.Cut(value, "://")

	return found && scheme != "" && !strings.HasPrefix(scheme, "http") && !strings.ContainsAny(rest, "@ ")
}

// NamedUsers returns the single users a configuration mentions, with the
// place: the ones of the limits file. A rule of the policies can name a
// user as well, which nothing can list.
func NamedUsers(limitsFile []string) map[string]string {
	named := map[string]string{}

	for _, name := range limitsFile {
		named[name] = "userLimits"
	}

	return named
}

func (handler *Handler) configuration(ctx context.Context, request call) (reply, humane.Error) {
	shown := v1alpha1.Config{YAML: handler.config.YAML, Warnings: append([]string{}, handler.config.Warnings...)}

	groupWarnings, groupErr := handler.groupWarnings(ctx, request.principal)
	if groupErr != nil {
		return nil, groupErr
	}

	shown.Warnings = append(shown.Warnings, groupWarnings...)

	if handler.config.People == nil {
		return shown, nil
	}

	named := handler.config.People()

	strangers, strangerErr := handler.store.Strangers(ctx, slices.Sorted(maps.Keys(named)))
	if strangerErr != nil {
		return nil, strangerErr
	}

	for _, name := range strangers[:min(len(strangers), maxWarnings)] {
		shown.Warnings = append(shown.Warnings, fmt.Sprintf("%s: %s never signed in. Check the name, or use the object ID.", named[name], name))
	}

	if more := len(strangers) - maxWarnings; more > 0 {
		shown.Warnings = append(shown.Warnings, fmt.Sprintf("%d more users never signed in.", more))
	}

	return shown, nil
}
