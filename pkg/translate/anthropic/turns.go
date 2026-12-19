package anthropic

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// turn is a message in the order that Claude accepts.
type turn struct {
	role   ir.Role
	blocks []ir.Block
}

// arranger groups messages into turns. Claude wants all tool results first
// in the message after the calls, and operator messages after that one. A
// group only depends on the messages up to the next answer of the model, so
// a growing conversation keeps its beginning.
type arranger struct {
	systemTurns bool
	turns       []turn

	results []ir.Block
	others  []ir.Block
	notes   []ir.Block
}

// arrange splits a conversation into the system prompt and turns.
func arrange(request *ir.Request, systemTurns bool) ([]string, []turn) {
	system, messages := request.System, request.Messages

	for len(messages) > 0 && messages[0].Role == ir.RoleSystem && onlyText(messages[0]) {
		for _, block := range messages[0].Blocks {
			system = append(system, block.Text)
		}

		messages = messages[1:]
	}

	group := &arranger{systemTurns: systemTurns}
	for _, message := range messages {
		group.add(message)
	}

	group.flush()

	return visible(system), group.turns
}

func onlyText(message ir.Message) bool {
	for _, block := range message.Blocks {
		if block.Kind != ir.KindText {
			return false
		}
	}

	return true
}

// visible leaves out blank texts, which Claude refuses.
func visible(texts []string) []string {
	var kept []string

	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			kept = append(kept, text)
		}
	}

	return kept
}

func (group *arranger) add(message ir.Message) {
	if message.Role == ir.RoleAssistant {
		group.flush()
		group.answer(message.Blocks)

		return
	}

	for _, block := range message.Blocks {
		switch {
		case block.Kind == ir.KindResult:
			group.results = append(group.results, block)
		case block.Kind == ir.KindText && strings.TrimSpace(block.Text) == "":
		case message.Role != ir.RoleSystem || block.Kind != ir.KindText:
			group.others = append(group.others, block)
		case group.systemTurns:
			group.notes = append(group.notes, block)
		default:
			group.others = append(group.others, asUser(block))
		}
	}
}

// answer adds to the model's turn. Responses has one item per part, Messages
// has one message for all of them.
func (group *arranger) answer(blocks []ir.Block) {
	last := len(group.turns) - 1
	if last < 0 || group.turns[last].role != ir.RoleAssistant {
		group.turns = append(group.turns, turn{role: ir.RoleAssistant})
		last++
	}

	for _, block := range blocks {
		isText := block.Kind == ir.KindText || block.Kind == ir.KindRefusal
		if !isText || strings.TrimSpace(block.Text) != "" {
			group.turns[last].blocks = append(group.turns[last].blocks, block)
		}
	}
}

// flush ends the group between two answers of the model.
func (group *arranger) flush() {
	blocks := append(group.results, group.others...) //nolint:gocritic // Both are reset below.
	notes := group.notes
	group.results, group.others, group.notes = nil, nil, nil

	if len(blocks) == 0 {
		// A system turn has to follow a user turn.
		for _, note := range notes {
			blocks = append(blocks, asUser(note))
		}

		notes = nil
	}

	if len(blocks) > 0 {
		group.turns = append(group.turns, turn{role: ir.RoleUser, blocks: blocks})
	}

	if len(notes) > 0 {
		group.turns = append(group.turns, turn{role: ir.RoleSystem, blocks: notes})
	}
}

// asUser marks an operator's text for models that only take it from the user.
func asUser(block ir.Block) ir.Block {
	block.Text = "<developer_message>\n" + block.Text + "\n</developer_message>"

	return block
}
