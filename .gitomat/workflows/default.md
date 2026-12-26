---
schema_version: 2
name: default
max_rounds: 3
steps:
  - name: implement
    change: {runner: claude, timeout: 30m}
  - name: test
    check:
      - id: go-test
        run: ["go", "test", "./..."]
        timeout: 10m
      - id: go-vet
        run: ["go", "vet", "./..."]
        timeout: 5m
      - id: gofmt
        run: ["sh", "-c", "out=$(gofmt -l .); test -z \"$out\" || { echo \"$out\"; exit 1; }"]
        timeout: 2m
    on_reject: implement
  - name: review
    check:
      - runner: claude
        timeout: 15m
    on_reject: implement
---

## implement
Implement the ticket cleanly, follow AGENTS.md, and add or update tests.
Read VISION.md, AGENTS.md, and specs/0001-first-version/intent.md, spec.md, and plan.md first.

## review
Review the diff against the ticket, specs/0001-first-version/spec.md, and AGENTS.md.
The `test` step has already run and passed; do not re-run the test suite.
Fail only on genuine blockers: spec or contract violations, broken behavior, security issues, or missing tests for new logic. Do not fail on style nits or optional refactors.
When the diff touches requests, files, auth, secrets, dependencies, or outbound calls, check it against the owasp-security-check skill (diff-scoped only; do not run full-repo scans).
