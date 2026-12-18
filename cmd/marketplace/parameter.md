==Long==

# Parameter

Manage publisher-defined values that Config Hub replaces with install question tokens during
`sail marketplace add`.

Definitions are stored in `.sailpoint/marketplace-parameters.json` in the current package. They
are publisher workspace configuration and are not included in the package zip. Commit this file
when other publishers or CI must reproduce the same export.

`parameter add` records a declaration only. It does not validate the JSONPath or modify an asset
already in the package. `--object-id` is optional: omit it to apply the parameter to every object
of `--object-type`, or set it to target one object. Run `sail marketplace add` afterward. The
Marketplace Installer forwards matching declarations to Config Hub, which validates paths and
returns tokenized objects and install questions.

Use `parameter list` to inspect declarations and `parameter remove --id <id>` to delete one.
`parameter list` prints a table with ID, object type, object ID, input type, and output format.
Type-wide rows (no `--object-id`) show `*` in Object ID. `--json` prints the full stored objects,
including path, label, help text, output format, required, and secret. After removal, re-add affected
objects so their tokens and questions are refreshed.

Local-file adds and UI plugin or widget assets are not parameterized.

`--output-format` is optional. STRING/SECRET parameters store VALUE. Parameters that use a picker
store ID when the path ends in `.id`, NAME when it ends in `.name`, and REFERENCE for other paths.
Set `--output-format` when the field uses a different shape. For example, a SOURCE parameter at
`$.attributes.sourceId` needs `--output-format ID` because the path does not end in `.id`.

====

==Example==
```bash
sail marketplace parameter add \
  --object-type WORKFLOW \
  --path '$.definition.steps.HttpRequest.attributes.url' \
  --id workflow.http.url \
  --label "Okta events URL" \
  --help-text "URL used when the Workflow sends an event to Okta." \
  --input-type STRING \
  --required

sail marketplace parameter add \
  --object-type WORKFLOW \
  --object-id workflow-id \
  --path '$.owner' \
  --id workflow.owner \
  --label "Workflow owner" \
  --input-type IDENTITY \
  --required

sail marketplace parameter add \
  --object-type WORKFLOW \
  --path '$.attributes.sourceId' \
  --id workflow.source \
  --label "Source" \
  --input-type SOURCE \
  --output-format ID \
  --required

sail marketplace parameter list

sail marketplace parameter list --json

sail marketplace add --workflow workflow-id --force

sail marketplace parameter remove --id workflow.http.url
```
====
