package usage_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/client/usage"
)

func token(context.Context) (string, humane.Error) { return "secret", nil }

func TestPoll(t *testing.T) {
	t.Parallel()

	// Five events, two per page.
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret" || request.URL.Path != "/api/v1/usage/events" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		cursor, _ := strconv.ParseInt(request.URL.Query().Get("cursor"), 10, 64)
		limit, _ := strconv.Atoi(request.URL.Query().Get("limit"))
		list := v1alpha1.UsageEventList{NextCursor: cursor}

		for next := cursor + 1; next <= 5 && len(list.Items) < limit; next++ {
			list.Items = append(list.Items, v1alpha1.UsageEvent{Cursor: next})
			list.NextCursor = next
		}

		_ = json.NewEncoder(writer).Encode(list)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var seen []int64

	client := usage.New(server.URL+"/", token, usage.WithPageSize(2))
	pollErr := client.Poll(ctx, 1, time.Millisecond, func(_ context.Context, events []v1alpha1.UsageEvent, next int64) humane.Error {
		for _, event := range events {
			seen = append(seen, event.Cursor)
		}

		if next == 5 {
			cancel()
		}

		return nil
	})

	if pollErr != nil || len(seen) != 4 || seen[0] != 2 || seen[3] != 5 {
		t.Errorf("seen = %v, %v", seen, pollErr)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]string{
		`{"message":"Your token expired.","advice":["Get a new one."]}`: "Your token expired.", "<html>": "The gateway answered with status 401.",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte(body))
		}))

		_, eventErr := usage.New(server.URL, token).Events(t.Context(), 0)
		server.Close()

		refused, isRefused := errors.AsType[*usage.StatusError](eventErr)
		if !isRefused || refused.Status != http.StatusUnauthorized || refused.Error() != want {
			t.Errorf("error = %v", eventErr)
		}
	}
}
