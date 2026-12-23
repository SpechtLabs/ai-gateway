package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	// maxPages is how many pages of a tool list are followed.
	maxPages = 100

	// maxListing is how large one page may be.
	maxListing = 16 << 20
)

// Server is what Fetch asks. upstream.Client is one.
type Server interface {
	// Send passes a call on and returns the server's answer.
	Send(ctx context.Context, call upstream.Call) (*http.Response, humane.Error)
}

// Skipped is a tool of a server that can't be offered to anyone.
type Skipped struct {
	// Name is the tool's name as far as it can be shown.
	Name string `json:"name"`

	// Reason says why.
	Reason string `json:"reason"`
}

// Listing is what a server offers at one moment.
type Listing struct {
	// Tools are the definitions, cleaned, by name.
	Tools []Tool

	// Skipped are the ones that were left out.
	Skipped []Skipped
}

type page struct {
	Tools      []json.RawMessage `json:"tools"`
	NextCursor string            `json:"nextCursor"`
}

// Fetch asks a server for all its tools, as the user, whose own sign-in a
// server with personal sign-ins gets. The owner keys the session with an
// older server.
func Fetch(ctx context.Context, server Server, owner, user string) (Listing, humane.Error) {
	var (
		listing Listing
		cursor  string
		seen    = map[string]bool{}
	)

	for number := range maxPages {
		next, pageErr := fetchPage(ctx, server, owner, user, number, cursor)
		if pageErr != nil {
			return Listing{}, pageErr
		}

		for _, raw := range next.Tools {
			listing.add(raw, seen)
		}

		if len(listing.Tools) > MaxTools {
			return Listing{}, humane.New(fmt.Sprintf("The server offers more than %d tools.", MaxTools), "Ask its owner for a server with fewer tools, or split it.")
		}

		if next.NextCursor == "" || next.NextCursor == cursor {
			slices.SortFunc(listing.Tools, func(left, right Tool) int { return strings.Compare(left.Name, right.Name) })

			return listing, nil
		}

		cursor = next.NextCursor
	}

	return Listing{}, humane.New(fmt.Sprintf("The server's tool list has more than %d pages.", maxPages), "Ask its owner to check how the server pages its list.")
}

// add pins one definition, or says why it is left out.
func (listing *Listing) add(raw json.RawMessage, seen map[string]bool) {
	tool, pinErr := Pin(raw)

	switch {
	case pinErr != nil:
		var named struct {
			Name string `json:"name"`
		}

		_ = json.Unmarshal(raw, &named)

		listing.Skipped = append(listing.Skipped, Skipped{Name: strings.Trim(printable(named.Name), `"`), Reason: pinErr.Error()})
	case seen[tool.Name]:
		// Two tools of one name: which one a call would reach is the
		// server's secret, so only the first is offered.
		listing.Skipped = append(listing.Skipped, Skipped{Name: tool.Name, Reason: "The server lists this name twice. Only the first definition is used."})
	default:
		seen[tool.Name] = true
		listing.Tools = append(listing.Tools, tool)
	}
}

func fetchPage(ctx context.Context, server Server, owner, user string, number int, cursor string) (page, humane.Error) {
	params := json.RawMessage(`{}`)
	if cursor != "" {
		params, _ = json.Marshal(map[string]string{"cursor": cursor})
	}

	message := rpc.Message{Version: "2.0", ID: json.RawMessage(fmt.Sprintf(`"aigw-catalog-%d"`, number)), Method: rpc.MethodToolsList, Params: params}
	body, _ := json.Marshal(message)

	answer, sendErr := server.Send(ctx, upstream.Call{Owner: owner, User: user, Message: message, Body: body})
	if sendErr != nil {
		return page{}, sendErr
	}

	defer func() { _ = answer.Body.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(answer.Body, maxListing+1))
	if readErr != nil || len(content) > maxListing {
		return page{}, humane.New("The server's tool list could not be read, or is larger than 16 MiB.", "Try again.", "Ask the owner of the server if it keeps happening.")
	}

	reply := rpc.Last(content)

	switch {
	case answer.StatusCode == http.StatusUnauthorized || answer.StatusCode == http.StatusForbidden:
		return page{}, humane.New(fmt.Sprintf("The server refused the sign-in with status %d.", answer.StatusCode),
			"Check the server's `auth` settings, or connect your own account to it first.")
	case reply.Error != nil:
		return page{}, humane.New("The server answered the question for its tools with an error: "+strings.Trim(printable(reply.Error.Message), `"`),
			"Check that the server has tools at all, and ask its owner otherwise.")
	case !reply.IsResponse():
		return page{}, humane.New(fmt.Sprintf("The server didn't answer the question for its tools as an MCP server does (status %d).", answer.StatusCode),
			"Check `url` in the server's settings.")
	}

	var listed page
	if parseErr := json.Unmarshal(reply.Result, &listed); parseErr != nil {
		return page{}, humane.Wrap(parseErr, "The server's tool list is not what the protocol describes.", "Ask the owner of the server.")
	}

	return listed, nil
}
