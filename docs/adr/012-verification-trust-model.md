# ADR-012: Verification Trust Model, Policy Tamper Protection & Isolated Execution Plane

## Context
AI coding agents operate inside repositories with write access to source files, tests, and `.specgate/` configuration files, and may submit diffs via local MCP or Pull Requests.

## Problem
If a verification gate trusts client-submitted diff strings, reads policy rules from the unreviewed PR branch, or runs untrusted repo test scripts inside a privileged verification service, an agent (or malicious contributor) can trivially bypass governance or compromise production secrets.

## Alternatives
1. **Trust client-submitted diffs & PR-branch rules:** Easily spoofed; an agent can disable a rule in `.specgate/` in the same PR.
2. **Hashing-only scorecards:** Proves content integrity but zero provenance (anyone can compute a SHA-256 hash).
3. **Zero-trust verification model:** Authoritative checks read policy from `origin/main`, fetch exact Git diffs from GitHub/Git, sign `in-toto`-style Ed25519 attestations inside `audit-attestation`, and run untrusted tests strictly in an isolated sandbox.

## Decision
Adopt the **Zero-Trust Verification & Attestation Model**:
1. Authoritative CI/PR checks load `.specgate/**` exclusively from **`origin/main` (`base_sha`)** and flag any PR touching `.specgate/**` as `policyModified: true` (requiring `CODEOWNERS` approval).
2. `audit-attestation` holds isolated Ed25519 keys and signs attestations binding `(base_sha, head_sha, policy_tree_hash, policy_revision, contract_hash, diff_hash, verifier_version, verdict)`.
3. Remote execution of untrusted repository tests/scripts runs exclusively in a separate **Isolated Execution Plane** (ephemeral microVM/rootless sandbox, zero network egress, zero production secrets, strict CPU/RAM/time limits).

## Rationale
Closes the three most realistic governance bypasses: diff spoofing, self-modifying policy rules, and remote code execution inside verification workers.

## Trade-offs
Requires `CODEOWNERS` discipline for intentional policy updates and adds latency/complexity when remote test execution is enabled.

## Failure Implications
If `origin/main` policy cannot be fetched or `audit-attestation` signing fails, release gates **fail closed** rather than emitting unsigned or unverified approvals.

## Reconsideration Criteria
Re-evaluate signing key management (e.g., KMS/HSM or Sigstore keyless OIDC) when enterprise compliance requires hardware-backed attestation keys.
