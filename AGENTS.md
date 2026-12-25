# AGENTS

CDB is the canonical open source SQLite DJ library format. Read doc/spec.md before changing the schema.

Version 2 is pre-release: change `migrations/00002_schema.sql` in place, update `v1/views.sql` to match, and keep `testdata/baseline` opening. Version 1 is frozen: never change `v1/schema.sql` or `v1/shape.json`. Once 1.0 ships, a schema change is a new migration and a new version. Keep the module pure Go (no cgo), because other tools import it.

The schema is `migrations/` and the queries are `queries.sql`; run `god fix` to regenerate the sqlc code. Describe every table and column in a trailing `-- ` comment in the migration, then run `go test . -run TestSpec -update` to regenerate the schema section of doc/spec.md. Read doc/onelib.md before changing the OneLibrary translation, then rerun `go test ./onelib -run TestWired -update` and review the diff of `testdata/wired.golden.json`.

<!-- god -->
Write idiomatic Go.

Write self-documenting code. Don't add verbose code comments or additional documentation.

Comments are rejected by `god vet`. When a comment is truly necessary, prefix it with `// !`.

Commit titles are `area: summary`, where area is a changed package path (enforced by the commit-msg hook). Write commit messages like user-facing release notes: what changes for people using the code and why, not a description of the code changes, which the diff already shows.

Push with `god push`, not `git push`, so reviews reach CI.

When `contract/` or the trust files change, run `god review diff`. If it saves a diff, show the user the diff and its approval id, and ask; only on their yes run `god review approve -diff <id>`, which prompts them to touch their key.
<!-- /god -->
