# Requests of Microsoft Entra

These are the request bodies that Microsoft's documentation shows for its provisioning service, copied as published.
`scim_test.go` sends them to the server in the order a provisioning cycle would.

- [Tutorial: develop and plan provisioning for a SCIM endpoint in Microsoft Entra ID](https://learn.microsoft.com/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups), section "SCIM protocol requests and responses": every file without `flag` or `default` in its name.
- [Known issues and resolutions with SCIM 2.0 protocol compliance](https://learn.microsoft.com/entra/identity/app-provisioning/application-provisioning-config-problem-scim-compatibility): the files named `*-default.json` (what Entra sends by itself) and `*-flag.json` (what it sends with the `aadOptscim062020` flag).

None of them was recorded from a real tenant. The IDs in paths are replaced by the test, because the server gives its own.
