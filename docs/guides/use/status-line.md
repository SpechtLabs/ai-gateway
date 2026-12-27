---
title: Show your budget in the status line
icon: mdi:cash-clock
---

This guide puts what you have spent of your budget, and when it starts over, into the status line of Claude Code.

You need to be signed in with `aigw login`, as in [Connect your coding agents](connect.md).

## Print the line

`aigw usage get --output statusline` prints one line: what you spent of the budget that is closest to its limit, and when it starts over.

```console
$ aigw usage get --output statusline
$42.15 of $100.00 weekly, resets in 2d 1h
```

## Add it to Claude Code

1. Find the absolute path of `aigw` with `command -v aigw`.

1. Add this to `~/.claude/settings.json`, with your path, as Claude Code's page on the [status line](https://code.claude.com/docs/en/statusline) describes:

   ```json
   {
     "statusLine": {
       "type": "command",
       "command": "/usr/local/bin/aigw usage get --output statusline",
       "refreshInterval": 60
     }
   }
   ```

1. Start Claude Code again.

Claude Code runs the command after every answer, and with `refreshInterval` every 60 seconds as well, so the time to the reset keeps moving while you read.

## Put it next to something else

Call the command from a script of your own, and name that script in `command`:

```bash
#!/bin/sh
echo "$(git branch --show-current) | $(aigw usage get --output statusline)"
```

## Know what to expect from it

The command asks the gateway at most once in three minutes and keeps the answer in `aigw/statusline.json` below your cache directory, so running it often costs nothing.
The amount in the line can therefore be up to three minutes behind.

While you are signed out or the gateway doesn't answer, it prints nothing and still exits with 0, so the status line is empty and nothing else breaks.
If the line stays empty, run `aigw status`, which says which of the two it is.
