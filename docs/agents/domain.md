# Domain Docs

This repository uses a **single-context** domain layout.

## Before exploring

1. Read root `CONTEXT.md` for canonical Sheepdog Monitoring language.
2. Read relevant records under `docs/adr/` when that directory exists.
3. Use glossary terms in issues, specs, tests, telemetry, and user-facing status.
4. Surface conflicts with accepted ADRs instead of silently overriding them.

## Layout

```text
/
├── CONTEXT.md
├── docs/
│   └── adr/
└── src/
```

Missing ADR directories are not errors; create records lazily only for decisions that are hard to reverse, surprising without context, and based on a real trade-off.
