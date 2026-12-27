---
title: Sign in without a browser or a keychain
icon: mdi:console
---

Over SSH, in a container or on a build server, no browser can come back to `aigw`, and often there is no keychain to keep the session in.
This guide signs you in on such a machine.

You need `aigw` on the machine, the address of your gateway, and a phone or another computer with a browser.

## Sign in with a code

1. Run the login with `--device`:

   ```console
   $ aigw login https://ai.example.com --device
   To sign in, open this address on your phone or another computer:

     https://login.example.com/device

   and type this code there:

     ABCD-EFGH

   This address has the code in it already:

     https://login.example.com/device?user_code=ABCD-EFGH

   The code works for 10 minutes. Waiting for you to finish there. Ctrl-C stops.
   ```

1. Open the address on the other device, sign in with your company account and type the code.

1. Go back to the terminal, which has gone on by itself:

   ```console
   You are signed in as eva@example.com.
   Run `aigw setup` to connect your coding agents to https://ai.example.com.
   ```

Your identity provider says how long the code works.

## If your identity provider has no sign-in with a code

`--device` needs an identity provider that offers the device code flow, and an app there that allows it.
If yours doesn't, `aigw login` says so:

```text
Error: Your identity provider, https://login.example.com, has no sign-in with a code.
  - Use `aigw login --no-browser`: it prints an address to open on another machine, and takes the address that browser ends on.
  - Or sign in on a machine with a browser.
```

1. Run `aigw login https://ai.example.com --no-browser`. It prints an address.
1. Open that address in a browser on another machine and sign in. The browser then goes to `http://localhost:8765/callback`, a page that can't load on that machine.
1. Copy the address from the browser's address bar, paste it into the terminal and press Enter.

Pass one of the two flags, not both.

## Check where the session is kept

macOS, Windows and a Linux desktop keep the session in their keychain, which encrypts it and unlocks with your login.
A server, a container and a runner of a pipeline have no keychain.
There, and only there, `aigw login` keeps the session in a file and tells you so:

```text
This machine has no keychain, so your session is kept in /home/eva/.local/state/aigw/session.json, which only you can read.
Whoever gets that file can use the gateway as you. `aigw logout` deletes it.
```

`aigw status` names the file while it is in use:

```console
$ aigw status
Sign-in      signed in as eva@example.com, kept in /home/eva/.local/state/aigw/session.json for lack of a keychain
...
```

To keep the file elsewhere, set `XDG_STATE_HOME` before you sign in; the file is `aigw/session.json` below it.

## Decide whether the file is acceptable

The file has the mode `0600` in a directory with `0700`, so other users of the machine can't read it, but nothing encrypts it: root, a backup of your home directory, and anyone who copies the disk can.
The session in it is a refresh token, which works until your company ends the session or you run `aigw logout`.

- On a shared machine, run `aigw logout` when you are done.
- For a pipeline, don't use a person's session. A pipeline sends a token of its own, which its platform issues, and the commands of `aigw` that ask the gateway, such as `aigw usage get`, take that token from the variable `AIGW_TOKEN`.

`aigw` never uses the file where a keychain answers, and refuses a file that others can read.

## Connect an MCP server from the same machine

A server that wants your own account opens a sign-in page as well.
`aigw mcp connect <server> --no-browser` prints the address without opening a browser: open it on another machine and finish there.
[Use MCP servers through the gateway](mcp.md#connect-your-own-account) has the rest.

Then go on with `aigw setup`, as in [Connect your coding agents](connect.md#sign-in-and-set-up).
