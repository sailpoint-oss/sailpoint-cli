==Long==

# Marketplace

Manage Identity Security Cloud marketplace packages.

The app development platform requires the `idn:app-development-platform` product license to be
provisioned for this tenant.

This command group is currently experimental and hidden from default command discovery.
Enable it with:

```bash
export SAIL_EXPERIMENTAL_MARKETPLACE=1
```

====

==Example==
```bash
sail marketplace init employee-lifecycle-1.2.0

cd employee-lifecycle-1.2.0

sail marketplace parameter add \
  --object-type WORKFLOW \
  --path '$.definition.steps.HttpRequest.attributes.url' \
  --id workflow.http.url \
  --label "Events URL" \
  --input-type STRING \
  --required

sail marketplace add --workflow "*"

sail marketplace build

sail marketplace push

sail marketplace publish

sail marketplace list packages

sail marketplace list packages --visibility PUBLIC

sail marketplace list installations

sail marketplace list installations --status FAILED

sail marketplace list installations --group-by-status

sail marketplace install --package-id <published-package-id>

sail marketplace install --package-id <published-package-id> --auto-confirm

sail marketplace uninstall --package-id <published-package-id>

sail marketplace uninstall --package-id <published-package-id> --auto-confirm

sail marketplace install --package-id <published-package-id> --force

sail marketplace install

sail marketplace status --installation-id <installation-id>

sail marketplace status --installation-id <installation-id> --preview

sail marketplace status --installation-id <installation-id> --wait

sail marketplace info --package-id <published-package-id>
```
====
