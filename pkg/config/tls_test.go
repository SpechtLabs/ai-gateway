package config_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// Certificate authorities and a server name only mean something on a
// connection that checks certificates. Settings that look checked and
// aren't are refused.
func TestTLSSettings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		redis    config.Redis
		postgres config.Postgres
		// want is a part of the problem. Empty means that neither Redis's
		// nor Postgres's TLS settings are a problem.
		want string
	}{
		{name: "Redis without TLS", redis: config.Redis{Address: "redis:6379"}},
		{name: "Redis with the authorities of the system", redis: config.Redis{Address: "redis:6379", TLS: true}},
		{name: "Redis with authorities of its own", redis: config.Redis{Address: "10.0.0.3:6378", TLS: true, CA: "file:///etc/aigw/redis-ca.pem", ServerName: "redis.internal"}},
		{name: "Redis authorities without TLS", redis: config.Redis{Address: "10.0.0.3:6379", CA: "file:///etc/aigw/redis-ca.pem"}, want: "Set `state.redis.tls` to true, or remove `state.redis.ca` and `state.redis.serverName`"},
		{name: "Redis server name without TLS", redis: config.Redis{Address: "10.0.0.3:6379", ServerName: "redis.internal"}, want: "Set `state.redis.tls` to true"},

		{name: "Postgres with the authorities of the system", postgres: config.Postgres{Address: "db:5432", TLS: "verify-full"}},
		{name: "Postgres with authorities of its own", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "verify-ca", CA: "file:///etc/aigw/server-ca.pem"}},
		{name: "Postgres with a name", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "verify-full", CA: "gcp-sm://project/ca", ServerName: "db.example.internal"}},
		{name: "Postgres authorities that nothing checks", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "require", CA: "file:///etc/aigw/server-ca.pem"}, want: "Set `store.postgres.tls` to `verify-ca` or `verify-full`, or remove `store.postgres.ca`"},
		{name: "Postgres authorities without TLS", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "disable", CA: "file:///etc/aigw/server-ca.pem"}, want: "or remove `store.postgres.ca`"},
		{name: "Postgres name that nothing checks", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "verify-ca", ServerName: "db.example.internal"}, want: "Set `store.postgres.tls` to `verify-full`, or remove `store.postgres.serverName`"},
		{name: "Postgres with a mode nobody knows", postgres: config.Postgres{Address: "10.0.0.5:5432", TLS: "prefer"}, want: "Set `store.postgres.tls` to one of"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if tc.postgres.Address == "" {
				tc.postgres.TLS = "verify-full"
			}

			settings := &config.Config{State: config.State{Redis: tc.redis}, Store: config.Store{Postgres: tc.postgres}}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			mentions := strings.Contains(problems, "`state.redis.tls`") || strings.Contains(problems, "`store.postgres.tls`")
			if mentions != (tc.want != "") || !strings.Contains(problems, tc.want) {
				t.Errorf("problems = %s\nwant %q", problems, tc.want)
			}
		})
	}
}
