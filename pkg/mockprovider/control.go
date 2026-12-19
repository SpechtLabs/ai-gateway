package mockprovider

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// registerControls adds the controls of a provider. Without a name, reset
// affects all providers, and everything else the default one.
func (server *Server) registerControls(mux *http.ServeMux, name string) {
	mux.HandleFunc("GET "+name+"/control/requests", server.with(listRequests))
	mux.HandleFunc("GET "+name+"/control/behavior", server.with(getBehavior))
	mux.HandleFunc("PUT "+name+"/control/behavior", server.with(setBehavior))
	mux.HandleFunc("GET "+name+"/control/quota", server.with(getQuota))
	mux.HandleFunc("PUT "+name+"/control/quota", server.with(setQuota))
	mux.HandleFunc("GET "+name+"/control/retention", server.with(getRetention))
	mux.HandleFunc("PUT "+name+"/control/retention", server.with(setRetention))

	if name == "" {
		mux.HandleFunc("POST /control/reset", server.resetAll)
	} else {
		mux.HandleFunc("POST "+name+"/control/reset", server.with(func(provider *provider, _ http.ResponseWriter, _ *http.Request) { provider.reset() }))
	}
}

func (server *Server) resetAll(http.ResponseWriter, *http.Request) {
	server.searches.reset()

	server.mutex.Lock()
	defer server.mutex.Unlock()

	for _, provider := range server.providers {
		provider.reset()
	}
}

func listRequests(provider *provider, writer http.ResponseWriter, request *http.Request) {
	marker := request.URL.Query().Get("contains")

	provider.mutex.Lock()
	calls, forgotten := provider.calls.list(marker), provider.calls.forgotten
	provider.mutex.Unlock()

	// "Not found" would be a lie if some bodies are gone.
	if marker != "" && forgotten > 0 {
		http.Error(writer, fmt.Sprintf("%d bodies are no longer kept, reset the mock before the test", forgotten), http.StatusConflict)

		return
	}

	writeJSON(writer, http.StatusOK, calls)
}

func getBehavior(provider *provider, writer http.ResponseWriter, _ *http.Request) {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	writeJSON(writer, http.StatusOK, provider.behavior)
}

// setBehavior replaces the behavior. Fields that are left out get their
// defaults.
func setBehavior(provider *provider, writer http.ResponseWriter, request *http.Request) {
	behavior := defaultBehavior(provider.name)
	if !decode(writer, request, &behavior) {
		return
	}

	if checkErr := behavior.check(); checkErr != nil {
		http.Error(writer, checkErr.Error(), http.StatusBadRequest)

		return
	}

	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.behavior = behavior
}

func getQuota(provider *provider, writer http.ResponseWriter, _ *http.Request) {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]any{
		"tokensPerMinute": provider.quota.TokensPerMinute, "outputWeight": provider.quota.OutputWeight,
		"defaultMaxOutput": provider.quota.DefaultMaxOutput, "used": provider.quota.used(provider.clock()),
	})
}

// setQuota replaces the quota and starts with an empty minute.
func setQuota(provider *provider, writer http.ResponseWriter, request *http.Request) {
	wanted := quota{OutputWeight: 1, DefaultMaxOutput: 4096}
	if !decode(writer, request, &wanted) {
		return
	}

	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.quota = wanted
}

func getRetention(provider *provider, writer http.ResponseWriter, _ *http.Request) {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]string{"level": provider.retention})
}

func setRetention(provider *provider, writer http.ResponseWriter, request *http.Request) {
	var wanted struct {
		Level string `json:"level"`
	}
	if !decode(writer, request, &wanted) {
		return
	}

	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.retention = wanted.Level
}

// decode reads a control request. It refuses unknown fields, because a typo
// would let a test pass for the wrong reason.
func decode(writer http.ResponseWriter, request *http.Request, into any) bool {
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	if decodeErr := decoder.Decode(into); decodeErr != nil {
		http.Error(writer, decodeErr.Error(), http.StatusBadRequest)

		return false
	}

	return true
}
