package chat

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

	// kinds has the kind of tool of every call, because results don't say it.
	kinds map[string]ir.ToolKind
}

// DecodeRequest reads a request of a Chat Completions client.
func DecodeRequest(body []byte) (*ir.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	report := &ir.Report{}
	decode := &decoder{report: report, kinds: map[string]ir.ToolKind{}, request: &ir.Request{Report: report, Paths: ir.Paths{
		Effort: "reasoning_effort", Verbosity: "verbosity", Detail: "messages[].content[].image_url.detail", CacheKey: "prompt_cache_key",
	}}}

	if problem := ir.Walk(gjson.ParseBytes(body), decode.field); problem != nil {
		return nil, problem
	}

	if !object.Get("messages").IsArray() {
		return nil, ir.Invalid("messages", "a list of messages")
	}

	return decode.request, nil
}

func (decode *decoder) field(name string, value gjson.Result) humane.Error {
	request := decode.request

	switch name {
	case "model":
		request.Model = value.String()
	case "messages":
		return ir.Each(value, decode.message)
	case "stream":
		request.Stream = value.Bool()
	case "stream_options":
		request.StreamUsage = value.Get("include_usage").Bool()
	case "max_tokens", "max_completion_tokens":
		request.MaxOutput = value.Int()
	case "tools":
		return ir.Each(value, decode.tool)
	case "tool_choice":
		return decode.choice(value)
	case "parallel_tool_calls":
		request.Choice.Single = !value.Bool()
	case "response_format":
		return decode.format(value)
	case "reasoning_effort":
		request.Effort = ir.Effort(value.String())
	case "verbosity":
		request.Verbosity = value.String()
	case "stop":
		decode.stop(value)
	default:
		return decode.setting(name, value)
	}

	return nil
}

func (decode *decoder) stop(value gjson.Result) {
	// Array returns a single value as a list of one.
	for _, stop := range value.Array() {
		decode.request.Stop = append(decode.request.Stop, stop.String())
	}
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
	case "frequency_penalty", "presence_penalty":
		if value.Float() != 0 {
			decode.report.Drop(name)
		}
	case "service_tier":
		if tier := value.String(); tier != "auto" && tier != "default" {
			decode.report.Drop(name)
		}
	case "store":
		if value.Bool() {
			decode.report.Drop(name)
		}
	case "seed", "prediction", "user", "safety_identifier", "metadata", "prompt_cache_retention", "prompt_cache_options":
		// Hints for speed and caching, labels, and a seed that OpenAI only
		// follows as well as it can.
		decode.report.Drop(name)
	default:
		return unsupported(name, value)
	}

	return nil
}

// unsupported handles fields that change the answer, unless they are set to
// what happens anyway.
func unsupported(name string, value gjson.Result) humane.Error {
	harmless := false

	switch name {
	case "n":
		harmless = value.Int() == 1
	case "logprobs":
		harmless = !value.Bool()
	case "top_logprobs":
		harmless = value.Int() == 0
	case "modalities":
		harmless = len(value.Array()) == 1 && value.Get("0").String() == typeText
	}

	if harmless {
		return nil
	}

	return ir.Unsupported(fmt.Sprintf("the field %q", name))
}

func (decode *decoder) format(value gjson.Result) humane.Error {
	switch kind := value.Get("type").String(); kind {
	case typeText:
	case string(ir.FormatObject):
		decode.request.Format = ir.Format{Kind: ir.FormatObject}
	case string(ir.FormatSchema):
		schema := value.Get("json_schema")
		decode.report.DropUnknown("response_format.json_schema", schema, "name", "schema", "strict")
		decode.request.Format = ir.Format{
			Kind: ir.FormatSchema, Name: schema.Get("name").String(),
			Schema: schema.Get("schema").Raw, Strict: schema.Get("strict").Bool(),
		}
	default:
		return ir.Unsupported(fmt.Sprintf("the response format %q", kind))
	}

	return nil
}
