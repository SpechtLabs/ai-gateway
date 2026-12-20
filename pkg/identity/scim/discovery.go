package scim

import (
	"maps"
	"net/http"
	"strings"
)

func (server *Server) config(request call) (reply, *failure) {
	unsupportedFeature := object{keySupported: false}

	return reply{status: http.StatusOK, body: object{
		keySchemas:         []string{schemaConfig},
		"documentationUri": "https://github.com/spechtlabs/ai-gateway/blob/main/docs/guides/provision-users-and-groups.md",
		"patch":            object{keySupported: true},
		"bulk":             object{keySupported: false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":           object{keySupported: true, "maxResults": 500},
		"changePassword":   unsupportedFeature,
		"sort":             unsupportedFeature,
		"etag":             unsupportedFeature,
		"authenticationSchemes": []object{{
			"type": "oauthbearertoken", keyName: "OAuth Bearer Token", keyDescription: "A bearer token: a static one, one of a trusted issuer, or one from " + TokenPath + ".",
		}},
		keyMeta: object{keyResourceType: "ServiceProviderConfig", keyLocation: request.base() + "/ServiceProviderConfig"},
	}}, nil
}

func resourceTypes(base string) []object {
	return []object{
		{
			keySchemas: []string{schemaType}, "id": typeUser, keyName: typeUser, "endpoint": "/Users", keyDescription: "A person who may use the gateway.",
			"schema": schemaUser, "schemaExtensions": []object{{"schema": schemaEnterprise, keyRequired: false}},
			keyMeta: object{keyResourceType: "ResourceType", keyLocation: base + "/ResourceTypes/User"},
		},
		{
			keySchemas: []string{schemaType}, "id": "Group", keyName: "Group", "endpoint": "/Groups", keyDescription: "A group that rules of the gateway can name.",
			"schema": schemaGroup,
			keyMeta:  object{keyResourceType: "ResourceType", keyLocation: base + "/ResourceTypes/Group"},
		},
	}
}

func (server *Server) resourceTypes(request call) (reply, *failure) {
	return list(resourceTypes(request.base()), 2, 1), nil
}

func (server *Server) resourceType(request call) (reply, *failure) {
	return one(resourceTypes(request.base()), request.request.PathValue("id"))
}

// one returns the resource with an ID out of a few.
func one(resources []object, identifier string) (reply, *failure) {
	for _, resource := range resources {
		if known, _ := resource["id"].(string); strings.EqualFold(known, identifier) {
			return reply{status: http.StatusOK, body: resource}, nil
		}
	}

	return reply{}, refuse(http.StatusNotFound, "", "There is nothing with this ID.")
}

// attribute describes an attribute for /Schemas. The values are in camel
// case, as Microsoft's guide asks.
func attribute(name, kind string, more ...object) object {
	described := object{
		keyName: name, "type": kind, "multiValued": false, keyRequired: false, "caseExact": false,
		keyMutability: "readWrite", "returned": "default", "uniqueness": "none",
	}

	for _, extra := range more {
		maps.Copy(described, extra)
	}

	return described
}

func several(parts ...object) object {
	return object{"multiValued": true, "subAttributes": parts}
}

func schemaDocuments(base string) []object {
	located := func(identifier, name, description string, attributes ...object) object {
		return object{
			keySchemas: []string{schemaSchema}, "id": identifier, keyName: name, keyDescription: description, "attributes": attributes,
			keyMeta: object{keyResourceType: "Schema", keyLocation: base + "/Schemas/" + identifier},
		}
	}

	typed := several(attribute("value", "string"), attribute("type", "string"), attribute("primary", "boolean"))

	return []object{
		located(schemaUser, typeUser, "A person who may use the gateway.",
			attribute("userName", "string", object{keyRequired: true, "uniqueness": "server"}),
			attribute("externalId", "string", object{"caseExact": true}),
			attribute("active", "boolean"),
			attribute("displayName", "string"),
			attribute(keyName, "complex", object{"subAttributes": []object{
				attribute("formatted", "string"), attribute("familyName", "string"), attribute("givenName", "string"),
			}}),
			attribute("emails", "complex", typed),
			attribute("title", "string"),
		),
		located(schemaGroup, "Group", "A group that rules of the gateway can name.",
			attribute("displayName", "string", object{keyRequired: true, "uniqueness": "server"}),
			attribute("externalId", "string", object{"caseExact": true}),
			attribute("members", "complex", several(
				attribute("value", "string", object{keyMutability: "immutable"}),
				attribute("display", "string", object{keyMutability: "readOnly"}),
				attribute("$ref", "reference", object{keyMutability: "immutable", "referenceTypes": []string{typeUser}}),
			)),
		),
		located(schemaEnterprise, "EnterpriseUser", "What an organization knows about a person. The gateway keeps it and doesn't use it.",
			attribute("employeeNumber", "string"), attribute("department", "string"), attribute("organization", "string"),
			attribute("manager", "complex", object{"subAttributes": []object{attribute("value", "string")}}),
		),
	}
}

func (server *Server) schemas(request call) (reply, *failure) {
	return list(schemaDocuments(request.base()), 3, 1), nil
}

func (server *Server) schema(request call) (reply, *failure) {
	return one(schemaDocuments(request.base()), request.request.PathValue("id"))
}
