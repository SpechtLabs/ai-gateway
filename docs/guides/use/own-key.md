---
title: Let a server sign in with its own key
icon: mdi:key-chain
---

A server that has no identity provider near it can still call the gateway without a stored secret on the gateway's side.
It keeps a private key, signs a short token for each request, and the gateway checks the signature with the public key from its configuration.
This guide sets that up for one server.

You need OpenSSL 3 on the server, write access to the gateway's configuration, and `aigw` on your machine for `aigw config validate`.
[Pipelines and services](../../understanding/sign-in.md#machines-that-sign-their-own-tokens) explains when this is the right way and when a platform's own token is better.

## Make a key pair on the server

1. Create an Ed25519 key on the server that will sign, and keep the file readable for its own user only:

   ```bash
   openssl genpkey -algorithm ed25519 -out needle.pem
   chmod 600 needle.pem
   ```

   The private key never leaves this machine.

1. Print the public key in the form the gateway's configuration takes:

   ```bash
   b64() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
   openssl pkey -in needle.pem -pubout -outform DER | tail -c 32 | b64
   ```

   The output has 43 characters and is the `x` of the key.
   It is public, so you can send it to whoever runs the gateway.

## Add the server to the configuration

1. Add an issuer with the key under `auth.issuers`, after the issuer people sign in at:

   ```yaml
   auth:
     issuers:
       - name: company
         issuer: "https://login.example.com"
         audiences: ["<client-id>"]
         userClaim: sub
       - name: needle
         issuer: needle                       # the exact `iss` claim, any text
         audiences: ["https://ai.example.com"]
         userClaim: sub
         groups: [machines]
         maxTokenAge: 10m
         keys:
           - { kty: OKP, crv: Ed25519, kid: needle-2027, x: "<the 43 characters>" }
   ```

   `kid` is a name you choose for this key, and every token has to carry it.
   `maxTokenAge` is required here and at most `1h`: the server writes its own expiry, so this is the limit the gateway sets.

1. Give the group a rule, because nobody gets a model without one.
   In the policy about access:

   ```sigil
   when "machines" in user.groups {
     models(reason: servers_summarize, names: ["claude-haiku-*"])
   }
   ```

   The server is the user `needle:<sub>`, so a budget rule or a row of the limits file can name it like a person.

1. Check the file and roll it out:

   ```console
   $ aigw config validate --config aigw.yaml
   ...
   aigw.yaml is valid: 4 models at 1 upstream.
   ```

   A key with a private part, such as the field `d`, is refused here and when the gateway starts.

## Sign a token

The server signs a JWT with the algorithm `EdDSA` and puts the `kid` into its header.
These claims are required:

| Claim | Value |
|---|---|
| `iss` | The `issuer` of the configuration, here `needle` |
| `aud` | One of the `audiences`, here the gateway's address |
| `sub` | What identifies this server for good. It becomes the user ID `needle:<sub>` |
| `iat` | The time of signing, in seconds. At most a minute ahead of the gateway's clock |
| `exp` | When the token ends, in seconds. Five minutes after `iat` is a good choice |

Every JWT library can do this.
To try it from a shell first:

```bash
b64() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
now=$(date +%s)
header='{"alg":"EdDSA","typ":"JWT","kid":"needle-2027"}'
claims='{"iss":"needle","sub":"needle-server","aud":"https://ai.example.com","iat":'$now',"exp":'$((now + 300))'}'
printf %s "$(printf %s "$header" | b64).$(printf %s "$claims" | b64)" > input.txt
token="$(cat input.txt).$(openssl pkeyutl -sign -inkey needle.pem -rawin -in input.txt | b64)"
```

## Send a request

```bash
curl https://ai.example.com/v1/messages \
  -H "Authorization: Bearer $token" \
  -H "content-type: application/json" \
  -H "anthropic-version: 2023-06-01" \
  -d '{"model":"claude-haiku-5-5","max_tokens":64,"messages":[{"role":"user","content":"Say hello."}]}'
```

An answer with the status 200 means the signature, the claims and the rule all fit.
A 401 says what was wrong with the token, and a 403 that no rule grants the model: `aigw usage explain <request ID>` shows which.

## Replace or remove the key

To replace a key, add the new one next to the old one with another `kid`, let the server sign with the new one, and then delete the old entry.
To lock the server out, delete its key, or the whole issuer, and roll the configuration out.
Its tokens stop working when the gateway has loaded the new file, since nothing of them is kept anywhere else.
