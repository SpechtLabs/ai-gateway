package responses

import (
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// decoder reads one request.
type decoder struct {
	request *ir.Request
	report  *ir.Report

	// turnEffort is the last effort that was set inside the conversation.
	turnEffort ir.Effort

	// searches counts Claude's searches whose web_search_call comes next.
	// The call only repeats the query for the client's display.
	searches int

	// found collects the names of the tools in the output of a tool search
	// while it is read.
	found []string
}

// DecodeRequest reads a request of a Responses client.
func DecodeRequest(body []byte) (*ir.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	report := &ir.Report{}
	decode := &decoder{report: report, request: &ir.Request{Report: report, Paths: ir.Paths{
		Effort: "reasoning.effort", Summary: "reasoning.summary", Verbosity: "text.verbosity",
		Reasoning: "input[].encrypted_content", Search: "input[].web_search_call",
		Detail: "input[].content[].detail", CacheKey: "prompt_cache_key",
	}}}

	if problem := ir.Walk(gjson.ParseBytes(body), decode.field); problem != nil {
		return nil, problem
	}

	if !ir.Present(object.Get("input")) && !ir.Present(object.Get("instructions")) {
		return nil, ir.Invalid("input", "a string or a list of items")
	}

	if decode.turnEffort != "" {
		decode.request.Effort = decode.turnEffort
	}

	return decode.request, nil
}

func (decode *decoder) field(name string, value gjson.Result) humane.Error {
	request := decode.request

	switch name {
	case "model":
		request.Model = value.String()
	case "stream":
		request.Stream = value.Bool()
	case "instructions":
		if value.String() != "" {
			request.System = append(request.System, value.String())
		}
	case "input":
		return decode.input(value)
	case "max_output_tokens":
		request.MaxOutput = value.Int()
	case "tools":
		return ir.Each(value, decode.topTool)
	case "tool_choice":
		return decode.choice(value)
	case "parallel_tool_calls":
		request.Choice.Single = !value.Bool()
	case "reasoning":
		return ir.Walk(value, decode.reasoning)
	case "text":
		return ir.Walk(value, decode.text)
	default:
		return decode.setting(name, value)
	}

	return nil
}

// setting reads the fields that only tune the answer. Null and empty ones
// count as absent.
func (decode *decoder) setting(name string, value gjson.Result) humane.Error {
	if !ir.Present(value) {
		return nil
	}

	switch name {
	case "temperature":
		decode.request.Temperature = ir.Sampling(value)
	case "top_p":
		decode.request.TopP = ir.Sampling(value)
	case "prompt_cache_key":
		decode.request.CacheKey = value.String()
	case "include":
		return decode.include(value)
	case "store", "background":
		return decode.stored(name, value)
	case "truncation":
		if value.String() != "disabled" {
			decode.report.Drop(name)
		}
	case "service_tier":
		if tier := value.String(); tier != "auto" && tier != "default" {
			decode.report.Drop(name)
		}
	case "top_logprobs":
		if value.Int() > 0 {
			return ir.Unsupported("log probabilities (`top_logprobs`)")
		}
	case "prompt_cache_retention", "prompt_cache_options", "client_metadata", "metadata", "user", "safety_identifier",
		"stream_options", "request_country":
		// Hints for the cache, and labels for the provider's own records.
		decode.report.Drop(name)
	default:
		return ir.Unsupported(fmt.Sprintf("the field %q", name))
	}

	return nil
}

// stored handles what needs the provider to keep the answer, which the
// gateway never allows.
func (decode *decoder) stored(name string, value gjson.Result) humane.Error {
	if !value.Bool() {
		return nil
	}

	if name == "background" {
		return ir.Unsupported("background answers (`background`)")
	}

	decode.report.Drop(name)

	return nil
}

func (decode *decoder) include(value gjson.Result) humane.Error {
	for _, entry := range value.Array() {
		switch entry.String() {
		case "reasoning.encrypted_content":
		case "message.output_text.logprobs":
			return ir.Unsupported("log probabilities (`include`)")
		default:
			decode.report.Drop("include")
		}
	}

	return nil
}

func (decode *decoder) reasoning(name string, value gjson.Result) humane.Error {
	switch name {
	case "effort":
		decode.request.Effort = ir.Effort(value.String())
	case "summary", "generate_summary":
		decode.request.Summary = value.String() != "none"
	default:
		decode.report.DropField("reasoning."+name, value)
	}

	return nil
}

func (decode *decoder) text(name string, value gjson.Result) humane.Error {
	switch name {
	case "verbosity":
		decode.request.Verbosity = value.String()
	case "format":
		return decode.format(value)
	default:
		return ir.Unsupported(fmt.Sprintf("the field %q", "text."+name))
	}

	return nil
}

func (decode *decoder) format(value gjson.Result) humane.Error {
	switch kind := value.Get("type").String(); kind {
	case "text":
	case string(ir.FormatObject):
		decode.request.Format = ir.Format{Kind: ir.FormatObject}
	case string(ir.FormatSchema):
		decode.report.DropUnknown("text.format", value, "type", "name", "schema", "strict")
		decode.request.Format = ir.Format{
			Kind: ir.FormatSchema, Name: value.Get("name").String(),
			Schema: value.Get("schema").Raw, Strict: value.Get("strict").Bool(),
		}
	default:
		return ir.Unsupported(fmt.Sprintf("the output format %q", kind))
	}

	return nil
}
