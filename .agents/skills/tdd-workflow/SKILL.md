---
name: tdd-workflow
description: Test-driven milestone execution requiring failing tests or explicit verification gates before marking tasks complete. Use during feature implementation and bug fixes.
---
# TDD & Verification Workflow
1. Define the contract and write unit/integration tests for each invariant before or alongside implementation.
2. Never advance past a milestone until go vet, go test -race, cross-compilation, and scripts/verify.sh exit 0.
3. Fix root causes directly rather than disabling tests, widening permissions, or introducing stubs.
