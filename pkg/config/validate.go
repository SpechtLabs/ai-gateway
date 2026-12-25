package config

import (
	"fmt"
	"maps"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// The retention levels a data policy can require.
const (
	// RetentionNone allows only upstreams proven to keep nothing.
	RetentionNone = "none"

	// RetentionEFS also allows upstreams proven to store encrypted only.
	RetentionEFS = "efs"

	// RetentionAny allows every upstream.
	RetentionAny = "any"
)

// plainPath is a path that needs no escaping anywhere.
var plainPath = regexp.MustCompile(`^(/[A-Za-z0-9_][A-Za-z0-9._-]*)+$`)

// problems collects what is wrong, so that one run reports everything.
type problems struct {
	found []string
}

func (problems *problems) addf(format string, args ...any) {
	problems.found = append(problems.found, fmt.Sprintf(format, args...))
}

// Validate checks the configuration as a whole and reports every problem.
func (config *Config) Validate() humane.Error {
	found := &problems{}

	config.checkServer(found)
	config.checkIssuers(found)
	config.checkProvisioning(found)
	config.checkModels(found)
	config.checkUpstreams(found)
	config.checkRoutes(found)
	config.checkDataPolicies(found)
	config.checkAccess(found)
	config.checkBudgets(found)
	config.checkServices(found)
	config.checkMCP(found)

	if len(found.found) == 0 {
		return nil
	}

	problem := "The configuration has one problem."
	if len(found.found) > 1 {
		problem = fmt.Sprintf("The configuration has %d problems.", len(found.found))
	}

	return humane.New(problem, found.found...)
}

func (config *Config) checkServer(found *problems) {
	if config.Server.MaxBodyMiB <= 0 || config.Server.MaxBufferedMiB < config.Server.MaxBodyMiB {
		found.addf("Set `server.maxBodyMiB` above 0 and `server.maxBufferedMiB` to at least the same.")
	}

	if config.Server.MaxConcurrentPerUser <= 0 {
		found.addf("Set `server.maxConcurrentPerUser` above 0.")
	}

	// The path goes into the pages of the web UI and into cookies.
	if prefix := config.PathPrefix(); prefix != "" && !plainPath.MatchString(prefix) {
		found.addf("Use only letters, digits, `-`, `_`, `.` and single slashes in the path of `server.publicURL` or `admin.publicURL`: %q has something else.", prefix)
	}

	if config.State.Redis.Address == "" {
		found.addf("Set `state.redis.address`.")
	}

	if redis := config.State.Redis; !redis.TLS && (redis.CA != "" || redis.ServerName != "") {
		found.addf("Set `state.redis.tls` to true, or remove `state.redis.ca` and `state.redis.serverName`: without TLS nothing checks a certificate, and the connection is not encrypted.")
	}

	config.checkPostgres(found)

	if config.Worker.ReapInterval <= 0 || config.Worker.ProofInterval <= 0 {
		found.addf("Set `worker.reapInterval` and `worker.proofInterval` above 0.")
	}
}

// checkPostgres refuses settings that look like a checked connection and
// are none.
func (config *Config) checkPostgres(found *problems) {
	postgres := config.Store.Postgres
	if postgres.Address == "" {
		return
	}

	checks := postgres.TLS == "verify-ca" || postgres.TLS == "verify-full"
	if postgres.CA != "" && !checks {
		found.addf("Set `store.postgres.tls` to `verify-ca` or `verify-full`, or remove `store.postgres.ca`: with %q nothing checks the certificate.", postgres.TLS)
	}

	if postgres.ServerName != "" && postgres.TLS != "verify-full" {
		found.addf("Set `store.postgres.tls` to `verify-full`, or remove `store.postgres.serverName`: with %q nothing checks the name.", postgres.TLS)
	}
}

func (config *Config) checkIssuers(found *problems) {
	if len(config.Auth.Issuers) == 0 {
		found.addf("Add at least one issuer to `auth.issuers`. Without one, nobody can sign in.")
	}

	names := map[string]bool{}
	addresses := map[string]bool{}

	for index, issuer := range config.Auth.Issuers {
		if issuer.Name == "" || strings.Contains(issuer.Name, ":") {
			found.addf("Give issuer %d a `name` without a colon. It becomes part of every user ID.", index+1)
		}

		if names[issuer.Name] || addresses[issuer.Issuer] {
			found.addf("Issuer %q appears twice, by name or address. Keep one.", issuer.Name)
		}

		names[issuer.Name] = true
		addresses[issuer.Issuer] = true

		config.checkIssuer(found, issuer)
	}
}

func (config *Config) checkIssuer(found *problems, issuer Issuer) {
	if len(issuer.Audiences) == 0 || slices.Contains(issuer.Audiences, "") {
		found.addf("Set `audiences` of issuer %q. Otherwise tokens meant for other apps would work here.", issuer.Name)
	}

	if issuer.UserClaim == "" {
		found.addf("Set `userClaim` of issuer %q, for example `oid` for Entra.", issuer.Name)
	}

	for _, address := range []string{issuer.Issuer, issuer.JWKSURL} {
		if address == "" && issuer.Issuer != "" {
			continue
		}

		if !strings.HasPrefix(address, "https://") && !config.Development {
			found.addf("Use an https address for issuer %q, not %q. Plain http is for `development: true`.", issuer.Name, address)
		}
	}
}

// checkProvisioning checks `auth.users` and `scim`.
func (config *Config) checkProvisioning(found *problems) {
	scim := config.SCIM

	if !scim.Enabled() {
		if config.Auth.Users.Create == "provisioned" {
			found.addf("`auth.users.create: provisioned` lets in only people who arrive by SCIM. Set up `scim`, or nobody can sign in.")
		}

		if len(scim.Tokens) > 0 || len(scim.Issuers) > 0 || scim.Federation.Issuer != "" {
			found.addf("Set `scim.issuer` to the name of the issuer in `auth.issuers` whose users arrive by SCIM. Without it the SCIM server is off.")
		}

		return
	}

	if !slices.ContainsFunc(config.Auth.Issuers, func(issuer Issuer) bool { return issuer.Name == scim.Issuer }) {
		found.addf("`scim.issuer` is %q, which is no name in `auth.issuers`.", scim.Issuer)
	}

	// Someone the identity provider sent who never signed in has the ID
	// `scim:` and a number, which must not be the ID of anyone else.
	if slices.ContainsFunc(config.Auth.Issuers, func(issuer Issuer) bool { return issuer.Name == "scim" }) {
		found.addf("Give the issuer `scim` in `auth.issuers` another name. With `scim` set up, IDs that start with `scim:` are for people who were provisioned and never signed in.")
	}

	if len(scim.Tokens) == 0 && len(scim.Issuers) == 0 && scim.Federation.Issuer == "" {
		found.addf("Set one of `scim.federation`, `scim.tokens` and `scim.issuers`. Without one, the identity provider can't call the SCIM server.")
	}

	if len(scim.Tokens) > maxSCIMTokens || slices.Contains(scim.Tokens, "") {
		found.addf("Give `scim.tokens` one reference, or two while you replace one. An empty one is not allowed.")
	}

	if scim.TrustedProxies < 0 || scim.TrustedProxies > maxTrustedProxies {
		found.addf("Set `scim.trustedProxies` to a number from 0 to %d, not %d. It counts the addresses your own proxies add to `X-Forwarded-For`.", maxTrustedProxies, scim.TrustedProxies)
	}

	config.checkSCIMIssuers(found)
	config.checkFederation(found)
}

// checkSCIMIssuers checks the issuers whose signed tokens the SCIM server
// takes.
func (config *Config) checkSCIMIssuers(found *problems) {
	names := map[string]bool{}

	for _, issuer := range config.SCIM.Issuers {
		if issuer.Name == "" || names[issuer.Name] {
			found.addf("Give every issuer in `scim.issuers` a `name` of its own. It is the actor in the audit log.")
		}

		names[issuer.Name] = true

		if len(issuer.Audiences) == 0 || slices.Contains(issuer.Audiences, "") {
			found.addf("Set `audiences` of the SCIM issuer %q. Otherwise any token of that issuer could change your users.", issuer.Name)
		}

		if !namesTenant(issuer.Issuer) {
			found.addf("Put the ID of your tenant into the address of the SCIM issuer %q, as in `https://sts.windows.net/<tenant ID>/`, not %q. "+
				"The provisioning service of every tenant sends the same audience, so the tenant in the issuer is all that keeps the others out.", issuer.Name, issuer.Issuer)
		}

		config.checkAddresses(found, fmt.Sprintf("SCIM issuer %q", issuer.Name), issuer.Issuer, issuer.JWKSURL)
	}
}

// microsoftIssuers are the hosts of Microsoft Entra's issuers. All of them
// issue for every tenant, and the first part of the path says for which.
// The three `login.microsoftonline` hosts are the authentication endpoints
// of the global service, the US Government cloud and the cloud that
// 21Vianet operates in China, as Microsoft lists them under "National
// clouds":
// https://learn.microsoft.com/entra/identity-platform/authentication-national-cloud
// `sts.windows.net` is the issuer of version 1 tokens, which the
// provisioning service sends. The other three are older names for the same
// services that the page doesn't list. They are here so that an issuer
// written with one of them is checked too, and a host that issues nothing
// costs nothing.
var microsoftIssuers = []string{
	"sts.windows.net", "login.microsoftonline.com", "login.windows.net", "login.microsoftonline.us",
	"login.partner.microsoftonline.cn", "login.chinacloudapi.cn", "sts.chinacloudapi.cn",
}

// tenantID is the form of the tenant in the `iss` claim of a token of
// Microsoft Entra. `common`, `organizations` and `consumers` take its place
// in addresses that are for every tenant, and no token names them.
var tenantID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// namesTenant reports whether an issuer is one tenant's. An issuer of
// Microsoft Entra has to have the ID of a tenant as the first part of its
// path. Of other issuers nothing is known, except that a placeholder such as
// `{tenantid}` is no tenant.
func namesTenant(issuer string) bool {
	if strings.ContainsAny(issuer, "{}<>") {
		return false
	}

	address, parseErr := url.Parse(issuer)
	if parseErr != nil || !slices.Contains(microsoftIssuers, strings.ToLower(address.Hostname())) {
		return true
	}

	first, _, _ := strings.Cut(strings.TrimPrefix(address.Path, "/"), "/")

	return tenantID.MatchString(first)
}

// maxTrustedProxies bounds `scim.trustedProxies`. Nobody has more proxies
// in a row, and a typing mistake should not pass.
const maxTrustedProxies = 8

// maxSCIMTokens is how many static tokens work at once: the old one and the
// new one.
const maxSCIMTokens = 2

func (config *Config) checkFederation(found *problems) {
	federation := config.SCIM.Federation
	if federation.Issuer == "" {
		if federation != (Federation{}) {
			found.addf("Set `scim.federation.issuer`. Without it the federation is off and its other keys do nothing.")
		}

		return
	}

	if federation.Audience == "" || federation.AuthorizedParty == "" || federation.ClientID == "" {
		found.addf("Set `audience`, `authorizedParty` and `clientID` of `scim.federation`. Without them, any application of the tenant could get a token.")
	}

	if lifetime := federation.TokenLifetime; lifetime != 0 && (lifetime < time.Hour || lifetime > 6*time.Hour) {
		found.addf("Set `scim.federation.tokenLifetime` between 1h and 6h, not %s.", lifetime)
	}

	config.checkAddresses(found, "`scim.federation`", federation.Issuer, federation.JWKSURL)
}

// checkAddresses wants https for an issuer and its keys.
func (config *Config) checkAddresses(found *problems, where, issuer, keys string) {
	for _, address := range []string{issuer, keys} {
		if address == "" && issuer != "" {
			continue
		}

		if !strings.HasPrefix(address, "https://") && !config.Development {
			found.addf("Use an https address for %s, not %q. Plain http is for `development: true`.", where, address)
		}
	}
}

func (config *Config) checkModels(found *problems) {
	seen := map[string]bool{}

	for _, model := range config.Models {
		if model.Name == "" || model.Name != strings.ToLower(model.Name) {
			found.addf("Write the model name %q in lower case.", model.Name)
		}

		if seen[model.Name] {
			found.addf("Model %q is listed twice. Keep one.", model.Name)
		}

		seen[model.Name] = true
	}

	for _, alias := range slices.Sorted(maps.Keys(config.Aliases)) {
		if seen[alias] {
			found.addf("Alias %q is also the name of a model. Rename the alias.", alias)
		}

		if !seen[config.Aliases[alias].Model] {
			found.addf("Alias %q points to %q, which is not in `models`.", alias, config.Aliases[alias].Model)
		}
	}
}

func (config *Config) checkUpstreams(found *problems) {
	for _, name := range slices.Sorted(maps.Keys(config.Upstreams)) {
		upstream := config.Upstreams[name]

		config.checkUpstreamType(found, name, upstream)
		checkQuota(found, name, upstream)

		for index, rule := range upstream.DropParams {
			checkPatterns(found, fmt.Sprintf("`dropParams` of upstream %q", name), rule.Models)

			if len(rule.Params) == 0 {
				found.addf("Give rule %d in `dropParams` of upstream %q some `params`.", index+1, name)
			}
		}

		config.checkUpstreamModels(found, name, upstream)
	}
}

// checkUpstreamType checks the settings each kind of provider needs.
func (config *Config) checkUpstreamType(found *problems, name string, upstream Upstream) {
	require := func(key, value string) {
		if value == "" {
			found.addf("Set `%s` of upstream %q.", key, name)
		}
	}

	switch upstream.Type {
	case UpstreamAnthropic:
		if upstream.APIKey == "" && upstream.ClientID == "" {
			found.addf("Set `apiKey` of upstream %q to a reference, such as `env://ANTHROPIC_API_KEY`, or `clientID` to log in without a key.", name)
		}
	case UpstreamVercel:
		require("apiKey", upstream.APIKey)
	case UpstreamBedrock:
		require("region", upstream.Region)
	case UpstreamFoundry:
		require("resource", upstream.Resource)
	case UpstreamOracle:
		require("region", upstream.Region)
		require("compartment", upstream.Compartment)
		checkSigning(found, name, upstream)
	case UpstreamMock:
		require("baseURL", upstream.BaseURL)

		if !config.Development {
			found.addf("Remove the mock upstream %q. It only works with `development: true`.", name)
		}
	default:
		found.addf("Upstream %q has the unknown type %q. Use `anthropic`, `bedrock`, `foundry`, `oracle` or `vercel`.", name, upstream.Type)
	}

	if !slices.Contains([]string{"", "on", "off"}, upstream.Failover) {
		found.addf("Set `failover` of upstream %q to `on` or `off`, not %q.", name, upstream.Failover)
	}

	if !slices.Contains([]string{"", BetasHeader, BetasBody}, upstream.Betas) {
		found.addf("Set `betas` of upstream %q to `header` or `body`, not %q.", name, upstream.Betas)
	}

	if upstream.ProofExpires != "" {
		if _, parseErr := time.Parse(time.DateOnly, upstream.ProofExpires); parseErr != nil {
			found.addf("Write `proofExpires` of upstream %q as a date, such as `2027-06-30`.", name)
		}
	}
}

// checkSigning makes sure that an Oracle upstream has exactly one login.
func checkSigning(found *problems, name string, upstream Upstream) {
	signing := upstream.Signing

	switch {
	case !signing.Set() && upstream.APIKey == "":
		found.addf("Set `signing` of upstream %q to the API signing key of an Oracle Cloud user, or `apiKey` to a key of the Generative AI service.", name)
	case signing.Set() && upstream.APIKey != "":
		found.addf("Remove `apiKey` or `signing` of upstream %q. A request can only log in one way.", name)
	case signing.Set():
		for key, value := range map[string]string{"tenancy": signing.Tenancy, "user": signing.User, "fingerprint": signing.Fingerprint, "privateKey": signing.PrivateKey} {
			if value == "" {
				found.addf("Set `signing.%s` of upstream %q.", key, name)
			}
		}
	}
}

func checkQuota(found *problems, name string, upstream Upstream) {
	quota := upstream.Quota
	if quota.Source == "" {
		return
	}

	if quota.Source != "auto" {
		found.addf("Set `quota.source` of upstream %q to `auto`.", name)
	}

	if quota.NewSessionsUntil > quota.RunningSessionsUntil && quota.RunningSessionsUntil > 0 {
		found.addf("Set `quota.newSessionsUntil` of upstream %q to at most `runningSessionsUntil`.", name)
	}

	if !slices.Contains([]string{"", string(UpstreamBedrock), string(UpstreamFoundry)}, quota.Counting) {
		found.addf("Set `quota.counting` of upstream %q to `bedrock` or `foundry`.", name)
	}

	counting := quota.Counting
	if counting == "" {
		counting = string(upstream.Type)
	}

	for _, entry := range upstream.Models {
		if counting == string(UpstreamBedrock) && entry.Quota.TokensPerMinute > 0 && entry.Quota.OutputWeight <= 0 {
			found.addf("The output weight of %q at upstream %q is unknown. Set `quota.outputWeight` from the model card.", entry.Model, name)
		}
	}
}

func (config *Config) checkUpstreamModels(found *problems, name string, upstream Upstream) {
	seen := map[string]bool{}

	for _, entry := range upstream.Models {
		if !config.hasModel(entry.Model) {
			found.addf("Upstream %q lists %q, which is not in `models`.", name, entry.Model)
		}

		if seen[entry.Model] {
			found.addf("Upstream %q lists %q twice. Keep one.", name, entry.Model)
		}

		seen[entry.Model] = true

		if !entry.Price.complete(strings.HasPrefix(entry.Model, "claude-")) {
			found.addf("The price of %q at upstream %q is incomplete. Run `aigw config resolve`, or set input and output, and for Claude also cacheRead, cacheWrite and cacheWrite1h. A model without a price can't be charged.",
				entry.Model, name)
		}

		for _, format := range entry.Formats {
			if !slices.Contains([]string{"messages", "responses", "chat", "systemone"}, format) {
				found.addf("Model %q at upstream %q has the unknown format %q.", entry.Model, name, format)
			}
		}

		if !slices.Contains([]string{"", "runtime", "mantle"}, entry.Endpoint) {
			found.addf("Set `endpoint` of %q at upstream %q to `runtime` or `mantle`.", entry.Model, name)
		}
	}
}

func (config *Config) checkRoutes(found *problems) {
	for index, route := range config.Routes {
		if len(route.Models) == 0 || len(route.Upstreams) == 0 {
			found.addf("Give route %d both `models` and `upstreams`.", index+1)
		}

		checkPatterns(found, fmt.Sprintf("route %d", index+1), route.Models)

		for _, name := range route.Upstreams {
			if _, known := config.Upstreams[name]; !known {
				found.addf("Route %d names the unknown upstream %q.", index+1, name)
			}
		}
	}

	for _, model := range config.Models {
		if model.Auto != nil {
			config.checkAuto(found, model)

			continue
		}

		if !config.canServe(model.Name) {
			found.addf("No route leads %q to an upstream that lists it.", model.Name)
		}
	}
}

func (config *Config) checkAuto(found *problems, auto Model) {
	targets := make([]string, 0, 1+len(auto.Auto.Rules))
	targets = append(targets, auto.Auto.Default)

	for _, rule := range auto.Auto.Rules {
		targets = append(targets, rule.Model)
	}

	for _, target := range targets {
		if !slices.ContainsFunc(config.Models, func(model Model) bool { return model.Name == target && model.Auto == nil }) {
			found.addf("The auto model %q names %q, which is not a real model in `models`.", auto.Name, target)
		}
	}
}

// canServe reports whether some route leads to an upstream with the model.
func (config *Config) canServe(model string) bool {
	offers := func(name string) bool {
		return slices.ContainsFunc(config.Upstreams[name].Models, func(entry UpstreamModel) bool { return entry.Model == model })
	}

	return slices.ContainsFunc(config.Routes, func(route Route) bool {
		return match.Any(route.Models, model) && slices.ContainsFunc(route.Upstreams, offers)
	})
}

func (config *Config) checkDataPolicies(found *problems) {
	levels := []string{"", RetentionNone, RetentionEFS, RetentionAny}

	for index, policy := range config.DataPolicies {
		if !slices.Contains(levels, policy.Retention) {
			found.addf("Data policy %d has the unknown retention %q. Use `none`, `efs` or `any`.", index+1, policy.Retention)
		}

		if policy.Retention == "" && policy.Residency == "" {
			found.addf("Data policy %d has no effect. Set `retention` or `residency`.", index+1)
		}

		checkPatterns(found, fmt.Sprintf("data policy %d", index+1), policy.Models)
	}
}

func (config *Config) checkAccess(found *problems) {
	for _, name := range slices.Sorted(maps.Keys(config.ModelGroups)) {
		checkPatterns(found, fmt.Sprintf("model group %q", name), config.ModelGroups[name])
	}

	named := slices.Concat(config.ModelAccess.Restricted, config.ModelAccess.Default)
	for _, grant := range config.ModelAccess.Grants {
		if (grant.Group == "") == (grant.User == "") {
			found.addf("Give every entry in `modelAccess.grants` either a `group` or a `user`.")
		}

		named = append(named, grant.Models...)
	}

	slices.Sort(named)

	for _, name := range slices.Compact(named) {
		if _, known := config.ModelGroups[name]; !known {
			found.addf("`modelAccess` names the model group %q, which is not in `modelGroups`.", name)
		}
	}
}

// serverKey is what a key of `mcp.servers` looks like. It goes into the
// address and in front of tool names, where clients allow little.
var serverKey = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,15}$`)

func (config *Config) checkMCP(found *problems) {
	if config.MCP.CallsPerMinute < 0 {
		found.addf("Set `mcp.callsPerMinute` to a number of calls, or to 0 for no limit.")
	}

	for _, key := range slices.Sorted(maps.Keys(config.MCP.Servers)) {
		if limit := config.MCP.Servers[key].CallsPerMinute; limit != nil && *limit < 0 {
			found.addf("Set `mcp.servers.%s.callsPerMinute` to a number of calls, or to 0 for no limit.", key)
		}
	}

	if config.MCP.KeepCalls < 0 {
		found.addf("Set `mcp.keepCalls` to a duration such as `2160h`, or to 0 to keep the records of tool calls for good.")
	}

	for _, key := range slices.Sorted(maps.Keys(config.MCP.Servers)) {
		config.checkMCPServer(found, key, config.MCP.Servers[key])
	}

	config.checkMCPClients(found)
	config.checkMCPRegistry(found)

	for _, name := range slices.Sorted(maps.Keys(config.MCP.Groups)) {
		checkPatterns(found, fmt.Sprintf("the group %q of `mcp.groups`", name), config.MCP.Groups[name])
	}

	named := slices.Concat(config.MCP.Access.Restricted, config.MCP.Access.Default)
	for _, grant := range config.MCP.Access.Grants {
		if (grant.Group == "") == (grant.User == "") {
			found.addf("Give every entry in `mcp.access.grants` either a `group` or a `user`.")
		}

		named = append(named, grant.Servers...)
	}

	slices.Sort(named)

	for _, name := range slices.Compact(named) {
		if _, known := config.MCP.Groups[name]; !known {
			found.addf("`mcp.access` names the group %q, which is not in `mcp.groups`.", name)
		}
	}
}

// checkMCPRegistry looks at who the registry is open to. A server that
// is marked public while the registry isn't open would be a setting that
// does nothing, and an open registry without a public server an empty one.
func (config *Config) checkMCPRegistry(found *problems) {
	public := 0

	for _, key := range slices.Sorted(maps.Keys(config.MCP.Servers)) {
		switch config.MCP.Servers[key].Listed {
		case "":
		case MCPListedPublic:
			public++
		default:
			found.addf("Set `mcp.servers.%s.listed` to `public`, or leave it out.", key)
		}
	}

	switch {
	case public > 0 && !config.MCP.Registry.Anonymous:
		found.addf("A server has `listed: public`, and `mcp.registry.anonymous` is off, so nobody sees it without a sign-in. Turn it on, or remove `listed`.")
	case public == 0 && config.MCP.Registry.Anonymous:
		found.addf("`mcp.registry.anonymous` is on, and no server has `listed: public`, so the registry is empty without a sign-in. Mark a server, or turn it off.")
	}
}

// redirectAddress reports whether a browser can be sent to an address
// after a sign-in: HTTPS, HTTP on the person's own computer, or the
// scheme of an app.
func redirectAddress(address string) bool {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil || !parsed.IsAbs() || parsed.Fragment != "" || parsed.User != nil {
		return false
	}

	switch parsed.Scheme {
	case schemeHTTPS:
		return parsed.Host != ""
	case "http":
		host := parsed.Hostname()
		ip := net.ParseIP(host)

		return host == "localhost" || (ip != nil && ip.IsLoopback())
	case "javascript", "data", "file":
		return false
	default:
		return true
	}
}

func (config *Config) checkMCPClients(found *problems) {
	clients := config.MCP.Clients

	if !clients.SignIn {
		if len(clients.Known) > 0 || clients.Registration.Enabled {
			found.addf("`mcp.clients` names programs or lets them register, and `mcp.clients.signIn` is off. Set it to true, or remove the rest.")
		}

		return
	}

	if len(config.MCP.Servers) == 0 {
		found.addf("`mcp.clients.signIn` is on, and `mcp.servers` is empty. Add a server, or turn it off.")
	}

	if config.Store.Postgres.Address == "" {
		found.addf("`mcp.clients.signIn` needs `store.postgres`: what people allowed is kept in the database. Set `store.postgres.address`, or turn it off.")
	}

	if clients.Keep != 0 && clients.Keep < time.Hour {
		found.addf("Set `mcp.clients.keep` to at least `1h`: a program renews its token every hour.")
	}

	config.checkKnownClients(found)

	for _, redirect := range clients.Registration.Redirects {
		if !redirectAddress(redirect) {
			found.addf("`mcp.clients.registration.redirects` has %q. It has to be HTTPS or the scheme of an app, and have no fragment.", redirect)
		}
	}
}

// checkKnownClients looks at the programs an administrator entered.
func (config *Config) checkKnownClients(found *problems) {
	seen := map[string]bool{}

	for position, client := range config.MCP.Clients.Known {
		where := fmt.Sprintf("`mcp.clients.known[%d]`", position)

		switch {
		case client.ID == "" || client.Name == "":
			found.addf("Give %s an `id` and a `name`.", where)
		case seen[client.ID]:
			found.addf("%s has the `id` %q, which another entry has too.", where, client.ID)
		case strings.HasPrefix(client.ID, "aigw_") || strings.Contains(client.ID, "://"):
			found.addf("%s has the `id` %q. An address names a program that describes itself, and `aigw_` starts the IDs the gateway hands out. Pick another.", where, client.ID)
		}

		seen[client.ID] = true

		if len(client.Redirects) == 0 {
			found.addf("Give %s at least one address under `redirects`.", where)
		}

		for _, redirect := range client.Redirects {
			if !redirectAddress(redirect) {
				found.addf("%s has the redirect address %q. It has to be HTTPS, HTTP on `localhost` or `127.0.0.1`, or the scheme of an app, and have no fragment.", where, redirect)
			}
		}
	}
}

func (config *Config) checkMCPServer(found *problems, key string, server MCPServer) {
	where := fmt.Sprintf("`mcp.servers.%s`", key)

	if !serverKey.MatchString(key) {
		found.addf("Rename %s: a key has 1 to 16 characters of `a-z`, `0-9` and `-`, and doesn't start with `-`.", where)
	}

	address, parseErr := url.Parse(server.URL)

	switch {
	case parseErr != nil || address.Host == "" || address.User != nil || address.Fragment != "":
		found.addf("Set %s.url to the server's MCP address, without a user or a fragment.", where)
	case address.Scheme != schemeHTTPS && (address.Scheme != "http" || !config.Development && !server.Private):
		found.addf("Use https in %s.url. Plain http is only for `private: true` and for `development`.", where)
	}

	if server.Transport != "" && server.Transport != MCPTransportHTTP && server.Transport != MCPTransportSSE {
		found.addf("Set %s.transport to `http` for Streamable HTTP or to `sse` for the older transport with a stream, or remove it. The gateway starts no programs, so there is no `stdio`.", where)
	}

	config.checkMCPAuth(found, where, server)

	switch {
	case server.Tools != "" && server.Tools != MCPToolsPinned && server.Tools != MCPToolsOpen:
		found.addf("Set %s.tools to `pinned` or `open`, or remove it.", where)
	case server.PinsTools() && config.Store.Postgres.Address == "":
		// Approvals are kept in the database. Without one nothing could
		// ever be approved, and the server would have no tools.
		found.addf("Set `store.postgres.address`, or set %s.tools to `open`: the approved tools of a server are kept in the database.", where)
	}

	if server.Timeout < 0 {
		found.addf("Set %s.timeout above 0, or remove it.", where)
	}
}

// schemeHTTPS is what addresses outside of development have to use.
const schemeHTTPS = "https"

// checkMCPAuth checks how the gateway signs in to a server.
func (config *Config) checkMCPAuth(found *problems, where string, server MCPServer) {
	switch server.Auth {
	case "", MCPAuthNone:
		if server.Credential != "" {
			found.addf("Set %s.auth to `service`, or remove its `credential`: with `none` nothing is sent.", where)
		}
	case MCPAuthService:
		if server.Credential == "" {
			found.addf("Set %s.credential to a reference to the secret, such as `gcp-sm://name`.", where)
		}
	case MCPAuthUser:
		config.checkMCPSignIn(found, where, server)
	case MCPAuthSigned:
		if server.Credential != "" {
			found.addf("Remove %s.credential: with `auth: signed` the gateway signs with a key of its own.", where)
		}
	case MCPAuthExchange:
		config.checkMCPExchange(found, where, server)
	default:
		found.addf("Set %s.auth to `none`, `service`, `user`, `signed` or `exchange`.", where)
	}

	if server.Auth != MCPAuthUser && !reflect.DeepEqual(server.OAuth, MCPOAuth{}) {
		found.addf("Set %s.auth to `user`, or remove its `oauth`: only a person's own sign-in uses it.", where)
	}

	if server.Auth != MCPAuthSigned && server.Signed != (MCPSigned{}) {
		found.addf("Set %s.auth to `signed`, or remove its `signed`.", where)
	}

	if server.Auth != MCPAuthExchange && server.Exchange != (MCPExchange{}) {
		found.addf("Set %s.auth to `exchange`, or remove its `exchange`.", where)
	}
}

// checkMCPExchange checks a server that gets a token exchanged for the
// person's own.
func (config *Config) checkMCPExchange(found *problems, where string, server MCPServer) {
	exchange := server.Exchange

	if server.Credential != "" {
		found.addf("Remove %s.credential: with `auth: exchange` the token comes from the authorization server.", where)
	}

	address, parseErr := url.Parse(exchange.TokenURL)
	if parseErr != nil || address.Host == "" || address.Scheme != schemeHTTPS && (address.Scheme != "http" || !config.Development) {
		found.addf("Set %s.exchange.tokenUrl to the token endpoint of the authorization server, with https.", where)
	}

	if exchange.ClientAssertion != "" && exchange.ClientSecret != "" {
		found.addf("Set one of %s.exchange.clientAssertion and clientSecret, not both.", where)
	}

	checkMCPFlow(found, where, exchange)
}

// checkMCPFlow checks that an exchange has what its flow needs.
func checkMCPFlow(found *problems, where string, exchange MCPExchange) {
	switch exchange.Flow {
	case "", MCPFlowTokenExchange:
		if exchange.Audience == "" && exchange.Resource == "" && exchange.Scope == "" {
			found.addf("Set %s.exchange.audience, resource or scope: the authorization server has to know what the token is for.", where)
		}
	case MCPFlowOnBehalfOf:
		if exchange.ClientID == "" || exchange.Scope == "" || (exchange.ClientAssertion == "" && exchange.ClientSecret == "") {
			found.addf("Set %s.exchange.clientId, scope, and clientAssertion or clientSecret: Entra's on-behalf-of flow needs all three.", where)
		}

		if exchange.Audience != "" || exchange.Resource != "" {
			found.addf("Remove %s.exchange.audience and resource: Entra's on-behalf-of flow names the server by its scope.", where)
		}
	default:
		found.addf("Set %s.exchange.flow to `token-exchange` or `on-behalf-of`.", where)
	}
}

// checkMCPSignIn checks a server people sign in to themselves.
func (config *Config) checkMCPSignIn(found *problems, where string, server MCPServer) {
	if server.Credential != "" {
		found.addf("Remove %s.credential: with `auth: user` every person brings their own sign-in.", where)
	}

	if config.MCP.Vault.Active == "" {
		found.addf("Set `mcp.vault`: %s keeps people's tokens, and they are sealed with its keys. Create a key with `openssl rand -base64 32`.", where)
	}

	if server.OAuth.ClientSecret != "" && server.OAuth.ClientID == "" {
		found.addf("Set %s.oauth.clientId: a secret belongs to a client.", where)
	}

	if server.OAuth.MetadataURL == "" {
		return
	}

	address, parseErr := url.Parse(server.OAuth.MetadataURL)
	if parseErr != nil || address.Host == "" || address.Scheme != schemeHTTPS && !config.Development && !server.Private {
		found.addf("Set %s.oauth.metadataUrl to the https address of the authorization server's metadata document.", where)
	}
}

func (config *Config) hasModel(name string) bool {
	return slices.ContainsFunc(config.Models, func(model Model) bool { return model.Name == name })
}

func checkPatterns(found *problems, where string, patterns []string) {
	for _, pattern := range patterns {
		if !match.Valid(pattern) {
			found.addf("The pattern %q in %s is malformed.", pattern, where)
		}
	}
}

// complete reports whether every price the model needs is set. Only Claude
// charges for writing to the cache. Elsewhere those tokens, if a provider
// ever reports some, cost as much as new input.
func (price Price) complete(cacheWrites bool) bool {
	if price.Free {
		return true
	}

	if !price.Rates.complete(cacheWrites) {
		return false
	}

	return !slices.ContainsFunc(price.Tiers, func(tier Tier) bool {
		return !tier.complete(cacheWrites) || tier.AboveInputTokens <= 0
	})
}

func (rates Rates) complete(cacheWrites bool) bool {
	needed := []*float64{rates.Input, rates.Output}
	if cacheWrites {
		needed = append(needed, rates.CacheRead, rates.CacheWrite, rates.CacheWrite1h)
	}

	negative := func(rate *float64) bool { return rate != nil && *rate < 0 }
	if slices.ContainsFunc([]*float64{rates.CacheRead, rates.CacheWrite, rates.CacheWrite1h}, negative) {
		return false
	}

	return !slices.ContainsFunc(needed, func(rate *float64) bool { return rate == nil || *rate < 0 })
}
