package adminapi

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

type documented struct {
	Paths map[string]map[string]struct {
		OperationID string `yaml:"operationId"`
		Parameters  []struct {
			Ref string `yaml:"$ref"`
		} `yaml:"parameters"`
		Responses map[string]any `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]schema `yaml:"schemas"`
	} `yaml:"components"`
}

type schema struct {
	Properties map[string]any `yaml:"properties"`
	Required   []string       `yaml:"required"`
	AllOf      []schema       `yaml:"allOf"`
}

func readDocument(t *testing.T) documented {
	t.Helper()

	content, readErr := os.ReadFile("../../api/schema/openapi.yaml")
	if readErr != nil {
		t.Fatal(readErr)
	}

	var document documented
	if parseErr := yaml.Unmarshal(content, &document); parseErr != nil {
		t.Fatal(parseErr)
	}

	return document
}

func TestRoutesAreDocumented(t *testing.T) {
	t.Parallel()

	document := readDocument(t)

	routes := newWorld().handler.routes()
	described, served := make([]string, 0, len(routes)), make([]string, 0, len(routes))

	for path, methods := range document.Paths {
		for method := range methods {
			described = append(described, strings.ToUpper(method)+" "+path)
		}
	}

	for _, route := range routes {
		served = append(served, route.pattern)
		method, path, _ := strings.Cut(route.pattern, " ")
		operation := document.Paths[path][strings.ToLower(method)]

		hasCSRF := slices.ContainsFunc(operation.Parameters, func(parameter struct {
			Ref string `yaml:"$ref"`
		}) bool {
			return strings.HasSuffix(parameter.Ref, "/CSRF")
		})
		if hasCSRF != route.changes {
			t.Errorf("%s: the CSRF header is documented: %t, needed: %t", route.pattern, hasCSRF, route.changes)
		}

		if _, documentsRefusal := operation.Responses["403"]; route.need != roleUser && !documentsRefusal {
			t.Errorf("%s: the status 403 isn't documented", route.pattern)
		}
	}

	slices.Sort(described)
	slices.Sort(served)

	if !slices.Equal(described, served) {
		t.Errorf("documented: %v\nserved: %v", described, served)
	}
}

// fieldsOf returns the JSON names of a type, and which always appear.
func fieldsOf(kind reflect.Type) (all, required []string) {
	for field := range kind.Fields() {
		if field.Anonymous {
			continue
		}

		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		all = append(all, name)

		if !strings.Contains(options, "omitempty") {
			required = append(required, name)
		}
	}

	slices.Sort(all)
	slices.Sort(required)

	return all, required
}

func TestSchemasMatchTypes(t *testing.T) {
	t.Parallel()

	schemas := readDocument(t).Components.Schemas
	types := []any{
		v1alpha1.Usage{}, v1alpha1.UsageEvent{}, v1alpha1.Finding{}, v1alpha1.UsageEventList{}, v1alpha1.UsageSummaryRow{}, v1alpha1.UsageSummary{},
		v1alpha1.Session{}, v1alpha1.SessionList{}, v1alpha1.SessionDetail{}, v1alpha1.Me{}, v1alpha1.Budget{}, v1alpha1.BudgetList{},
		v1alpha1.Grant{}, v1alpha1.GrantList{}, v1alpha1.User{}, v1alpha1.UserList{}, v1alpha1.GroupReference{}, v1alpha1.Group{}, v1alpha1.GroupMember{}, v1alpha1.GroupDetail{}, v1alpha1.GroupList{}, v1alpha1.Upstream{}, v1alpha1.SkippedModel{}, v1alpha1.Pool{},
		v1alpha1.UpstreamList{}, v1alpha1.AuditEntry{}, v1alpha1.AuditList{}, v1alpha1.Model{}, v1alpha1.ModelList{}, v1alpha1.Config{},
		v1alpha1.ShadowRun{}, v1alpha1.ShadowDifference{}, v1alpha1.ShadowReport{}, v1alpha1.ShadowReportList{}, v1alpha1.Error{},
		v1alpha1.Attempt{}, v1alpha1.HealthReport{}, v1alpha1.HealthBucket{}, v1alpha1.SideCounts{}, v1alpha1.KindCounts{}, v1alpha1.Failover{}, v1alpha1.Break{}, v1alpha1.Refusal{},
		v1alpha1.DecisionReason{}, v1alpha1.DecisionCandidate{}, v1alpha1.DecisionAttempt{}, v1alpha1.DecisionBudget{}, v1alpha1.Decision{}, v1alpha1.StoredBody{}, v1alpha1.StoredContent{}, v1alpha1.ContentStorage{}, v1alpha1.RefusedRequest{}, v1alpha1.RefusedRequestList{},
		v1alpha1.ToolServer{}, v1alpha1.ToolServerList{}, v1alpha1.ToolConnectionStart{}, v1alpha1.ToolConnectionEnd{},
		v1alpha1.ToolReview{}, v1alpha1.SkippedTool{}, v1alpha1.ReviewedTool{}, v1alpha1.ToolDefinition{}, v1alpha1.ToolApproval{}, v1alpha1.ToolApprovalItem{}, v1alpha1.ToolApprovalResult{}, v1alpha1.ToolRevocation{},
	}

	for _, value := range types {
		kind := reflect.TypeOf(value)

		described, known := schemas[kind.Name()]
		if !known {
			t.Errorf("%s has no schema", kind.Name())

			continue
		}

		for _, part := range described.AllOf {
			if part.Properties != nil {
				described = part
			}
		}

		all, required := fieldsOf(kind)
		properties := slices.Sorted(maps.Keys(described.Properties))
		slices.Sort(described.Required)

		if !slices.Equal(all, properties) || fmt.Sprint(required) != fmt.Sprint(described.Required) {
			t.Errorf("%s has the fields %v (required %v), the document %v (required %v)", kind.Name(), all, required, properties, described.Required)
		}
	}
}
