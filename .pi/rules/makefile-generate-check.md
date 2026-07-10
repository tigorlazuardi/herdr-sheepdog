---
description: generate-check must hard-fail on the go generate exit code, not just on file drift
paths:
  - Makefile
  - "**/Makefile"
---

When a `generate-check` (or codegen-drift) target gates on `go generate ./...` via a before/after `git status` snapshot diff, it MUST also hard-fail on the generate command's own exit code:

```make
go generate ./... || { echo "go generate failed"; exit 1; }; \
```

Rationale: a codegen error that produces no file-state change would otherwise leave the before/after snapshots identical and the target silently reports success (fail-open). Propagating the exit code closes that safety gap. Never rely on the drift snapshot alone.
