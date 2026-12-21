# ADR-003: gRPC over HTTP/2 + Protobuf for Internal Synchronous Communication

## Context
SpecGate's Tier 2 control plane spans polyglot **Go** (`api-gateway`, `verifier`, `spec-graph`, `audit-attestation`, `identity-tenant`) and **Python** (`spec-compiler`, `hybrid-memory`) services communicating synchronously on hot paths.

## Problem
Internal JSON/REST over HTTP/1.1 lacks compile-time schema enforcement across Go and Python, has weaker streaming support for large PR diffs + AST files, and adds serialization overhead.

## Alternatives
1. **Internal REST/JSON:** Simple to curl, but prone to cross-language schema drift and lacks native client-streaming for multi-megabyte AST payloads.
2. **gRPC over HTTP/3:** Immature cross-language ecosystem (`grpc-go` / `grpcio`) with minimal benefit on low-loss internal networks.
3. **gRPC over HTTP/2 + Protobuf v3:** Mature, strongly typed, multiplexed, supports unary + streaming RPCs, deadlines, cancellation, and mTLS.

## Decision
Standardize internal synchronous RPCs on **gRPC over HTTP/2** with `buf`-governed Protobuf v3 contracts, client-side DNS `round_robin` (or L7 HTTP/2) load balancing, and server-side `MaxConnectionAge: 5m`.

## Rationale
Enforces strict cross-language contracts between Go and Python, enables `VerifyStream` for large AST payloads, and propagates deadlines/cancellation/OTel traces natively.

## Trade-offs
Naive L4 load balancers pin HTTP/2 connections to a single replica; requires client-side `round_robin` or an L7 HTTP/2 proxy plus `MaxConnectionAge`.

## Failure Implications
Misconfigured L4 load balancing causes replica skew during scale-out; mitigated by mandatory `MaxConnectionAge` + L7/DNS round-robin verification in load tests.

## Reconsideration Criteria
Revisit only if all cloud services consolidate into a single language/process where in-process calls replace network RPCs.
