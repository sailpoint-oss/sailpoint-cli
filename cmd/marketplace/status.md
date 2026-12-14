==Long==

# Status

Inspect an existing marketplace installation in the current tenant.

The command checks once by default. Pass `--wait` to wait until the installation reaches
`COMPLETE`, `PREVIEW_READY`, `PREVIEW_FAILED`, `FAILED`, `CANCELLED`, or `DISCARDED`. Both forms
report `PREVIEW_READY` when the installation is waiting for a confirmation. Use
`--timeout` with `--wait` to limit how long the local CLI waits. Human output reports progress when
the stage, summary, or completed count changes.

`PREVIEW_FAILED`, `FAILED`, `CANCELLED`, and `DISCARDED` installations request available findings.
Pass `--preview` to request installation detail for any other status. A `COMPLETE` installation may
have warning findings, which are included only when `--preview` is set.

Pass `--json` for one JSON document with no progress lines. The document includes `installation`
with `installationId`, `packageId`, `version`, `status`, `created`, `modified`, `managed`, optional
`findings`, optional `progress`, and optional `errorCode` and `errorMessage`. The `progress` object
contains `stage`, `summary`, `completed`, and `total`. With `--preview`, a successful detail request
adds the outer `detail` field. That field may contain package findings plus an inner `preview`
field with `modules` listing findings and packaged objects per install module. An unexpected detail
request failure adds
the outer `detailError` field and returns a nonzero exit. A response with no available detail omits
both outer fields. `PREVIEW_FAILED`, `FAILED`, `CANCELLED`, and `DISCARDED` also return a nonzero exit.

`PREVIEW_READY` returns exit code 0 because the installation is waiting for a decision, unless
explicitly requested detail cannot be retrieved. Inspect the findings when needed, then confirm or
cancel the installation and use `--wait` to continue waiting.

Human output writes installation summaries and requested findings to stdout. Findings for an
unsuccessful installation are included in the command error on stderr.

Use the installation id printed when the install starts. This is also the id to include in a
SailPoint support ticket.

====

==Example==
```bash
sail marketplace status --installation-id 50f8f3b4-1655-4c80-8369-2511888ec97b

sail marketplace status --installation-id 50f8f3b4-1655-4c80-8369-2511888ec97b --preview

sail marketplace status --installation-id 50f8f3b4-1655-4c80-8369-2511888ec97b --wait

sail marketplace status --installation-id 50f8f3b4-1655-4c80-8369-2511888ec97b --wait --timeout 30m

sail marketplace status --installation-id 50f8f3b4-1655-4c80-8369-2511888ec97b --preview --json
```
====
