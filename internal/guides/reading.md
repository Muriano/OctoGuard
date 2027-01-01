# Reading

    octoguard get pr|issue|reviews|comments|checks|runs <ref>

Reads go through the daemon (started on demand) and its cache:
- parts younger than `--max-age` (default 30s) are served with no request;
- older parts are revalidated with an ETag: a `304` costs no quota;
- identical reads in flight are joined into one request.

`--fresh` revalidates every part against GitHub, ignoring `--max-age`.
`meta` tells how it was served: `from_cache`, `not_modified`, `via` (rest or
graphql) and `fetched_at`.

`get pr` shows who was asked for a review in `data.pull.requested_reviewers`
and `requested_teams`, and the assignees in `data.pull.assignees`. A reviewer
leaves the first list after reviewing: see `data.reviews`. GitHub leaves out
teams of organizations you are not in; `gh api
repos/<owner>/<repo>/pulls/<N>/requested_reviewers` lists them.

`runs` takes a workflow run ref (`owner/repo#RUN_ID` or an actions/runs URL).
It returns the run, not job logs: for those use `gh run view <id> --log-failed`
(or `--log`, `--job`), which the hook lets through.
Read once and reuse the result; to watch for changes use `octoguard wait`.
