# Rules for working on Graph Viewer

## Hard rule: as few lines as possible

Every line is a possible bug. Be conservative.

- Add the fewest lines that do the job. Prefer removing or reusing code over adding it (subtractive, not additive).
- Before adding a helper, look for one that already exists and use it.
- Follow clean-code fundamentals: small functions, clear names, one purpose each, no duplication. Break them only when necessary, and say why in the commit.
- When a change touches old code, look for lines that can go.
- Fewer lines must not mean less readable. A clear 2 or 3 line statement beats a cramped one-liner. Don't remove code that is useful.
