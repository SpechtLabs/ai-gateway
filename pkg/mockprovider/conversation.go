package mockprovider

import (
	"strings"

	"github.com/tidwall/gjson"
)

// conversation is what the mock reads out of the earlier turns.
type conversation struct {
	// prompt is the last thing a person or another agent said.
	prompt string

	// results are the outputs of tools since then.
	results []string

	// compact is set when the client asks for a compaction in-band.
	compact bool
}

func (conversation *conversation) say(text string) {
	conversation.prompt, conversation.results = text, nil
}

func (conversation *conversation) result(output gjson.Result) {
	conversation.results = append(conversation.results, textOf(output))
}

// textOf joins the text of a content field, which is a string or a list of
// parts.
func textOf(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.String()
	}

	var texts []string

	for _, part := range content.Array() {
		if text := part.Get("text"); text.Exists() {
			texts = append(texts, text.String())
		}
	}

	return strings.Join(texts, "\n")
}
