==Long==

# Answer installation questions

Provide destination-tenant values for a marketplace installation in
`AWAITING_ANSWERS`.

Without `--file`, the command fetches the current server state and prompts for
remaining questions. Type `:back` to change the previous answer. After going
back, type `:next` to keep its saved answer and move forward. Type `:skip` to
leave an optional question with no saved answer unanswered. Each answer is
saved before the next prompt. A disconnected session offers saved answers
before unanswered required questions, so you can keep or replace them. With
`--file`, the file is sent as the installer PUT body after a local JSON syntax
check. The server validates the answer ids, versions, input types, and values.

If an answer changes while the command is running, interactive mode asks
whether to keep that saved answer or submit the replacement using the latest
version. The installer never returns answer values, so the CLI cannot print
them. File submissions never overwrite a conflict automatically. An
installation whose answer window expired is cancelled and must be started
again.

====

==Example==
```bash
sail marketplace answers --installation-id 73ea61c8-5865-4b90-bf31-cf802e4e2038

sail marketplace answers \
  --installation-id 73ea61c8-5865-4b90-bf31-cf802e4e2038 \
  --file answers/production.json
```
====
