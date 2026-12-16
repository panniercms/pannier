# Rule vectors

Shared test vectors for the rule language of ADR 0041 (docs/rules.md). Both
evaluators run every vector: `schema/rules_test.go` (Go, the store) and
`admin/src/lib/rules.test.ts` (TypeScript, the admin). A rule or operator added to one
evaluator comes with vectors here, so a difference between the two fails the build.

Each file holds a list of vectors:

- `fields`: the fields the rule may name, by name, with `kind` and, as needed,
  `places`, `options` and `when` (a field hidden by its own rule reads as empty).
- `root` (optional): the record's top-level fields, for a rule on a sub-field that
  names one with a leading `/`.
- `rule`: the rule.
- `cases`: `values` (and `rootValues`) and whether the rule `holds`.
