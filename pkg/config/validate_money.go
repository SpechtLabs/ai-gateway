package config

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func (config *Config) checkBudgets(found *problems) {
	names := map[string]bool{}

	for index, budget := range config.Budgets {
		if budget.Name == "" || strings.ContainsAny(budget.Name, ":, ") {
			found.addf("Give budget %d a `name` without spaces, commas or colons.", index+1)
		}

		if names[budget.Name] {
			found.addf("Budget %q is listed twice. Keep one.", budget.Name)
		}

		names[budget.Name] = true

		config.checkBudget(found, budget)
	}

	for index, alert := range config.SpendAlerts {
		if !slices.Contains([]string{"day", "week", "month"}, alert.Every) || alert.AlertAt < alert.WarnAt {
			found.addf("Give spend alert %d `every: day`, `week` or `month`, and `alertAt` of at least `warnAt`.", index+1)
		}
	}
}

func (config *Config) checkBudget(found *problems, budget Budget) {
	if _, known := config.ModelGroups[budget.Models]; budget.Models != "" && !known {
		found.addf("Budget %q counts the model group %q, which is not in `modelGroups`.", budget.Name, budget.Models)
	}

	if budget.Default == nil && len(budget.Limits) == 0 {
		found.addf("Budget %q limits nobody. Set `default` or `limits`.", budget.Name)
	}

	for _, limit := range budget.Limits {
		if (limit.Group == "") == (limit.User == "") {
			found.addf("Give every entry in `limits` of budget %q either a `group` or a `user`.", budget.Name)
		}
	}

	checkWindow(found, budget)
}

func checkWindow(found *problems, budget Budget) {
	where := fmt.Sprintf("the window of budget %q", budget.Name)

	switch budget.Window.Type {
	case WindowSession:
		if budget.Window.Duration < time.Minute {
			found.addf("Set `duration` in %s, for example `5h`.", where)
		}
	case WindowFixed:
		if !slices.Contains([]string{"hour", "day", "week", "month"}, budget.Window.Every) {
			found.addf("Set `every` in %s to `hour`, `day`, `week` or `month`.", where)
		}

		if _, known := Weekday(budget.Window.Start); budget.Window.Start != "" && !known {
			found.addf("Set `start` in %s to a weekday, not %q.", where, budget.Window.Start)
		}

		if _, loadErr := time.LoadLocation(budget.Window.Timezone); loadErr != nil {
			found.addf("The timezone %q in %s doesn't exist. Use a name such as `Europe/Berlin`.", budget.Window.Timezone, where)
		}
	default:
		found.addf("Set `type` in %s to `fixed` or `session`.", where)
	}
}

// Weekday returns the day with the English name.
func Weekday(name string) (time.Weekday, bool) {
	for day := time.Sunday; day <= time.Saturday; day++ {
		if strings.EqualFold(day.String(), name) {
			return day, true
		}
	}

	return time.Monday, false
}

// checkServices checks the smaller sections.
func (config *Config) checkServices(found *problems) {
	oneOf := func(key, value string, allowed ...string) {
		if !slices.Contains(allowed, value) {
			found.addf("Set `%s` to one of `%s`, not %q.", key, strings.Join(allowed, "`, `"), value)
		}
	}

	oneOf("secrets.mode", config.Secrets.Mode, SecretsOff, SecretsFlag, SecretsEnforce)
	oneOf("telemetry.content", config.Telemetry.Content, ContentNone, ContentRedacted, ContentFull)
	oneOf("store.content", config.Store.Content, "", ContentNone, ContentRedacted, ContentFull)
	config.checkStoredContent(found)
	oneOf("webSearch.provider", config.WebSearch.Provider, "", "agentcore", "mock")
	oneOf("webSearch.retention", config.WebSearch.Retention, RetentionNone, RetentionAny)
	oneOf("store.postgres.tls", config.Store.Postgres.TLS, "disable", "require", "verify-ca", "verify-full")
	oneOf("auth.users.create", config.Auth.Users.Create, "", "signIn", "provisioned")
	oneOf("scim.members", config.SCIM.Members, "", "lenient", "strict")
	if support := config.Admin.Support.URL; support != "" && !strings.HasPrefix(support, "https://") && !strings.HasPrefix(support, "mailto:") {
		found.addf("Set `admin.support.url` to an `https://` or a `mailto:` address, not %q.", support)
	}

	oneOf("store.postgres.migrate", string(config.Store.Postgres.Migrate), "", string(MigrateJob), string(MigrateAuto))

	if config.WebSearch.Provider != "" && config.WebSearch.Gateway == "" {
		found.addf("Set `webSearch.gateway` to the address of the search service.")
	}

	if config.WebSearch.Provider == "mock" && !config.Development {
		found.addf("Remove `webSearch.provider: mock`. It only works with `development: true`.")
	}

	config.checkSealing(found)

	if config.Auth.Login.Issuer != "" && config.IssuerURL(config.SignIn().Issuer) == "" {
		found.addf("`auth.login.issuer` names %q, which is not in `auth.issuers`.", config.Auth.Login.Issuer)
	}

	config.checkClientLogin(found)
}

// maxStoredContent bounds `store.maxContentBytes`. Content waits in Redis
// for a worker, and Redis has to hold it.
const maxStoredContent = 4 << 20

// checkStoredContent refuses a store of prompts and answers that nobody
// could account for.
func (config *Config) checkStoredContent(found *problems) {
	// Records of refused requests are kept whatever `store.content` says,
	// and a worker only deletes them by this time.
	if config.Store.KeepRefusals <= 0 {
		found.addf("Set `store.keepRefusals` to a duration above zero, such as `720h`, or leave it out for 30 days: with zero a worker would never delete a record of a refused request.")
	}

	if !config.Store.StoresContent() {
		return
	}

	if config.Store.Content == ContentFull && len(config.Auth.ContentReaders) == 0 {
		found.addf("Set `auth.contentReaders`, or set `store.content` to `none`: with `full` the gateway keeps every prompt and answer, and without readers it would keep them for nobody.")
	}

	if len(config.Sealing.Keys) == 0 {
		found.addf("Set `sealing.keys` and `sealing.active`, or set `store.content` to `none`: stored content is sealed before it leaves a replica, and without a key nothing would be kept.")
	}

	if config.Store.KeepContent <= 0 {
		found.addf("Set `store.keepContent` to a duration above zero, such as `72h`: stored content has to end.")
	}

	if config.Store.MaxContentBytes <= 0 || config.Store.MaxContentBytes > maxStoredContent {
		found.addf("Set `store.maxContentBytes` between 1 and %d.", maxStoredContent)
	}
}

func (config *Config) checkSealing(found *problems) {
	active := false

	for _, key := range config.Sealing.Keys {
		if key.ID == "" || key.Secret == "" {
			found.addf("Give every key in `sealing.keys` an `id` and a `secret`.")
		}

		active = active || key.ID == config.Sealing.Active
	}

	if len(config.Sealing.Keys) > 0 && !active {
		found.addf("`sealing.active` names %q, which is not in `sealing.keys`.", config.Sealing.Active)
	}

	if len(config.Sealing.Keys) > 0 || config.Development {
		return
	}

	for _, route := range config.Routes {
		if len(route.Upstreams) > 1 {
			found.addf("Add a key to `sealing.keys`. Routes with more than one upstream need it, because providers can't read each other's encrypted content.")

			return
		}
	}
}

func (config *Config) checkClientLogin(found *problems) {
	app := config.Auth.CLI
	if app.Issuer != "" && config.IssuerURL(config.ClientSignIn().Issuer) == "" {
		found.addf("`auth.cli.issuer` names %q, which is not in `auth.issuers`.", app.Issuer)
	}

	if app.Token != "" && app.Token != "access" && app.Token != "id" {
		found.addf("`auth.cli.token` is %q. Use `access` or `id`.", app.Token)
	}
}
