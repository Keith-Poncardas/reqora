---
artifact: contract
id: "<contract-id>"
kind: api
owner: "<owner-id>"
provider_module: ""
consumers: []
status: draft
version: 1
updated_at: ""
upstream_hashes: {}
---

# Contract: <contract-id> — <Title>

## 1. Overview & Ownership
- **Contract ID:** `<contract-id>`
- **Kind:** `<api | service | data | event | ui | schema>`
- **Owner:** `<owner-id>`
- **Provider Module:** `<module-id or TBD>`
- **Consumers:** `<list of consuming modules or specs>`

## 2. Interface & Schema Contract
<!-- Define exact endpoints, method signatures, data schemas, types, events, or UI props that consumers depend on. -->

## 3. Compatibility & Versioning Rules
- Backward-compatibility expectations and breaking-change policy.

## 4. Integration Verification Expectations
- Concrete contract-compatibility checks and integration tests required before marking dependent features `INTEGRATION COMPLETED`.

## 5. Open Questions & Ambiguities
<!-- List any unresolved contract ambiguities as `- [ ] Question ...`. Replace with `None — all ambiguities resolved.` before approval. -->
- [ ] Define exact interface payload, error responses, and compatibility guarantees before approving this contract.
