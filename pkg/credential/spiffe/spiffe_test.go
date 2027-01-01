package spiffe_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/proto/spiffe/workload"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/spechtlabs/ai-gateway/pkg/credential/spiffe"
)

// agent is a SPIFFE agent that knows one workload.
type agent struct {
	workload.UnimplementedSpiffeWorkloadAPIServer

	known bool
}

// FetchJWTSVID answers like an agent: it wants the header every Workload
// API asks for, and it refuses a caller without a registration entry.
func (agent agent) FetchJWTSVID(ctx context.Context, request *workload.JWTSVIDRequest) (*workload.JWTSVIDResponse, error) {
	if header, _ := metadata.FromIncomingContext(ctx); len(header.Get("workload.spiffe.io")) != 1 || header.Get("workload.spiffe.io")[0] != "true" {
		return nil, status.Error(codes.InvalidArgument, "security header missing from request")
	}

	if !agent.known {
		return nil, status.Error(codes.PermissionDenied, "no identity issued")
	}

	return &workload.JWTSVIDResponse{Svids: []*workload.JWTSVID{{SpiffeId: "spiffe://example.org/aigw", Svid: svid(request.GetAudience())}}}, nil
}

// svid is a JWT-SVID as far as a workload reads it: the receiver checks
// the signature.
func svid(audience []string) string {
	encode := func(value any) string {
		content, _ := json.Marshal(value)

		return base64.RawURLEncoding.EncodeToString(content)
	}

	header := encode(map[string]string{"alg": "ES256", "kid": "key", "typ": "JWT"})
	claims := encode(map[string]any{"sub": "spiffe://example.org/aigw", "aud": audience, "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()})

	return header + "." + claims + "." + base64.RawURLEncoding.EncodeToString(make([]byte, 64))
}

// listen starts the agent on a socket. The path is short, because a socket's
// path may only have about a hundred characters.
func listen(t *testing.T, known bool) string {
	t.Helper()

	directory, directoryErr := os.MkdirTemp("", "spiffe")
	if directoryErr != nil {
		t.Fatal(directoryErr)
	}

	t.Cleanup(func() { _ = os.RemoveAll(directory) })

	path := filepath.Join(directory, "agent.sock")

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	server := grpc.NewServer()
	workload.RegisterSpiffeWorkloadAPIServer(server, agent{known: known})

	go func() { _ = server.Serve(listener) }()

	t.Cleanup(server.Stop)

	return "unix://" + path
}

func TestIdentityToken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		socket      func(t *testing.T) string
		environment bool
		wantErr     string
	}{
		{name: "a registered workload", socket: func(t *testing.T) string { t.Helper(); return listen(t, true) }},
		{name: "the socket from the environment", socket: func(t *testing.T) string { t.Helper(); return listen(t, true) }, environment: true},
		{name: "a workload without an entry", socket: func(t *testing.T) string { t.Helper(); return listen(t, false) }, wantErr: "issued no identity token"},
		{name: "no socket", socket: func(*testing.T) string { return "" }, wantErr: "`SPIFFE_ENDPOINT_SOCKET`"},
		{name: "a path in the socket's place", socket: func(*testing.T) string { return "/run/spire/agent.sock" }, wantErr: "`SPIFFE_ENDPOINT_SOCKET`"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			socket := tc.socket(t)

			identity := spiffe.New(func(string) (string, bool) { return "", false }, spiffe.WithSocket(socket))
			if tc.environment {
				identity = spiffe.New(func(name string) (string, bool) { return socket, name == "SPIFFE_ENDPOINT_SOCKET" })
			}

			token, tokenErr := identity.IdentityToken(t.Context(), "https://api.anthropic.com")
			if (tokenErr != nil) != (tc.wantErr != "") || (tokenErr != nil && !strings.Contains(tokenErr.Display(), tc.wantErr)) {
				t.Fatalf("IdentityToken() = %q, %v\nwant error %q", token, tokenErr, tc.wantErr)
			}

			if tokenErr != nil {
				return
			}

			// The agent's token comes back as it is, for the audience asked for.
			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatalf("token = %q", token)
			}

			claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
			if !strings.Contains(string(claims), `"aud":["https://api.anthropic.com"]`) || !strings.Contains(string(claims), `"sub":"spiffe://example.org/aigw"`) {
				t.Errorf("claims = %s", claims)
			}
		})
	}
}
