// Package file loads the configuration from YAML.
//
// `${NAME}` in the file is replaced by an environment variable, and
// `${NAME:-fallback}` gives it a default. Use it for values that differ per
// environment. Secrets don't go through it: they are references, such as
// `env://ANTHROPIC_API_KEY`, so that a printed configuration never holds one.
package file

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
)

// delimiter separates nested keys. Viper's default is a dot, which would
// split model names such as `gpt-6.1-sol`.
const delimiter = "::"

// variable matches ${NAME} and ${NAME:-fallback}.
var variable = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)(:-([^}]*))?\}`)

// Lookup returns the value of an environment variable.
type Lookup func(name string) (string, bool)

// Load reads, completes and validates the configuration at path, together
// with the lock file next to it.
func Load(path string, lookup Lookup) (*config.Config, humane.Error) {
	content, readErr := os.ReadFile(path) //nolint:gosec // The operator chooses the file.
	if errors.Is(readErr, fs.ErrNotExist) {
		return nil, Missing(path)
	}

	if readErr != nil {
		return nil, humane.Wrap(readErr, fmt.Sprintf("The configuration %q can't be read.", path),
			"Pass the right file with `--config`.")
	}

	locked, lockErr := lock.Read(lock.Path(path))
	if lockErr != nil {
		return nil, lockErr
	}

	loaded, parseErr := Parse(path, content, lookup)
	if parseErr != nil {
		return nil, parseErr
	}

	return Complete(loaded, locked)
}

// Missing is the error for a configuration file that isn't there. It is one
// sentence with one advice: the cause would only say it again.
func Missing(path string) humane.Error {
	return humane.New(fmt.Sprintf("There is no configuration file %q.", path), "Pass the file with `--config`, or name it in AIGW_CONFIG.")
}

// Complete fills in what the lock file knows and validates the result.
func Complete(loaded *config.Config, locked *lock.File) (*config.Config, humane.Error) {
	locked.Apply(loaded)

	if validateErr := loaded.Validate(); validateErr != nil {
		return nil, validateErr
	}

	return loaded, nil
}

// Parse reads a configuration without its lock file and without validating
// it. Settings outside of lists can be overridden with AIGW_ variables, for
// example AIGW_STATE_REDIS_ADDRESS.
func Parse(path string, content []byte, lookup Lookup) (*config.Config, humane.Error) {
	expanded, expandErr := expand(string(content), lookup)
	if expandErr != nil {
		return nil, expandErr
	}

	reader := newReader()
	if parseErr := reader.ReadConfig(strings.NewReader(expanded)); parseErr != nil {
		return nil, humane.Wrap(parseErr, fmt.Sprintf("The configuration %q is not valid YAML.", path),
			"Fix the line named in the cause.")
	}

	loaded := &config.Config{}
	if decodeErr := reader.UnmarshalExact(loaded, viper.DecodeHook(decodeHook())); decodeErr != nil {
		if strays := unknownKeys(expanded); len(strays) > 0 {
			return nil, unknownKey(path, strays)
		}

		return nil, humane.Wrap(decodeErr, fmt.Sprintf("The configuration %q has keys or values the gateway doesn't understand.", path),
			"Check the spelling of the keys named in the cause.",
			"Every key has to have an effect, so unknown ones are an error.")
	}

	if metadataErr := restoreMetadata(expanded, loaded); metadataErr != nil {
		return nil, metadataErr
	}

	return loaded, nil
}

func decodeHook() mapstructure.DecodeHookFunc {
	return mapstructure.ComposeDecodeHookFunc(config.DecodeValue, mapstructure.StringToTimeDurationHookFunc())
}

// restoreMetadata reads the metadata of the models and the aliases once
// more. Viper writes every key in lower case, but these keys belong to
// other tools.
func restoreMetadata(content string, loaded *config.Config) humane.Error {
	type described struct {
		Metadata map[string]any `yaml:"metadata"` //nolint:golint-sl,nolintlint // Keys of other tools, which the gateway only passes on.
	}

	var original struct {
		Models  []described          `yaml:"models"`
		Aliases map[string]yaml.Node `yaml:"aliases"`
	}

	if parseErr := yaml.Unmarshal([]byte(content), &original); parseErr != nil {
		return humane.Wrap(parseErr, "The `metadata` of the models can't be read.", "Fix the line named in the cause.")
	}

	for index := range min(len(loaded.Models), len(original.Models)) {
		loaded.Models[index].Metadata = original.Models[index].Metadata
	}

	for name, node := range original.Aliases {
		alias, known := loaded.Aliases[strings.ToLower(name)]

		// An alias that is only a name has no metadata.
		var written described
		if !known || node.Kind != yaml.MappingNode || node.Decode(&written) != nil {
			continue
		}

		alias.Metadata = written.Metadata
		loaded.Aliases[strings.ToLower(name)] = alias
	}

	return nil
}

// newReader returns a viper with the defaults and the environment.
func newReader() *viper.Viper {
	reader := viper.NewWithOptions(
		viper.KeyDelimiter(delimiter),
		viper.EnvKeyReplacer(strings.NewReplacer(delimiter, "_")),
	)
	reader.SetConfigType("yaml")
	reader.SetEnvPrefix("AIGW")
	reader.AutomaticEnv()

	for key, value := range Defaults() {
		reader.SetDefault(strings.ReplaceAll(key, ".", delimiter), value)
	}

	return reader
}

// Defaults returns the value of every key that has one when the file leaves
// it out. A key is the path from the top of the file, with dots between the
// names: `server.listen`.
func Defaults() map[string]any {
	return map[string]any{
		"development":                    false,
		"server.listen":                  ":8080",
		"server.maxBodyMiB":              64,
		"server.maxBufferedMiB":          1024,
		"server.maxConcurrentPerUser":    20,
		"server.drainDelay":              5 * time.Second,
		"server.drainTimeout":            10 * time.Minute,
		"worker.listen":                  ":8081",
		"worker.reapInterval":            2 * time.Second,
		"worker.proofInterval":           time.Minute,
		"admin.listen":                   ":8082",
		"admin.publicURL":                "",
		"server.publicURL":               "",
		"store.postgres.address":         "",
		"store.postgres.database":        "aigw",
		"store.postgres.username":        "",
		"store.postgres.password":        "",
		"store.postgres.tls":             "verify-full",
		"store.postgres.owner":           "",
		"store.keepEvents":               400 * 24 * time.Hour,
		"store.keepRefusals":             30 * 24 * time.Hour,
		"store.content":                  config.ContentNone,
		"store.keepContent":              72 * time.Hour,
		"store.maxContentBytes":          256 << 10,
		"failover.retries.rateLimit":     1,
		"failover.retries.serverError":   1,
		"failover.openAfter.rateLimit":   5,
		"failover.openAfter.serverError": 3,
		"failover.openAfter.timeout":     2,
		"failover.openAfter.auth":        1,
		"failover.openFor":               2 * time.Minute,
		"secrets.mode":                   config.SecretsFlag,
		"telemetry.content":              config.ContentNone,
		"webSearch.pricePerThousand":     7.0,
		"webSearch.maxUses":              8,
		"webSearch.retention":            config.RetentionAny,
		"state.redis.address":            "",
		"state.redis.username":           "",
		"state.redis.password":           "",
		"state.redis.tls":                false,
	}
}

// expand replaces the variables outside of comments.
func expand(content string, lookup Lookup) (string, humane.Error) {
	var missing []string

	lines := strings.Split(content, "\n")
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}

		lines[index] = variable.ReplaceAllStringFunc(line, func(found string) string {
			parts := variable.FindStringSubmatch(found)

			if value, set := lookup(parts[1]); set && value != "" {
				return value
			}

			if parts[2] == "" {
				missing = append(missing, parts[1])
			}

			return parts[3]
		})
	}

	if len(missing) > 0 {
		return "", humane.New(fmt.Sprintf("The configuration uses variables that are not set: %s.", strings.Join(missing, ", ")),
			"Set them, or give them a default with `${NAME:-default}`.")
	}

	return strings.Join(lines, "\n"), nil
}
