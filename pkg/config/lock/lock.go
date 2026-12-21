// Package lock keeps what `aigw config resolve` found out from providers:
// the exact model strings, prices, sizes and quotas. The file is reviewed
// and deployed with the configuration, so the running gateway never
// discovers anything by itself.
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.yaml.in/yaml/v3"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

const header = "# Written by `aigw config resolve`. Don't edit: put overrides into the configuration.\n"

// separator starts the lock file inside of a bundle. The header belongs to
// it, so that a `---` of the configuration's own is no separator.
const separator = "\n---\n" + header

// Bundle joins a configuration and its lock file into one file, as two YAML
// documents. A bucket object has one generation, so what was reviewed
// together can't come apart when it is deployed.
func Bundle(configuration, locked []byte) []byte {
	if len(locked) == 0 {
		return configuration
	}

	bundle := append([]byte{}, bytes.TrimRight(configuration, "\n")...)
	bundle = append(bundle, "\n---\n"...)

	return append(bundle, locked...)
}

// Split takes a bundle apart. A file that is no bundle comes back as it is,
// without a lock file.
func Split(content []byte) (configuration, locked []byte) {
	at := bytes.LastIndex(content, []byte(separator))
	if at < 0 {
		return content, nil
	}

	return content[:at+1], content[at+len("\n---\n"):]
}

// File is the content of a lock file.
type File struct {
	// Upstreams holds the models of every upstream by name.
	Upstreams map[string][]Model `yaml:"upstreams"`
}

// Model is a model at an upstream, as the provider describes it.
type Model struct {
	// Model is the name clients use.
	Model string `yaml:"model"`

	// ID is the string the provider receives.
	ID string `yaml:"id"`

	// Endpoint is `runtime` or `mantle` on Bedrock.
	Endpoint string `yaml:"endpoint,omitempty"`

	// Formats are the API formats the model has here.
	Formats []string `yaml:"formats,omitempty"`

	// Price holds the provider's public rates.
	Price config.Price `yaml:"price,omitempty"`

	// Limits are the sizes the model can handle.
	Limits config.Limits `yaml:"limits,omitempty"`

	// Capabilities are features the model has here.
	Capabilities config.Capabilities `yaml:"capabilities,omitempty"`

	// Quota is the size of the pool and the weight of output.
	Quota config.ModelQuota `yaml:"quota,omitempty"`

	// Retires is the date the provider announced, such as `2027-06-30`.
	Retires string `yaml:"retires,omitempty"`

	// Sources says where each value came from.
	Sources map[string]string `yaml:"sources,omitempty"`
}

// Path returns the lock file that belongs to a configuration:
// `aigw.lock.yaml` next to `aigw.yaml`.
func Path(configPath string) string {
	return strings.TrimSuffix(strings.TrimSuffix(configPath, ".yaml"), ".yml") + ".lock.yaml"
}

// Read returns the lock file at path. A missing one is empty.
func Read(path string) (*File, humane.Error) {
	content, readErr := os.ReadFile(path) //nolint:gosec // The operator chooses the file.
	if errors.Is(readErr, fs.ErrNotExist) {
		return &File{}, nil
	}

	if readErr != nil {
		return nil, humane.Wrap(readErr, fmt.Sprintf("The lock file %q can't be read.", path), "Check its permissions.")
	}

	return Parse(content)
}

// Parse decodes a lock file.
func Parse(content []byte) (*File, humane.Error) {
	file := &File{}

	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)

	if decodeErr := decoder.Decode(file); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The lock file is damaged.", "Write it again with `aigw config resolve`.")
	}

	return file, nil
}

// Encode returns the lock file as YAML. The same content always gives the
// same bytes, so reviews show only real changes.
func (file *File) Encode() ([]byte, humane.Error) {
	var buffer bytes.Buffer

	buffer.WriteString(header)

	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)

	if encodeErr := encoder.Encode(file); encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The lock file could not be encoded.", "Report this as a bug.")
	}

	return buffer.Bytes(), nil
}

// Apply completes the configuration. What the configuration sets itself
// wins. The discount applies to the provider's rates only, because a rate in
// the configuration already is the negotiated one.
func (file *File) Apply(settings *config.Config) {
	offered := map[string]bool{}
	for _, model := range settings.Models {
		offered[model.Name] = true
	}

	for name, upstream := range settings.Upstreams {
		for _, locked := range file.Upstreams[name] {
			if !offered[locked.Model] {
				continue
			}

			upstream.Models = merge(upstream.Models, locked, upstream.Discount)
		}

		settings.Upstreams[name] = upstream
	}
}

// Identify fills in only the model strings, so that prices can be looked up
// again for the same models.
func (file *File) Identify(settings *config.Config) {
	for name, upstream := range settings.Upstreams {
		for _, locked := range file.Upstreams[name] {
			index := slices.IndexFunc(upstream.Models, func(entry config.UpstreamModel) bool { return entry.Model == locked.Model })
			if index < 0 {
				upstream.Models = append(upstream.Models, config.UpstreamModel{Model: locked.Model, ID: locked.ID, Endpoint: locked.Endpoint})
			} else if upstream.Models[index].ID == "" {
				upstream.Models[index].ID, upstream.Models[index].Endpoint = locked.ID, locked.Endpoint
			}
		}

		settings.Upstreams[name] = upstream
	}
}

// SetPrice replaces the price of a model. Rates the new one lacks stay.
func (file *File) SetPrice(upstream, model string, price config.Price) {
	for index := range file.Upstreams[upstream] {
		if entry := &file.Upstreams[upstream][index]; entry.Model == model {
			fillPrice(&price, entry.Price, 0)
			entry.Price = price
		}
	}
}

func merge(entries []config.UpstreamModel, locked Model, discount config.Percent) []config.UpstreamModel {
	merged := make([]config.UpstreamModel, 0, len(entries)+1)
	found := false

	for _, entry := range entries {
		if entry.Model == locked.Model {
			found = true

			fill(&entry, locked, discount)
		}

		merged = append(merged, entry)
	}

	if !found {
		entry := config.UpstreamModel{Model: locked.Model}
		fill(&entry, locked, discount)
		merged = append(merged, entry)
	}

	return merged
}

func fill(entry *config.UpstreamModel, locked Model, discount config.Percent) {
	// A string from the configuration can belong to another profile than
	// the one that was looked up, so its details don't apply.
	if entry.ID != "" && entry.ID != locked.ID {
		return
	}

	entry.ID, entry.Retires = locked.ID, locked.Retires

	if entry.Endpoint == "" {
		entry.Endpoint = locked.Endpoint
	}

	if len(entry.Formats) == 0 {
		entry.Formats = locked.Formats
	}

	for _, ability := range []struct{ configured, locked **bool }{
		{&entry.Capabilities.WebSearch, &locked.Capabilities.WebSearch},
		{&entry.Capabilities.Vision, &locked.Capabilities.Vision},
		{&entry.Capabilities.PDF, &locked.Capabilities.PDF},
		{&entry.Capabilities.Tools, &locked.Capabilities.Tools},
		{&entry.Capabilities.Reasoning, &locked.Capabilities.Reasoning},
	} {
		if *ability.configured == nil {
			*ability.configured = *ability.locked
		}
	}

	setNumber(&entry.Limits.ContextWindow, locked.Limits.ContextWindow)
	setNumber(&entry.Limits.MaxOutput, locked.Limits.MaxOutput)
	setNumber(&entry.Quota.TokensPerMinute, locked.Quota.TokensPerMinute)
	setNumber(&entry.Quota.OutputWeight, locked.Quota.OutputWeight)

	if !entry.Price.Free {
		fillPrice(&entry.Price, locked.Price, discount)
	}
}

func setNumber(target *int64, value int64) {
	if *target == 0 {
		*target = value
	}
}

func fillPrice(price *config.Price, locked config.Price, discount config.Percent) {
	fillRates(&price.Rates, locked.Rates, discount)

	if len(price.Tiers) > 0 {
		return
	}

	for _, tier := range locked.Tiers {
		filled := config.Tier{AboveInputTokens: tier.AboveInputTokens}
		fillRates(&filled.Rates, tier.Rates, discount)
		price.Tiers = append(price.Tiers, filled)
	}
}

func fillRates(rates *config.Rates, locked config.Rates, discount config.Percent) {
	set := func(target **float64, value *float64) {
		if *target == nil && value != nil {
			discounted := *value * (1 - float64(discount)/100)
			*target = &discounted
		}
	}

	set(&rates.Input, locked.Input)
	set(&rates.Output, locked.Output)
	set(&rates.CacheRead, locked.CacheRead)
	set(&rates.CacheWrite, locked.CacheWrite)
	set(&rates.CacheWrite1h, locked.CacheWrite1h)
}
