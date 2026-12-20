package postgres_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// seedPeople makes a gateway of the size the first deployment has: 3,100
// people who sent a request, 3,100 the identity provider sent, of whom 500
// never sent one, 300 groups with 15,500 memberships, and 40 roles in tokens.
const seedPeople = `
INSERT INTO directory_groups (id, created_at, changed_at, external_id, display_name)
SELECT gen_random_uuid(), now(), now(), 'group-object-' || n, 'Group ' || n FROM generate_series(1, 300) AS n;

INSERT INTO users (id, name, groups, first_seen, last_seen)
SELECT 'entra:object-' || n, 'person' || n || '@example.com',
       ARRAY['role.' || (n % 40), 'role.' || ((n * 7) % 40), 'Group ' || (n % 300 + 1), 'group-object-' || (n % 300 + 1)], now(), now()
FROM generate_series(1, 3100) AS n;

INSERT INTO directory_users (id, created_at, changed_at, external_id, user_name, email, display_name, user_id)
SELECT gen_random_uuid(), now(), now(), 'object-' || n, 'person' || n || '@example.com', 'person' || n || '@example.com', 'Person ' || n,
       CASE WHEN n <= 2600 THEN 'entra:object-' || n ELSE '' END
FROM generate_series(1, 2600) AS n
UNION ALL
SELECT gen_random_uuid(), now(), now(), 'object-' || n, 'person' || n || '@example.com', '', 'Person ' || n, ''
FROM generate_series(3101, 3600) AS n;

INSERT INTO directory_members (group_id, member, added_at)
SELECT g.id, u.id, now()
FROM (SELECT id, row_number() OVER (ORDER BY id) AS place FROM directory_users) AS u
JOIN generate_series(0, 4) AS k ON true
JOIN (SELECT id, row_number() OVER (ORDER BY id) AS place FROM directory_groups) AS g ON g.place = (u.place * 7 + k * 61) % 300 + 1
ON CONFLICT DO NOTHING;

ANALYZE;`

// maxWork is how many rows one step of a plan may read in all. The largest
// table here has 15,500 rows, so a step beyond this reads a table once for
// every row of another one.
const maxWork = 100_000

// step is a node of a plan as EXPLAIN writes it.
type step struct {
	Kind     string  `json:"Node Type"`
	Relation string  `json:"Relation Name"`
	Loops    float64 `json:"Actual Loops"`
	Rows     float64 `json:"Actual Rows"`
	Filtered float64 `json:"Rows Removed by Filter"`
	Joined   float64 `json:"Rows Removed by Join Filter"`
	Plans    []step  `json:"Plans"`
}

// heaviest returns the step of a plan that read the most rows.
func heaviest(plan step) (step, float64) {
	worst, most := plan, plan.Loops*(plan.Rows+plan.Filtered+plan.Joined)

	for _, child := range plan.Plans {
		if found, work := heaviest(child); work > most {
			worst, most = found, work
		}
	}

	return worst, most
}

// What the admin API asks about people and groups reads every table a few
// times at most, at the size of a company. Each of these read one table
// once for every row of another before: a list of users took a second.
func TestPeopleQuestionsAtScale(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	connection := postgrestest.Connect(t, settings)
	if _, seedErr := connection.Exec(t.Context(), seedPeople); seedErr != nil {
		t.Fatal(seedErr)
	}

	var unlinked string
	if findErr := connection.QueryRow(t.Context(), `SELECT id::text FROM directory_users WHERE user_id = '' ORDER BY id LIMIT 1`).Scan(&unlinked); findErr != nil {
		t.Fatal(findErr)
	}

	for _, question := range postgres.PeopleQuestions(time.Now(), unlinked) {
		t.Run(question.Name, func(t *testing.T) {
			var written []byte

			explainErr := connection.QueryRow(t.Context(), `EXPLAIN (ANALYZE, FORMAT JSON) `+question.SQL, question.Arguments...).Scan(&written)
			if explainErr != nil {
				t.Fatal(explainErr)
			}

			var plans []struct {
				Plan step `json:"Plan"`
			}

			if decodeErr := json.Unmarshal(written, &plans); decodeErr != nil || len(plans) != 1 {
				t.Fatalf("the plan %s can't be read: %v", written, decodeErr)
			}

			if worst, work := heaviest(plans[0].Plan); work > maxWork {
				t.Errorf("the step %s on %q read %.0f rows in %.0f loops, more than %d:\n%s", worst.Kind, worst.Relation, work, worst.Loops, maxWork, written)
			}
		})
	}

	// The answers are those of the methods, which the plans only stand for.
	list, listErr := database.Users(t.Context(), store.UserFilter{Now: time.Now()})
	groups, groupsErr := database.Groups(t.Context())

	if listErr != nil || groupsErr != nil || len(list.Items) != 50 || list.NextPage == "" || len(groups) != 340 {
		t.Errorf("%d users on the first page, %d groups, %v, %v", len(list.Items), len(groups), listErr, groupsErr)
	}

	never, neverErr := database.User(t.Context(), "scim:"+unlinked, time.Now())
	if neverErr != nil || never.Source != "scim" || len(never.ProvisionedGroups) != 5 {
		t.Errorf("user = %+v, %v", never, neverErr)
	}
}
