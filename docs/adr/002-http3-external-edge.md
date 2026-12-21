# ADR-002: HTTP/3 (QUIC) at External Edge with HTTP/2 & HTTP/1.1 Fallback

## Context
External clients include remote developer CLIs (`specgate-cli`), React browser sessions over varied networks (Wi-Fi, VPN, mobile), and GitHub webhooks over datacenter TCP links.

## Problem
Choosing an external transport that improves latency on lossy developer networks without breaking webhook senders or strict corporate firewalls.

## Alternatives
1. **HTTP/2 + HTTP/1.1 only (TCP 443):** Universally compatible, but suffers from TCP head-of-line blocking on lossy networks.
2. **HTTP/3 only (UDP 443):** Breaks GitHub webhooks and networks blocking UDP 443.
3. **HTTP/3 (UDP 443) + automatic HTTP/2 & HTTP/1.1 fallback (TCP 443) via Traefik v3:** Best of both worlds.

## Decision
Enable **HTTP/3 over QUIC** at the external edge (`Alt-Svc: h3=":443"`) with mandatory **HTTP/2 and HTTP/1.1 fallback** over TCP 443. Never force HTTP/3 for internal gRPC.

## Rationale
Improves handshake and connection-migration UX for remote developers while keeping 100% compatibility with GitHub webhooks and enterprise networks.

## Trade-offs
Requires exposing both TCP and UDP port 443 at the edge and ensuring health checks target TCP/HTTPS rather than UDP.

## Failure Implications
If UDP 443 is blocked or drops packets, clients automatically fall back to TCP HTTP/2 with zero functional outage.

## Reconsideration Criteria
Disable HTTP/3 if edge proxy UDP CPU overhead exceeds measurable p95 latency benefits for CLI/browser clients.
