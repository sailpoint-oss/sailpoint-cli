==Long==

# Remove

Remove marketplace objects from a package created by `sail marketplace init`.

Pass objects with the same type-specific flags as `sail marketplace add`. Each flag is repeatable. A value may be an SRN (last segment is an id or a name), a bare id or name, a filename or path copied from under `assets/` (for example `widgets/DemoFoo.json` or `DemoFoo.json`), a package-relative path under `assets/`, a UI plugin alias (`--ui-plugin` only), a single file under `assets/ui-plugins/<alias>/` (`--ui-plugin` only), or `*` for every object of that type. Quote `*` so the shell does not expand it.

For `--ui-plugin`, an alias or plugin title removes that one plugin. A path to one file under the plugin removes only that file and updates `manifest.lock.json`. A bare filename such as `index.html` that appears in more than one plugin is rejected so the command cannot remove every plugin by accident.

Supported type flags (singular and plural spellings are equivalent):
 - `--workflow` / `--workflows`
 - `--transform` / `--transforms`
 - `--form` / `--forms`
 - `--widget` / `--widgets` / `--widget-spec` / `--widget-specs`
 - `--ui-plugin` / `--ui-plugins`

Run this command from inside a package directory. It moves the matching files under `assets/` into `.trash/` (created if needed), drops their entries from `manifest.lock.json`, and removes their `appliesTo` entries from `install/questions.json`. If a path already exists in `.trash/`, the moved file gets a unix timestamp prefix so nothing is overwritten. Clean up `.trash/` yourself when you no longer need the files. When no assets of a type remain, that type is removed from `metadata.json` `supportedObjectTypes`.

`.trash/` is ignored by `build` and is not included in the package zip.

## Interactive mode

Pass `--interactive` (`-i`) to pick objects from a list of what the package has. If you run `remove` in a terminal with no object flags, the picker also opens. In a script or a pipe, `--interactive` fails.

The picker reads the package, not the tenant, so it needs no login. It shows one tab for each type that has objects in the package. It uses the same keys as `sail marketplace add --interactive`: `tab` changes the type, `/` searches, `space` selects, `a` selects every object that the search shows, and `enter` confirms.

Each row is one asset in the package. Two objects with the same name show as two rows, and the command removes only the row that you pick. A UI plugin is removed whole. To remove one file from a plugin, use `--ui-plugin <path>`.

After you confirm, the command lists the picked objects and asks before it moves them to `.trash/`. Pass `--yes` (`-y`) to skip that question. Object flags and the picker can be used together. The question covers only the picked objects.

====

==Example==
```bash
cd employee-lifecycle/

sail marketplace remove --widget Demo.AccessRequestsToReview

sail marketplace remove \
  --workflow "srn:acme-solar:isc:workflows:ff1f14d86c8c4941b5c9955ebed38296" \
  --transform "DateFormatLDAPtoISO"

sail marketplace remove --ui-plugin demo-plugin-one

sail marketplace remove --ui-plugin assets/ui-plugins/demo-plugin-one/dist/extra.js

sail marketplace remove --workflow "*"

# Pick objects from the package
sail marketplace remove -i
```
====
