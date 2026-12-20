package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// billingHeader starts a system block in which Claude Code reports its
// version. It is not an instruction, and it changes between requests, which
// would spoil the prompt cache.
const billingHeader = "x-anthropic-billing-header:"

// decoder reads one request.
type decoder struct {
	request *ir.Request
	report  *ir.Report

	// turnEffort is the last effort that was set inside the conversation.
	turnEffort ir.Effort
}

// DecodeRequest reads a request of a Messages client.
func DecodeRequest(body []byte) (*ir.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	report := &ir.Report{}
	decode := &decoder{report: report, request: &ir.Request{Report: report, Paths: ir.Paths{
		Effort: "output_config.effort", Summary: "thinking.display", Reasoning: "messages[].content[].thinking",
		Search: "messages[].content[]", Detail: "messages[].content[].source", CacheKey: "metadata.user_id",
	}}}

	// The root again, because the order of the fields decides the order of
	// the report.
	if problem := ir.Walk(gjson.ParseBytes(body), decode.field); problem != nil {
		return nil, problem
	}

	if !object.Get("messages").IsArray() {
		return nil, ir.Invalid("messages", "a list of messages")
	}

	if decode.turnEffort != "" {
		decode.request.Effort = decode.turnEffort
	}

	return decode.request, nil
}

// field reads a field of the request. Unknown ones are an error, because
// they could change what the answer means.
func (decode *decoder) field(name string, value gjson.Result) humane.Error {
	request := decode.request

	switch name {
	case "model":
		request.Model = value.String()
	case "stream":
		request.Stream = value.Bool()
	case "max_tokens":
		request.MaxOutput = value.Int()
	case "system":
		return decode.system(value)
	case "messages":
		return ir.Each(value, decode.message)
	case "tools":
		return ir.Each(value, decode.tool)
	case "tool_choice":
		return decode.choice(value)
	case "stop_sequences":
		for _, stop := range value.Array() {
			request.Stop = append(request.Stop, stop.String())
		}
	case "output_format":
		return decode.format(value)
	case "output_config":
		return ir.Walk(value, decode.output)
	default:
		return decode.setting(name, value)
	}

	return nil
}

// setting reads the fields that only tune the answer.
func (decode *decoder) setting(name string, value gjson.Result) humane.Error {
	switch name {
	case "thinking":
		decode.thinking(value)
	case "temperature":
		decode.request.Temperature = ir.Sampling(value)
	case "top_p":
		decode.request.TopP = ir.Sampling(value)
	case "metadata":
		decode.metadata(value)
	case "context_management":
		return decode.contextManagement(value)
	case "speed":
		if value.String() != "standard" {
			return ir.Unsupported("fast mode (`speed`)")
		}
	case "service_tier", "cache_control", "diagnostics", "top_k", "fallbacks", "betas", "anthropic_beta":
		// Hints for price, speed and sampling. The fallbacks name Claude
		// models to try after a refusal. The betas are lists of Claude's
		// features in beta, as an SDK or Bedrock writes them into the
		// body; another vendor's model has none of them.
		decode.report.DropField(name, value)
	default:
		if ir.Present(value) {
			return ir.Unsupported(fmt.Sprintf("the field %q", name))
		}
	}

	return nil
}

// metadata uses the user's ID only as a cache key. Claude Code puts the
// session into it. Only a hash leaves the gateway.
func (decode *decoder) metadata(value gjson.Result) {
	const keyLength = 32

	if user := value.Get("user_id").String(); user != "" {
		sum := sha256.Sum256([]byte(user))
		decode.request.CacheKey = "aigw-" + hex.EncodeToString(sum[:])[:keyLength]
	}

	decode.report.DropField("metadata", value)
}

// contextManagement drops the edits that only save tokens. Compaction would
// produce a block that the client expects.
func (decode *decoder) contextManagement(value gjson.Result) humane.Error {
	for _, edit := range value.Get("edits").Array() {
		if kind := edit.Get("type").String(); !strings.HasPrefix(kind, "clear_") {
			return ir.Unsupported(fmt.Sprintf("the context management edit %q", kind))
		}
	}

	decode.report.DropField("context_management", value)

	return nil
}

func (decode *decoder) system(value gjson.Result) humane.Error {
	if value.Type == gjson.String {
		decode.addSystem(value.String())

		return nil
	}

	return ir.Each(value, func(block gjson.Result) humane.Error {
		if block.Get("type").String() != typeText {
			return ir.Unsupported(fmt.Sprintf("a system prompt with a block of type %q", block.Get("type").String()))
		}

		decode.report.DropUnknown("system[]", block, "type", "text")
		decode.addSystem(block.Get("text").String())

		return nil
	})
}

func (decode *decoder) addSystem(text string) {
	switch {
	case strings.HasPrefix(text, billingHeader):
		decode.report.Drop("system[].x-anthropic-billing-header")
	case text != "":
		decode.request.System = append(decode.request.System, text)
	}
}

// thinking reads how much to think, unless an effort says it better.
func (decode *decoder) thinking(value gjson.Result) {
	// Where a budget of the older models ends on the scale of efforts.
	const (
		lowBudget    = 4096
		mediumBudget = 16384
	)

	request := decode.request
	request.Summary = value.Get("display").String() == "summarized"

	switch value.Get("type").String() {
	case "disabled", "between_tools":
		// Not every OpenAI model can turn reasoning off, but all know `low`.
		decode.report.Drop("thinking")
		decode.suggest(ir.EffortLow)
	case "enabled":
		decode.report.Drop("thinking.budget_tokens")

		switch budget := value.Get("budget_tokens").Int(); {
		case budget <= lowBudget:
			decode.suggest(ir.EffortLow)
		case budget <= mediumBudget:
			decode.suggest(ir.EffortMedium)
		default:
			decode.suggest(ir.EffortHigh)
		}
	}
}

// suggest sets an effort if the client gave none.
func (decode *decoder) suggest(effort ir.Effort) {
	if decode.request.Effort == "" {
		decode.request.Effort = effort
	}
}

func (decode *decoder) output(name string, value gjson.Result) humane.Error {
	switch name {
	case "effort":
		decode.request.Effort = ir.Effort(value.String())
	case "format":
		return decode.format(value)
	case "task_budget":
		decode.report.Drop("output_config.task_budget")
	default:
		return ir.Unsupported(fmt.Sprintf("the field %q", "output_config."+name))
	}

	return nil
}

func (decode *decoder) format(value gjson.Result) humane.Error {
	if kind := value.Get("type").String(); kind != string(ir.FormatSchema) {
		return ir.Unsupported(fmt.Sprintf("the output format %q", kind))
	}

	// Claude always enforces the schema.
	decode.request.Format = ir.Format{Kind: ir.FormatSchema, Schema: value.Get("schema").Raw, Strict: true}

	return nil
}
