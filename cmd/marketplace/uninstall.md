==Long==

# Uninstall

Remove a marketplace package from the current tenant.

The command finds the package's current install, previews the objects that would be removed, and waits for a yes or no. The installation stays `COMPLETE` until the removal finishes. `--auto-confirm` skips the prompt and still prints the preview when this command started the uninstall. `--timeout` is how long this command waits. The uninstall keeps running in the tenant after the local wait ends. Run `sail marketplace uninstall` again to continue waiting.

If `--package-id` is omitted inside a package directory, the command uses `packageId` from `metadata.json`.

====

==Example==
```bash
sail marketplace uninstall --package-id <published-package-id>

sail marketplace uninstall --package-id <published-package-id> --auto-confirm

sail marketplace uninstall --timeout 15m
```
====
