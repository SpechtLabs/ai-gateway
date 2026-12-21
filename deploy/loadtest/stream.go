package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// lastEvent ends every complete stream.
const lastEvent = "event: message_stop"

// stream sends one request, reads its stream to the end, and returns the time
// from sending to the first event. It sets reused when the request went over
// a connection that an earlier one had opened.
func stream(ctx context.Context, client *http.Client, address, token string, body []byte, number int, reused *bool) (time.Duration, humane.Error) {
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) { *reused = got.Reused }})

	last := fmt.Appendf(nil, `{"role":"user","content":"Question %d"}]}`, number)

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, address+"/v1/messages",
		io.MultiReader(bytes.NewReader(body), bytes.NewReader(last)))
	if requestErr != nil {
		return 0, humane.Wrap(requestErr, "The address isn't valid.", "Use http://host:port.")
	}

	request.ContentLength = int64(len(body) + len(last))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Anthropic-Version", "2023-06-01")

	sent := time.Now()

	response, sendErr := client.Do(request)
	if sendErr != nil {
		return 0, humane.New("no answer", "Look at the logs of `serve`.")
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return 0, humane.New(fmt.Sprintf("status %d", response.StatusCode), "Look at the logs of `serve`.")
	}

	var firstEvent time.Duration

	lines := bufio.NewScanner(response.Body)
	for lines.Scan() {
		if firstEvent == 0 && strings.HasPrefix(lines.Text(), "event:") {
			firstEvent = time.Since(sent)
		}

		if lines.Text() == lastEvent {
			return firstEvent, nil
		}
	}

	return 0, humane.New("stream cut off", "Look at the logs of `serve`.")
}
