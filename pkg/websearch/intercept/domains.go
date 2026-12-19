package intercept

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// domainRule is one entry of a list of domains. It covers subdomains, and
// with a path everything below it.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/server-tools#domain-filtering
type domainRule struct {
	host string
	path *regexp.Regexp
}

func validDomain(entry string) bool {
	host, _, _ := strings.Cut(entry, "/")

	return host != "" && !strings.ContainsAny(entry, ":?# \t\r\n") && !strings.Contains(host, "*")
}

func domainRules(entries []string) []domainRule {
	rules := make([]domainRule, 0, len(entries))

	for _, entry := range entries {
		host, path, _ := strings.Cut(entry, "/")
		rule := domainRule{host: hostOf(host)}

		if path = strings.TrimRight(path, "/*"); path != "" {
			parts := strings.Split(path, "*")
			for index := range parts {
				parts[index] = regexp.QuoteMeta(parts[index])
			}

			rule.path = regexp.MustCompile(`(?s)^/` + strings.Join(parts, ".*") + `(?:/|$)`)
		}

		rules = append(rules, rule)
	}

	return rules
}

func hostOf(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (rule domainRule) covers(address *url.URL) bool {
	host := hostOf(address.Hostname())
	if host != rule.host && !strings.HasSuffix(host, "."+rule.host) {
		return false
	}

	return rule.path == nil || rule.path.MatchString(address.Path)
}

// filter keeps the pages the client wants, up to a limit. With a list, a
// page whose address can't be read is dropped.
func filter(pages []websearch.Result, settings Settings, limit int) []websearch.Result {
	allowed, blocked := domainRules(settings.AllowedDomains), domainRules(settings.BlockedDomains)
	kept := make([]websearch.Result, 0, min(len(pages), limit))

	for _, page := range pages {
		if len(kept) == limit {
			break
		}

		if len(allowed)+len(blocked) > 0 {
			address, parseErr := url.Parse(page.URL)
			if parseErr != nil || address.Host == "" || covered(blocked, address) || (len(allowed) > 0 && !covered(allowed, address)) {
				continue
			}
		}

		kept = append(kept, page)
	}

	return kept
}

func covered(rules []domainRule, address *url.URL) bool {
	for _, rule := range rules {
		if rule.covers(address) {
			return true
		}
	}

	return false
}
