package scim

import (
	"reflect"
	"testing"
)

func TestParsePath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		text  string
		want  path
		valid bool
	}{
		{text: "userName", want: path{attribute: "userName"}, valid: true},
		{text: "name.familyName", want: path{attribute: "name", sub: "familyName"}, valid: true},
		{text: `emails[type eq "work"].value`, want: path{attribute: "emails", sub: "value", filter: []condition{{attribute: "type", value: "work"}}}, valid: true},
		{text: `members[value eq "7f4bc1a3-285e-48ae-8202-5accb43efb0e"]`, want: path{attribute: "members", filter: []condition{{attribute: "value", value: "7f4bc1a3-285e-48ae-8202-5accb43efb0e"}}}, valid: true},
		{text: `members[value eq "a" or value eq "b"]`, want: path{attribute: "members", either: true, filter: []condition{{attribute: "value", value: "a"}, {attribute: "value", value: "b"}}}, valid: true},
		{text: `addresses[type eq "work" and primary eq true].country`, want: path{attribute: "addresses", sub: "country", filter: []condition{{attribute: "type", value: "work"}, {attribute: "primary", value: "true"}}}, valid: true},
		{text: "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:employeeNumber", want: path{schema: schemaEnterprise, attribute: "employeeNumber"}, valid: true},
		{text: "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:manager.value", want: path{schema: schemaEnterprise, attribute: "manager", sub: "value"}, valid: true},
		{text: "urn:ietf:params:scim:schemas:core:2.0:User:userName", want: path{schema: schemaUser, attribute: "userName"}, valid: true},
		{text: schemaEnterprise, want: path{schema: schemaEnterprise}, valid: true},
		{text: "urn:ietf:params:scim:schemas:core:2.0:Group:displayName", want: path{schema: schemaGroup, attribute: "displayName"}, valid: true},
		{text: ""},
		{text: `emails[type eq "work"`},
		{text: `emails[type "work"].value`},
		{text: `emails[type eq "work" and x eq 1 or y eq 2]`},
		{text: `emails[type eq "work"]value`},
		{text: "user name"},
	}

	for _, tc := range cases {
		got, valid := parsePath(tc.text)
		if valid != tc.valid || (valid && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("parsePath(%q) = %+v, %t, want %+v, %t", tc.text, got, valid, tc.want, tc.valid)
		}
	}
}

func TestParseConditions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		text  string
		want  []condition
		valid bool
	}{
		{text: `userName eq "Test_User_00aa00aa-bb11-cc22-dd33-44ee44ee44ee"`, want: []condition{{attribute: "userName", value: "Test_User_00aa00aa-bb11-cc22-dd33-44ee44ee44ee"}}, valid: true},
		{text: `externalId eq jyoung`, want: []condition{{attribute: "externalId", value: "jyoung"}}, valid: true},
		{text: `userName EQ "non-existent user"`, want: []condition{{attribute: "userName", value: "non-existent user"}}, valid: true},
		{text: `displayName eq "a \"quoted\" name"`, want: []condition{{attribute: "displayName", value: `a "quoted" name`}}, valid: true},
		{text: `emails[type eq "work"].value eq "user@example.com"`, want: []condition{{attribute: `emails[type eq "work"].value`, value: "user@example.com"}}, valid: true},
		{text: `userName eq "a" and externalId eq "b"`, want: []condition{{attribute: "userName", value: "a"}, {attribute: "externalId", value: "b"}}, valid: true},
		{text: `userName eq ""`, want: []condition{{attribute: "userName", value: ""}}, valid: true},
		{text: `userName sw "a"`},
		{text: `userName eq`},
		{text: `userName eq "a`},
		{text: `"userName" eq "a"`},
		{text: ``},
	}

	for _, tc := range cases {
		got, _, valid := parseConditions(tc.text)
		if valid != tc.valid || (valid && !reflect.DeepEqual(got, tc.want)) {
			t.Errorf("parseConditions(%q) = %+v, %t, want %+v, %t", tc.text, got, valid, tc.want, tc.valid)
		}
	}
}
