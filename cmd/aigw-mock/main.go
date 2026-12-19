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

func main() {
	server, newErr := mockprovider.New(cmp.Or(os.Getenv("MOCK_ISSUER_URL"), "http://localhost:9000"))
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
