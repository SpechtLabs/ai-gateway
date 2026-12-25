// Package admin calls the admin API of the gateway, for the commands that
// change or show something there.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	requestTimeout = 60 * time.Second

	// maxAnswer bounds an answer.
	maxAnswer = 64 << 20

	// maxPages bounds how far a list is followed: 50,000 users.
	maxPages = 1000
)

// Token returns a token for a request. It is asked every time, because
// tokens expire.
type Token func(ctx context.Context) (string, humane.Error)

// Client calls the admin API.
type Client struct {
	address string
	token   Token
	http    *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(client *http.Client) Option {
	return func(settings *Client) { settings.http = client }
}

// Address is where the client sends its requests, without a slash at the
// end.
func (client *Client) Address() string {
	return client.address
}

// New returns a client for the admin role's public address.
func New(address string, token Token, options ...Option) *Client {
	client := &Client{address: strings.TrimSuffix(address, "/"), token: token, http: &http.Client{Timeout: requestTimeout}}
	for _, option := range options {
		option(client)
	}

	return client
}

// Models returns the models the caller may use.
func (client *Client) Models(ctx context.Context) (v1alpha1.ModelList, humane.Error) {
	var list v1alpha1.ModelList

	return list, client.call(ctx, http.MethodGet, "/api/v1/models", nil, &list)
}

// Budgets returns the caller's budgets.
func (client *Client) Budgets(ctx context.Context) (v1alpha1.BudgetList, humane.Error) {
	var list v1alpha1.BudgetList

	return list, client.call(ctx, http.MethodGet, "/api/v1/budgets/me", nil, &list)
}

// UsageQuery selects and groups usage. Empty fields take the defaults of the
// API.
type UsageQuery struct {
	// GroupBy are dimensions separated by commas.
	GroupBy string

	// Filter is a search such as `model contains "opus" && cost > 5`.
	Filter string

	// From and To bound the time. The zero time means no bound.
	From time.Time
	To   time.Time

	// Everyone counts all users, for viewers and admins.
	Everyone bool
}

// Usage returns totals.
func (client *Client) Usage(ctx context.Context, query UsageQuery) (v1alpha1.UsageSummary, humane.Error) {
	parameters := url.Values{}

	if query.GroupBy != "" {
		parameters.Set("groupBy", query.GroupBy)
	}

	if query.Filter != "" {
		parameters.Set("q", query.Filter)
	}

	if !query.From.IsZero() {
		parameters.Set("from", query.From.UTC().Format(time.RFC3339))
	}

	if !query.To.IsZero() {
		parameters.Set("to", query.To.UTC().Format(time.RFC3339))
	}

	parameters.Set("scope", "me")

	if query.Everyone {
		parameters.Set("scope", "all")
	}

	var summary v1alpha1.UsageSummary

	return summary, client.call(ctx, http.MethodGet, "/api/v1/usage/summary?"+parameters.Encode(), nil, &summary)
}

// ShadowOrder describes a new shadow run.
type ShadowOrder struct {
	// Tag names the candidate.
	Tag string `json:"tag"`

	// Mode is `replay`.
	Mode string `json:"mode"`

	// SamplePercent is the share of requests to copy.
	SamplePercent float64 `json:"samplePercent"`

	// DurationSeconds is when the run stops by itself.
	DurationSeconds int64 `json:"durationSeconds"`

	// Policies is a package of policies to compare with the live ones.
	Policies []byte `json:"policies,omitempty"`
}

// StartShadow starts a run.
func (client *Client) StartShadow(ctx context.Context, order ShadowOrder) (v1alpha1.ShadowRun, humane.Error) {
	var run v1alpha1.ShadowRun

	return run, client.call(ctx, http.MethodPost, "/api/v1/shadow/runs", order, &run)
}

// StopShadow ends a run early.
func (client *Client) StopShadow(ctx context.Context, identifier string) humane.Error {
	return client.call(ctx, http.MethodDelete, "/api/v1/shadow/runs/"+url.PathEscape(identifier), nil, nil)
}

// ShadowReports returns the runs, the newest first.
func (client *Client) ShadowReports(ctx context.Context) (v1alpha1.ShadowReportList, humane.Error) {
	var list v1alpha1.ShadowReportList

	return list, client.call(ctx, http.MethodGet, "/api/v1/shadow/reports", nil, &list)
}

func (client *Client) call(ctx context.Context, method, path string, body, answer any) humane.Error {
	var content io.Reader

	if body != nil {
		encoded, encodeErr := json.Marshal(body)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "The request can't be encoded.", "Report this as a bug.")
		}

		content = bytes.NewReader(encoded)
	}

	request, requestErr := http.NewRequestWithContext(ctx, method, client.address+path, content)
	if requestErr != nil {
		return humane.Wrap(requestErr, "The address of the gateway isn't valid.", "Use an address such as https://admin.example.com.")
	}

	token, tokenErr := client.token(ctx)
	if tokenErr != nil {
		return tokenErr
	}

	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")

	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, sendErr := client.http.Do(request)
	if sendErr != nil {
		return humane.Wrap(sendErr, "The admin API can't be reached.", "Check `--address` and the network.")
	}
	defer func() { _ = response.Body.Close() }()

	received, readErr := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if readErr != nil {
		return humane.Wrap(readErr, "The answer broke off.", "Try again.")
	}

	if response.StatusCode >= http.StatusBadRequest {
		return refused(response.StatusCode, received)
	}

	if answer == nil {
		return nil
	}

	if decodeErr := json.Unmarshal(received, answer); decodeErr != nil {
		return humane.Wrap(decodeErr, "The answer can't be read.", "Check that `--address` is the one of the admin role.")
	}

	return nil
}

// Decision returns why one request went where it went. People read their
// own requests, viewers and admins everyone's.
func (client *Client) Decision(ctx context.Context, request string) (v1alpha1.Decision, humane.Error) {
	var decision v1alpha1.Decision

	return decision, client.call(ctx, http.MethodGet, "/api/v1/usage/events/"+url.PathEscape(request)+"/decision", nil, &decision)
}

// RefusalQuery says which refused requests to list.
type RefusalQuery struct {
	// From and To bound the time. The zero time means no bound.
	From time.Time
	To   time.Time

	// User is the ID of one person, for viewers and admins. Empty means
	// the caller's own, or everybody's for viewers and admins.
	User string

	// Limit is how many to return at most. 0 means all of them.
	Limit int
}

// Refusals returns the requests the gateway refused before they started,
// the newest first, in one list without a next page. It follows the pages
// up to the limit, and more says that there are others beyond it.
func (client *Client) Refusals(ctx context.Context, query RefusalQuery) (list v1alpha1.RefusedRequestList, more bool, problem humane.Error) {
	list.Items = []v1alpha1.RefusedRequest{}
	parameters := url.Values{}

	if !query.From.IsZero() {
		parameters.Set("from", query.From.UTC().Format(time.RFC3339))
	}

	if !query.To.IsZero() {
		parameters.Set("to", query.To.UTC().Format(time.RFC3339))
	}

	if query.User != "" {
		parameters.Set("user", query.User)
	}

	for range maxPages {
		var page v1alpha1.RefusedRequestList

		if pageErr := client.call(ctx, http.MethodGet, "/api/v1/refusals?"+parameters.Encode(), nil, &page); pageErr != nil {
			return v1alpha1.RefusedRequestList{}, false, pageErr
		}

		// The count covers the whole time on every page.
		list.Items, list.NotListed = append(list.Items, page.Items...), page.NotListed

		if query.Limit > 0 && len(list.Items) >= query.Limit {
			more = len(list.Items) > query.Limit || page.NextPage != ""
			list.Items = list.Items[:query.Limit]

			return list, more, nil
		}

		if page.NextPage == "" {
			return list, false, nil
		}

		parameters.Set("page", page.NextPage)
	}

	return v1alpha1.RefusedRequestList{}, false, humane.New(fmt.Sprintf("The gateway has more than %d pages of refused requests.", maxPages),
		"Look at less time with `--since`, or at fewer with `--limit`.")
}

// ToolCallQuery says which calls of MCP tools to list.
type ToolCallQuery struct {
	// From bounds the time. The zero time means no bound.
	From time.Time

	// User is the ID of one person, for viewers and admins. Empty means
	// the caller's own, or everybody's for viewers and admins.
	User string

	// Server, Tool, Decision and Session narrow the list. Empty means
	// any.
	Server   string
	Tool     string
	Decision string
	Session  string

	// Limit is how many to return at most. 0 means all of them.
	Limit int
}

// ToolCalls returns calls of MCP tools, the newest first, in one list
// without a next page. It follows the pages up to the limit, and more says
// that there are others beyond it.
func (client *Client) ToolCalls(ctx context.Context, query ToolCallQuery) (list v1alpha1.ToolCallList, more bool, problem humane.Error) {
	list.Items = []v1alpha1.ToolCall{}
	parameters := url.Values{}

	if !query.From.IsZero() {
		parameters.Set("from", query.From.UTC().Format(time.RFC3339))
	}

	named := []struct{ name, value string }{{"user", query.User}, {"server", query.Server}, {"tool", query.Tool}, {"decision", query.Decision}, {"session", query.Session}}
	for _, parameter := range named {
		if parameter.value != "" {
			parameters.Set(parameter.name, parameter.value)
		}
	}

	for range maxPages {
		var page v1alpha1.ToolCallList

		if pageErr := client.call(ctx, http.MethodGet, "/api/v1/mcp/calls?"+parameters.Encode(), nil, &page); pageErr != nil {
			return v1alpha1.ToolCallList{}, false, pageErr
		}

		list.Items = append(list.Items, page.Items...)

		if query.Limit > 0 && len(list.Items) >= query.Limit {
			more = len(list.Items) > query.Limit || page.NextPage != ""
			list.Items = list.Items[:query.Limit]

			return list, more, nil
		}

		if page.NextPage == "" {
			return list, false, nil
		}

		parameters.Set("page", page.NextPage)
	}

	return v1alpha1.ToolCallList{}, false, humane.New(fmt.Sprintf("The gateway has more than %d pages of tool calls.", maxPages),
		"Look at less time with `--since`, or at fewer with `--limit`.")
}

// Users returns everyone the gateway knows whose name, ID, user name,
// external ID or email has the text in it, page by page until the end.
func (client *Client) Users(ctx context.Context, text string) ([]v1alpha1.User, humane.Error) {
	users := []v1alpha1.User{}
	parameters := url.Values{}

	if text != "" {
		parameters.Set("q", text)
	}

	for range maxPages {
		var list v1alpha1.UserList

		if listErr := client.call(ctx, http.MethodGet, "/api/v1/users?"+parameters.Encode(), nil, &list); listErr != nil {
			return nil, listErr
		}

		users = append(users, list.Items...)

		if list.NextPage == "" {
			return users, nil
		}

		parameters.Set("page", list.NextPage)
	}

	return nil, humane.New(fmt.Sprintf("The gateway has more than %d pages of users.", maxPages), "Narrow the list down with `--search`.")
}

// User returns one person.
func (client *Client) User(ctx context.Context, identifier string) (v1alpha1.User, humane.Error) {
	var user v1alpha1.User

	return user, client.call(ctx, http.MethodGet, "/api/v1/users/"+url.PathEscape(identifier), nil, &user)
}

// Groups returns every group rules can name.
func (client *Client) Groups(ctx context.Context) (v1alpha1.GroupList, humane.Error) {
	var list v1alpha1.GroupList

	return list, client.call(ctx, http.MethodGet, "/api/v1/groups", nil, &list)
}

// Group returns one group with the people in it. The identifier is an ID of
// the list, the ID the identity provider has for the group, or its name.
func (client *Client) Group(ctx context.Context, identifier string) (v1alpha1.GroupDetail, humane.Error) {
	var detail v1alpha1.GroupDetail

	return detail, client.call(ctx, http.MethodGet, "/api/v1/groups/"+url.PathEscape(identifier), nil, &detail)
}

// refused passes on what the gateway said.
// ToolServers returns the MCP servers the caller may use, with where they
// stand with each.
func (client *Client) ToolServers(ctx context.Context) (v1alpha1.ToolServerList, humane.Error) {
	var list v1alpha1.ToolServerList

	return list, client.call(ctx, http.MethodGet, "/api/v1/mcp/servers", nil, &list)
}

// ConnectToolServer starts the caller's sign-in at an MCP server, and
// returns where they give their consent.
func (client *Client) ConnectToolServer(ctx context.Context, key string) (v1alpha1.ToolConnectionStart, humane.Error) {
	var start v1alpha1.ToolConnectionStart

	return start, client.call(ctx, http.MethodPost, "/api/v1/mcp/servers/"+url.PathEscape(key)+"/connection", nil, &start)
}

// DisconnectToolServer removes the caller's sign-in at an MCP server.
func (client *Client) DisconnectToolServer(ctx context.Context, key string) (v1alpha1.ToolConnectionEnd, humane.Error) {
	var end v1alpha1.ToolConnectionEnd

	return end, client.call(ctx, http.MethodDelete, "/api/v1/mcp/servers/"+url.PathEscape(key)+"/connection", nil, &end)
}

// toolsPath is where the tools of an MCP server are reviewed.
func toolsPath(key string) string {
	return "/api/v1/mcp/servers/" + url.PathEscape(key) + "/tools"
}

// ToolReview returns the tools of an MCP server and their approvals.
func (client *Client) ToolReview(ctx context.Context, key string) (v1alpha1.ToolReview, humane.Error) {
	var review v1alpha1.ToolReview

	return review, client.call(ctx, http.MethodGet, toolsPath(key), nil, &review)
}

// CheckTools asks an MCP server for its tools now, and returns the review.
func (client *Client) CheckTools(ctx context.Context, key string) (v1alpha1.ToolReview, humane.Error) {
	var review v1alpha1.ToolReview

	return review, client.call(ctx, http.MethodPost, toolsPath(key)+"/check", nil, &review)
}

// ApproveTools approves the named definitions of an MCP server's tools.
func (client *Client) ApproveTools(ctx context.Context, key string, approval v1alpha1.ToolApproval) (v1alpha1.ToolApprovalResult, humane.Error) {
	var result v1alpha1.ToolApprovalResult

	return result, client.call(ctx, http.MethodPost, toolsPath(key)+"/approvals", approval, &result)
}

// RevokeTool takes the approval of one tool back.
func (client *Client) RevokeTool(ctx context.Context, key, tool string) (v1alpha1.ToolRevocation, humane.Error) {
	var revocation v1alpha1.ToolRevocation

	return revocation, client.call(ctx, http.MethodDelete, toolsPath(key)+"/"+url.PathEscape(tool)+"/approval", nil, &revocation)
}

// ToolControl returns what is switched off about MCP.
func (client *Client) ToolControl(ctx context.Context) (v1alpha1.ToolControl, humane.Error) {
	var control v1alpha1.ToolControl

	return control, client.call(ctx, http.MethodGet, "/api/v1/mcp/control", nil, &control)
}

// SwitchTools switches MCP off, with a reason, or on again.
func (client *Client) SwitchTools(ctx context.Context, off bool, reason string) (v1alpha1.ToolControl, humane.Error) {
	var control v1alpha1.ToolControl

	if !off {
		return control, client.call(ctx, http.MethodDelete, "/api/v1/mcp/control/off", nil, &control)
	}

	return control, client.call(ctx, http.MethodPut, "/api/v1/mcp/control/off", v1alpha1.ToolStopOrder{Reason: reason}, &control)
}

// DisableToolServer switches one MCP server off.
func (client *Client) DisableToolServer(ctx context.Context, key string, order v1alpha1.ToolStopOrder) (v1alpha1.ToolControl, humane.Error) {
	var control v1alpha1.ToolControl

	return control, client.call(ctx, http.MethodPut, "/api/v1/mcp/servers/"+url.PathEscape(key)+"/disabled", order, &control)
}

// EnableToolServer switches one MCP server on again.
func (client *Client) EnableToolServer(ctx context.Context, key string) (v1alpha1.ToolControl, humane.Error) {
	var control v1alpha1.ToolControl

	return control, client.call(ctx, http.MethodDelete, "/api/v1/mcp/servers/"+url.PathEscape(key)+"/disabled", nil, &control)
}

// ToolConnections lists who has a sign-in at one MCP server, or at all of
// them for an empty key.
func (client *Client) ToolConnections(ctx context.Context, key string) (v1alpha1.PersonConnectionList, humane.Error) {
	var list v1alpha1.PersonConnectionList

	path := "/api/v1/mcp/connections"
	if key != "" {
		path += "?" + url.Values{"server": {key}}.Encode()
	}

	return list, client.call(ctx, http.MethodGet, path, nil, &list)
}

// DisconnectPerson cuts a person off from MCP servers.
func (client *Client) DisconnectPerson(ctx context.Context, order v1alpha1.ToolDisconnectionOrder) (v1alpha1.ToolDisconnection, humane.Error) {
	var done v1alpha1.ToolDisconnection

	return done, client.call(ctx, http.MethodPost, "/api/v1/mcp/disconnections", order, &done)
}

// ToolSessions lists the sessions of MCP clients of the last day.
func (client *Client) ToolSessions(ctx context.Context) (v1alpha1.ToolSessionList, humane.Error) {
	var list v1alpha1.ToolSessionList

	return list, client.call(ctx, http.MethodGet, "/api/v1/mcp/sessions", nil, &list)
}

// EndToolSession ends one session of an MCP client.
func (client *Client) EndToolSession(ctx context.Context, order v1alpha1.ToolSessionEndOrder) (v1alpha1.ToolStop, humane.Error) {
	var ended v1alpha1.ToolStop

	return ended, client.call(ctx, http.MethodPost, "/api/v1/mcp/sessions/endings", order, &ended)
}

// ClientGrants lists the programs that signed in with OAuth and may use
// an MCP server in the caller's name, or in somebody else's.
func (client *Client) ClientGrants(ctx context.Context, user string) (v1alpha1.ClientGrantList, humane.Error) {
	var list v1alpha1.ClientGrantList

	path := "/api/v1/mcp/clients"
	if user != "" {
		path += "?" + url.Values{"user": {user}}.Encode()
	}

	return list, client.call(ctx, http.MethodGet, path, nil, &list)
}

// EndClientGrant takes a program's access to an MCP server away.
func (client *Client) EndClientGrant(ctx context.Context, id string) (v1alpha1.ClientGrant, humane.Error) {
	var gone v1alpha1.ClientGrant

	return gone, client.call(ctx, http.MethodDelete, "/api/v1/mcp/clients/"+url.PathEscape(id), nil, &gone)
}

// AwaitToolServer waits until the caller's sign-in at an MCP server is
// newer than `since`, asking every `pause`. It returns the server as soon
// as it is connected, and what it is otherwise when ctx ends.
func (client *Client) AwaitToolServer(ctx context.Context, key string, since time.Time, pause time.Duration) (v1alpha1.ToolServer, humane.Error) {
	ticker := time.NewTicker(pause) //nolint:golint-sl,nolintlint // A pause between two questions. Nothing depends on when it ends.
	defer ticker.Stop()

	var last v1alpha1.ToolServer

	for {
		list, listErr := client.ToolServers(ctx)
		if listErr != nil && ctx.Err() == nil {
			return last, listErr
		}

		for _, server := range list.Items {
			if server.Key != key {
				continue
			}

			last = server

			if server.Status == v1alpha1.ToolServerConnected && server.ConnectedAt != nil && server.ConnectedAt.After(since) {
				return server, nil
			}
		}

		select {
		case <-ctx.Done():
			return last, nil
		case <-ticker.C:
		}
	}
}

func refused(status int, body []byte) humane.Error {
	var answer v1alpha1.Error
	if json.Unmarshal(body, &answer) != nil || answer.Message == "" {
		return humane.New(fmt.Sprintf("The admin API answered with the status %d.", status), "Check that `--address` is the one of the admin role.")
	}

	return humane.New(answer.Message, answer.Advice...)
}
