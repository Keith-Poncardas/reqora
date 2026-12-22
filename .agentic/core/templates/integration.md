# Integration Verification Report: <SPEC-ID> — <Title>

## 1. Contract Compatibility Audit
- [ ] All provided and consumed contracts under `docs/team/contracts/` match the integrated behavior with zero breaking drift — *Evidence: `<contract/test reference>`*

## 2. Cross-Feature Integration Evidence
- [ ] Upstream dependencies (`depends_on`) and connected features integrate end-to-end without regressions — *Evidence: `<integration test / file reference>`*

## 3. Ownership Boundary & Drift Check
- [ ] `atool team check <SPEC-ID> --context integrate` and `atool check --phase verify --spec <SPEC-ID>` pass with zero unresolved contract/boundary violations

## 4. Automated Check Results (`atool verify <SPEC-ID>`)
| Check | Command | Status | Notes |
|---|---|---|---|
| Test | | | |
| Lint | | | |
| Typecheck | | | |
| Build | | | |

## 5. Developer Sign-Off
- **Confirmed by Developer:** No
- **Date:** Pending
