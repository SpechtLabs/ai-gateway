package config_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

func TestSignInDefaults(t *testing.T) {
	t.Parallel()

	issuers := []config.Issuer{
		{Name: "entra", Issuer: "https://login.example.com", Audiences: []string{"web-app"}},
		{Name: "second", Issuer: "https://second.example.com", Audiences: []string{"other-app"}},
	}

	cases := []struct {
		name     string
		auth     config.Auth
		browser  config.Login
		terminal config.ClientLogin
	}{
		{
			name:     "one issuer named once serves both",
			auth:     config.Auth{Issuers: issuers},
			browser:  config.Login{Issuer: "entra", ClientID: "web-app"},
			terminal: config.ClientLogin{Issuer: "entra", ClientID: "web-app"},
		},
		{
			name:     "the command line follows the browser's app",
			auth:     config.Auth{Issuers: issuers, Login: config.Login{Issuer: "second", ClientID: "ui"}},
			browser:  config.Login{Issuer: "second", ClientID: "ui"},
			terminal: config.ClientLogin{Issuer: "second", ClientID: "ui"},
		},
		{
			name:     "an issuer can be named by its address",
			auth:     config.Auth{Issuers: issuers, Login: config.Login{Issuer: "https://second.example.com"}},
			browser:  config.Login{Issuer: "second", ClientID: "other-app"},
			terminal: config.ClientLogin{Issuer: "second", ClientID: "other-app"},
		},
		{
			name:     "the command line can have its own app",
			auth:     config.Auth{Issuers: issuers, CLI: config.ClientLogin{ClientID: "cli", Token: "id"}},
			browser:  config.Login{Issuer: "entra", ClientID: "web-app"},
			terminal: config.ClientLogin{Issuer: "entra", ClientID: "cli", Token: "id"},
		},
		{
			name:     "another issuer for the command line doesn't inherit the browser's app",
			auth:     config.Auth{Issuers: issuers, Login: config.Login{ClientID: "ui"}, CLI: config.ClientLogin{Issuer: "second"}},
			browser:  config.Login{Issuer: "entra", ClientID: "ui"},
			terminal: config.ClientLogin{Issuer: "second", ClientID: "other-app"},
		},
		{name: "without issuers there is nothing to fill in"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Auth: testCase.auth}

			if browser := settings.SignIn(); browser.Issuer != testCase.browser.Issuer || browser.ClientID != testCase.browser.ClientID {
				t.Errorf("SignIn() = %+v, want %+v", browser, testCase.browser)
			}

			terminal := settings.ClientSignIn()
			if terminal.Issuer != testCase.terminal.Issuer || terminal.ClientID != testCase.terminal.ClientID || terminal.Token != testCase.terminal.Token {
				t.Errorf("ClientSignIn() = %+v, want %+v", terminal, testCase.terminal)
			}
		})
	}
}

func TestAddresses(t *testing.T) {
	t.Parallel()

	settings := &config.Config{Server: config.Server{PublicURL: "https://ai.example.com"}}
	if settings.GatewayURL() != "https://ai.example.com" || settings.DashboardURL() != "https://ai.example.com" {
		t.Errorf("one address: gateway %q, dashboard %q", settings.GatewayURL(), settings.DashboardURL())
	}

	settings.Clients.Gateway, settings.Admin.PublicURL = "https://llm.example.com", "https://admin.example.com"
	if settings.GatewayURL() != "https://llm.example.com" || settings.DashboardURL() != "https://admin.example.com" {
		t.Errorf("own addresses: gateway %q, dashboard %q", settings.GatewayURL(), settings.DashboardURL())
	}
}

func TestPathPrefix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, server, admin string
		want                string
		refused             bool
	}{
		{name: "an address of its own", server: "https://ai.example.com"},
		{name: "a slash at the end", server: "https://ai.example.com/"},
		{name: "below a path", server: "https://example.com/aigw/", want: "/aigw"},
		{name: "below two", server: "https://example.com/a/b-1", want: "/a/b-1"},
		{name: "the web UI elsewhere", server: "https://example.com/aigw", admin: "https://ui.example.com"},
		{name: "a quote", server: "https://example.com/a'b", want: "/a'b", refused: true},
		{name: "a tag", server: "https://example.com/%3Cscript%3E", want: "/<script>", refused: true},
		{name: "two slashes", server: "https://example.com//evil", want: "//evil", refused: true},
		{name: "a way up", server: "https://example.com/a/..", want: "/a/..", refused: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Server: config.Server{PublicURL: testCase.server}, Admin: config.Admin{PublicURL: testCase.admin}}
			if got := settings.PathPrefix(); got != testCase.want {
				t.Errorf("PathPrefix() = %q, want %q", got, testCase.want)
			}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = strings.Join(validateErr.Advice(), "\n")
			}

			if got := strings.Contains(problems, "in the path of `server.publicURL`"); got != testCase.refused {
				t.Errorf("refused = %t, want %t: %s", got, testCase.refused, problems)
			}
		})
	}
}
