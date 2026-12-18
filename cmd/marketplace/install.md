==Long==

# Install

Install a published marketplace package into the current tenant.

The command starts the installation and waits until it reaches `COMPLETE`, `PREVIEW_FAILED`,
`FAILED`, `CANCELLED`, or `DISCARDED`. A preview with no errors pauses at `PREVIEW_READY`. The CLI
prints a summary of what will be installed, including packaged objects and planned `CREATE` or
`UPDATE` actions, and asks whether to continue. Preview warnings still pause and still prompt.
Pass `--auto-confirm` to skip that pause when the preview has no warnings and no errors. With
warnings, `--auto-confirm` still prompts. Preview errors end the installation at `PREVIEW_FAILED`.
They cannot be confirmed.
When the installer reports `AWAITING_ANSWERS`, an interactive install fetches the remaining
questions, prompts one at a time, and saves each answer before asking the next. Type `:back` to
change the previous answer. After going back, type `:next` to keep its saved answer and move
forward. Type `:skip` for an optional question that has no saved answer. After Ctrl-C or a timeout,
continue with `sail marketplace answers`. The CLI offers saved answers before unanswered required
questions. You can keep them without displaying their values, or replace them. Secret questions
cannot be submitted as pasted values yet.
`--unattended` exits without cancelling the installation and prints commands to provide answers or
continue waiting.
Pass `--answers <file>` to submit the installer answer JSON before prompting. If the file is
incomplete, an interactive command prompts for the remaining questions. With `--unattended`, the
command exits and leaves the installation waiting.
If `--version` is omitted, the latest published version is installed.
If `--package-id` is omitted inside a package directory, the command uses `packageId` from
`metadata.json`.
`PREVIEW_FAILED`, `FAILED`, `CANCELLED`, and `DISCARDED` installations include available findings
under one Installation findings heading. Packaged objects show their planned action (`CREATE` or
`UPDATE`).
`COMPLETE` installations may have warning findings that can be viewed with
`sail marketplace status --installation-id <installation-id> --preview`.

SailPoint may return an existing installation for the same package version. A reused `COMPLETE`
installation finishes immediately and reports that the package is already installed. If the reused
installation is still active, the command follows it and reports that it is already installed once
it reaches `COMPLETE`.
If another installation of the package is already active, the command follows that installation
instead of failing with `INSTALL_IN_PROGRESS`. A paused `PREVIEW_READY` installation uses the same
preview and confirm-or-cancel prompt described above. Other active statuses are followed until they
finish. When the active installation is for a different version, the command identifies both
versions. Cancel it at a preview prompt before retrying the requested version, or wait for it to
finish when it has already progressed beyond preview.

Use `--timeout` to limit how long the CLI waits. A timeout stops only the local command. When the
installation is still running, the CLI prints `sail marketplace status --installation-id <installation-id> --wait`
to continue waiting for the same installation. While waiting, the command prints progress when its
stage, summary, or completed count changes. When the last status is `PREVIEW_READY` and the command
is not interactive, the CLI prints commands to inspect findings and resume waiting after you confirm
or cancel. The tenant was not changed before confirmation.

Use `--force` to reinstall an unchanged version with the same published package contents. It cannot
replace another tenant plugin that uses this package alias. Remove or disable that plugin, or change
this package alias and publish a new version.

====

==Example==
```bash
sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --version 1.0.0

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --version 1.0.0 --force

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --auto-confirm

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --unattended

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --answers answers/production.json

cd employee-lifecycle/ && sail marketplace install

sail marketplace install --package-id 7f3a2c1e-9b44-4c0a-8f21-2d5e6a71c3d0 --timeout 30m
```
====
