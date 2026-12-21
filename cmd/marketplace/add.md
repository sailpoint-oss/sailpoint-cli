==Long==

# Add

Add marketplace objects to a package created by `sail marketplace init`.

Pass objects with a type-specific flag. Each flag is repeatable. A value may be an SRN (last segment is an id or a name), a bare id or name (fetched from the API), a local file path, a local UI plugin workspace (`--ui-plugin` only), or `*` for every object of that type. Quote `*` so the shell does not expand it.

Supported type flags (singular and plural spellings are equivalent, e.g. `--workflow` and `--workflows`):
 - `--workflow` / `--workflows`
 - `--transform` / `--transforms`
 - `--form` / `--forms`
 - `--widget` / `--widgets` / `--widget-spec` / `--widget-specs`
 - `--ui-plugin` / `--ui-plugins`

Run this command from inside a package directory created by `sail marketplace init`. It operates on the current directory and errors if it is not a valid package.

Remote references with explicit ids or names are fetched in sequential batches of 50 so the export request stays within gateway limits. Each batch blocks until the server-side export completes. `*` still requests every object of that type in one export (`"WORKFLOW":[]` on the wire).

A package holds at most 50 items (one per object file or UI plugin). `add` counts what is already in the package plus what it would add, once before the export and again after it, when `*` has been resolved. If the total would go over 50, nothing is written. If a write fails partway, the objects already written are still recorded in `manifest.lock.json`.

Objects are written under the matching `assets/<type>/` folder. If a file already exists with identical content (same SHA-256) it is left untouched; if it differs you are prompted before it is overwritten. Pass `--force` to overwrite without prompting.

## Interactive mode

Pass `--interactive` (`-i`) to pick objects from a list of what the tenant has. If you run `add` in a terminal with no object flags, the picker also opens. In a script or a pipe, `--interactive` fails, and `add` without flags still needs object flags.

The picker shows one tab for each object type. It lists these objects:
 - Transforms: custom transforms only. Export leaves out built-in transforms.
 - Workflows, forms, and UI plugins: all of them.
 - Widgets: tenant widgets only. Export refuses global widgets.

Keys:
 - `tab` / `shift+tab` (or `→` / `←`): change the type.
 - `/`: search by name or id. Press `enter` to keep the search, or `esc` to clear it.
 - `space` (or `x`): select or clear the current object.
 - `a`: select every object that the search shows. Press it again to clear them.
 - `enter`: add the selected objects.
 - `esc`, `q`, or `ctrl+c`: leave without adding.

Each list fills in page by page while it loads. You can search and select before the load is done. The line above the tabs shows which types are still loading and how many objects the picker found so far.

Selections stay across tab changes and searches. Object flags and the picker can be used together. The command then adds both sets. After the picker closes, the command prints one line for each selected object, and then adds them like flag values.

## Custom install parameters

Use `sail marketplace parameter add` before adding a remote object to define an additional value
that an installer must supply. Definitions in `.sailpoint/marketplace-parameters.json` matching
the exported type (and object id, when the declaration has one) are sent to Marketplace
Installer. A declaration with no `--object-id` is sent with every export of that type. Config Hub
validates their JSONPaths, replaces values with tokens, and returns questions that this command
merges into `install/questions.json`.

Run `add` again after adding or removing a parameter. Repeating `add` replaces the questions for
the objects exported in that run, so removed parameters do not leave stale questions.

Local files are copied without Config Hub export and therefore cannot be parameterized. UI plugin
and widget parameterization is not supported.

## Adding a UI plugin from a local workspace

`--ui-plugin` also accepts a directory. A directory containing `sp-ui-plugin.json` is recognized as a UI plugin workspace (the same layout `sail ui-plugins init` produces), so a built plugin can be packaged without publishing it to a tenant first.

Every added object is recorded in `manifest.lock.json` with `sourceSrn`, a package-relative `path`, and a SHA-256 of the file (or UI plugin directory). Build, push, and publish stop if `assets/` drifts from the lock.

The plugin's compiled assets are read from `build.outDir` in `sp-ui-plugin.json`, falling back to `dist/`. Build the plugin before adding it. This command copies compiled output and never runs your framework's build.

The workspace is copied into the layout the installer expects:

```text
assets/ui-plugins/<alias>/sp-ui-plugin.json
assets/ui-plugins/<alias>/dist/index.html
assets/ui-plugins/<alias>/dist/...
```

The alias comes from `manifest.alias`, `index.html` is required in the build output, and dotfiles are skipped. API objects use object id in `sourceSrn`; local UI plugins use the alias.

====

==Example==
```bash
cd employee-lifecycle/

sail marketplace add --workflow "*"

sail marketplace add \
  --transform "srn:acme-solar:isc:transforms:ec09267e895a41ec82435ed11ef1f534" \
  --transform "DateFormatLDAPtoISO" \
  --workflow "*"

sail marketplace add \
  --form "ec09267e895a41ec82435ed11ef1f534" \
  --form "aa11bb22cc33dd44ee55ff66aa77bb88"

sail marketplace add --workflow ./onboarding.json --force

# Pick objects from the tenant
sail marketplace add -i

# Package a locally built UI plugin workspace
sail marketplace add --ui-plugin ../demo-plugin-one
```
====
