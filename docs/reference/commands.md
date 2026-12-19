---
title: Commands
order: 20
icon: mdi:console
---

`aigw` is one binary for the servers and for people.
`aigw <command> --help` lists the flags and examples.

## Run the gateway

| Command | Does |
|---|---|
| `aigw serve` | Runs the inference API |
| `aigw worker` | Runs the background jobs: ZDR proofs, usage, limits, and the requests of dead replicas |
| `aigw admin` | Serves the web UI and the usage API |
| `aigw migrate` | Brings the database up to date. Run it before a new version starts |

## Sign in

| Command | Does |
|---|---|
| `aigw login <gateway>` | Asks the gateway where to sign in, signs in through the browser, and keeps the session in the keychain of the operating system. `--issuer` and `--client-id` replace what the gateway says |
| `aigw setup [claude-code\|codex]` | Writes the gateway into the settings of Claude Code and Codex. `--print` only shows the result, and `--remove` takes the gateway out again |
| `aigw token` | Prints a token, and renews it first if needed |
| `aigw logout` | Removes the session from the keychain |

## Check the configuration

| Command | Does |
|---|---|
| `aigw config validate` | Reports every problem in the file. With `--online`, it also asks the providers whether each model exists and where it runs |
| `aigw config resolve` | Asks the providers for model names, prices and sizes, and writes the lock file |
| `aigw config diff <old configuration>` | Shows who gains or loses models, and what runs elsewhere |
| `aigw config schema` | Prints a JSON Schema for editors |
| `aigw models get` | Lists the models, where they run and who may use them |
| `aigw models explain <model>` | Shows where every value of a model comes from |
| `aigw policy check`, `test`, `eval` | Type-checks, tests and evaluates [Sigil](https://github.com/spechtlabs/sigil) policies |

## Look at usage

| Command | Does |
|---|---|
| `aigw dashboard get` | Prints the gateway's Grafana dashboard, to import or to provision from a file |
| `aigw usage get [filter]` | Shows your usage, or everyone's with `--everyone` for viewers and admins |
| `aigw usage import` | Charges requests that only a log remembers, after an outage of Redis |

## Compare versions

| Command | Does |
|---|---|
| `aigw shadow start` | Copies requests to a candidate, or compares a directory of policies with the live ones |
| `aigw shadow report` | Shows the differences. `--fail-on-diff` fails if there is one that `--accept` doesn't name |
| `aigw shadow stop` | Stops the run early |

`--output json` works for every command that prints data.
