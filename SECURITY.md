# Security policy

ai-gateway sees the prompts of a whole company and holds the logins to its AI providers, so vulnerability reports come before everything else.

## Supported versions

Only the latest release receives security fixes.
Upgrade before you report, in case the problem is already fixed.

## Report a vulnerability

Report vulnerabilities privately through [GitHub security advisories](https://github.com/SpechtLabs/ai-gateway/security/advisories/new).
Don't open a public issue for them.

Include:

- the version (`aigw version`) and how you run it,
- what an attacker can do and what they need for it,
- steps that reproduce the problem, if possible against the local stack.

Remove real tokens, prompts and account IDs from everything you send.

Once a fix is released, the advisory is published and credits you, unless you ask to stay anonymous.

## Scope

In scope:

- a request that reaches a provider although a retention, residency, access or policy rule forbids it,
- spend that no budget sees,
- accepting a token the gateway should refuse, or acting for another user,
- prompts, answers, tool arguments or secrets in logs, traces, errors or the database,
- reading another user's usage, or sealed content of another user,
- the Terraform and Kubernetes files in `deploy/`, if they grant more than they say,
- the release pipeline and its artifacts.

Out of scope:

- `aigw-mock` and the local stack: the mock signs a token for anyone by design, and must not be reachable from other machines,
- a faked client name or version, because headers are the client's own claim,
- vulnerabilities in the providers' services.

## Verify a release

Every release has a `checksums.txt` and a keyless [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) signature for it.
Verify the signature, then the archive against its checksum:

```bash
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity https://github.com/SpechtLabs/ai-gateway/.github/workflows/release.yaml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

The container image is signed the same way:

```bash
cosign verify \
  --certificate-identity https://github.com/SpechtLabs/ai-gateway/.github/workflows/release.yaml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  ghcr.io/spechtlabs/ai-gateway:<tag>
```
