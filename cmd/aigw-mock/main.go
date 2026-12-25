// Command aigw-mock fakes several providers, a web search and an OIDC issuer
// for local work.
package main

import (
	"cmp"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// usage is what the program says about itself. It takes no arguments, and
// with one it explains itself in place of starting a server.
const usage = `aigw-mock fakes model providers, a web search and an OIDC issuer for local work.
It signs a token for anyone who asks, so it listens on this machine alone
unless MOCK_LISTEN says otherwise.

It takes no arguments. Four environment variables change it:

  MOCK_LISTEN           address to listen on (default 127.0.0.1:9000)
  MOCK_ISSUER_URL       the address tokens name as their issuer, as the gateway
                        reaches it (default http://localhost:9000)
  MOCK_GATEWAY_URL      where the gateway is reached, for the fake MCP server that
                        checks the gateway's signature (default http://localhost:8080)
  MOCK_METADATA_LISTEN  a second address, for programs that expect the metadata
                        server of Google Cloud there

  GET /token?user=eva&groups=engineering   a signed token, valid for an hour
  GET /jwks                                the keys that check it
`

func main() {
	if len(os.Args) > 1 {
		help := os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help"
		if help {
			_, _ = os.Stdout.WriteString(usage)

			return
		}

		_, _ = os.Stderr.WriteString("aigw-mock takes no arguments, and got \"" + os.Args[1] + "\".\n\n" + usage)

		os.Exit(2)
	}

	server, newErr := mockprovider.New(cmp.Or(os.Getenv("MOCK_ISSUER_URL"), "http://localhost:9000"),
		mockprovider.WithGateway(cmp.Or(os.Getenv("MOCK_GATEWAY_URL"), "http://localhost:8080")))
	if newErr != nil {
		log.Fatal(newErr)
	}

	listener := &http.Server{
		Addr:              cmp.Or(os.Getenv("MOCK_LISTEN"), "127.0.0.1:9000"),
		Handler:           server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Programs expect the metadata server of Google Cloud on port 80.
	if address := os.Getenv("MOCK_METADATA_LISTEN"); address != "" {
		metadata := &http.Server{Addr: address, Handler: server.Handler(), ReadHeaderTimeout: 5 * time.Second}

		go func() { log.Fatal(metadata.ListenAndServe()) }()
	}

	log.Printf("listening on %s", listener.Addr)
	log.Fatal(listener.ListenAndServe())
}
