# Rules for working on Graph Viewer

## Hard rule: as few lines as possible

Every line is a possible bug. Be conservative.

- Add the fewest lines that do the job. Prefer removing or reusing code over adding it (subtractive, not additive).
- Before adding a helper, look for one that already exists and use it.
- Follow clean-code fundamentals: small functions, clear names, one purpose each, no duplication. Break them only when necessary, and say why in the commit.
- When a change touches old code, look for lines that can go.
- Fewer lines must not mean less readable. A clear 2 or 3 line statement beats a cramped one-liner. Don't remove code that is useful.

## Every bug becomes a test

A fix ships with a regression test that fails before the fix and passes after it (César, 2026-12-21).

- Go code: a Go test.
- The page's pure helpers (readers.js): `node --test frontend/test/*.test.mjs`.
- Anything you have to see: a check in `frontend/dist/selftest.js`, run in the real window by `GV_SELFTEST=1 graph-viewer` (CI runs it under xvfb). It exits 1 if a check fails.
- Run the new test against the old code once, to see it fail.
- Render UI changes in light and dark, with an empty and a loaded graph, before calling them done.
