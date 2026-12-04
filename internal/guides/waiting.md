# Waiting

    octoguard wait pr|issue|run <ref> --until <condition> [--since T] [--timeout 8m]

pr: `checks-done|checks-green|review|comment|merged|closed|changed`; issue:
`comment|closed|labeled|changed`; run: `done` (the default).

The JSON has `status`: `met`, `failed` (can no longer be met, e.g. a red check
for `checks-green`), `feedback` or `pending`, plus `changes`, `since`, `state`.
`feedback`: a pr wait on `checks-*`, `merged` or `closed` ends as soon as someone
reviews (approve, request changes, comment) or comments (not bots). Read it with
`octoguard get reviews <ref>` and act now, without waiting for CI.

Reviews and comments made after `--since` (RFC3339 or a duration ago, `15m`) count
as new even if they predate the wait; by default, after the wait started. After a
push: `wait pr <ref> --until checks-green --since <push time>`.

`changed` also fires when `mergeable_state` changes (`blocked` -> `clean`): read
`state` and decide. `checks-*` need at least one check; without CI use `changed`.

`pending` (exit 3, not an error): `--timeout` expired. Run it again with
`--since <since>` from its output: nothing that came in between is lost. The 8m
default stays under the 10-minute limit of agent shell tools. Without the daemon,
`wait` polls in-process no faster than every 60s.
