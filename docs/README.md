# Tessera documentation

The documents are organized by the [Diátaxis](https://diataxis.fr/) framework. Pages marked *v1* describe the retired v1 prototype; they are being rewritten for v2 (Phase 9) and are kept until each replacement lands.

| Kind | Document | Status |
|---|---|---|
| Reference | [Protocol specification](../SPEC.md) | v2 |
| Reference | [Diagrams](diagrams/), Mermaid sources checked in CI | v2 |
| Explanation | [Threat model](threat-model.md) | v2 |
| Reference | [Security review](security-review.md): audit tools, findings and their resolution | v2 |
| Explanation | [Architecture decision records](adr/README.md) | v2 |
| Explanation | [Research spikes](research/spikes.md): measured facts the design relies on | v2 |
| Tutorial, how-to | `01-` to `15-*.mdx` (website docs) | v1, being rewritten |

Diagram sources live in `docs/diagrams/*.mmd`. A diagram embedded in a document is tagged `<!-- diagram: docs/diagrams/NAME.mmd -->` and must match its source exactly. `pnpm check:diagrams` (run in CI) parses every diagram and rejects drift.
