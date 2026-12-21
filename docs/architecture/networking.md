# Networking & Transport Architecture (HTTP/3 + gRPC over HTTP/2)

## 1. Three-Layer Transport Strategy

SpecGate strictly separates networking protocols by boundary rather than forcing one protocol everywhere:

| Boundary | Protocol | Transport | Why |
|---|---|---|---|
| **External Edge** (CLI, Web UI, GitHub Webhooks → Edge Proxy) | **HTTP/3 (QUIC)** with **HTTP/2 & HTTP/1.1** fallback | UDP 443 + TCP 443 (TLS 1.3) | Eliminates TCP head-of-line blocking on lossy/mobile developer networks while remaining 100% compatible with GitHub webhooks and corporate firewalls that block UDP. |
| **Internal Synchronous RPC** (Gateway ↔ Services, Service ↔ Service) | **gRPC over HTTP/2** (Protobuf v3) | TCP (mTLS) | Mature, universally supported across Go & Python (`grpc-go`, `grpcio`), strongly typed, multiplexed, with native deadlines, cancellation, and OpenTelemetry metadata propagation. |
| **Internal Asynchronous Events** (Outbox/CDC ↔ Kafka ↔ Consumers) | **Kafka Binary Protocol** | TCP (TLS + SASL/mTLS) | High-throughput partitioned streaming, zero-copy log reads, consumer-group coordination. |

---

## 2. Diagram #4 — HTTP/3 & gRPC Networking Topology

```mermaid
flowchart LR
    subgraph External ["External Clients"]
        CLI["specgate-cli\n(HTTP/3 or HTTP/2)"]
        Browser["React Web UI\n(HTTP/3 via Alt-Svc)"]
        GitHub["GitHub Webhooks\n(HTTPS TCP 443)"]
    end

    subgraph EdgeProxy ["External Edge (Traefik v3)"]
        TLS["TLS 1.3 Termination\nTCP 443 (H2/H1.1)\nUDP 443 (QUIC / H3)"]
        AltSvc["Alt-Svc: h3=\":443\"; ma=2592000"]
    end

    subgraph Ingress ["Edge Services (Go)"]
        GW["api-gateway\n(gRPC Client Pool\ndns:/// + round_robin)"]
        WH["webhook-ingress"]
    end

    subgraph InternalGRPC ["Internal gRPC Mesh (HTTP/2 + mTLS)"]
        LB["L7 gRPC LB or\nClient-Side DNS Round-Robin"]
        VER["verifier replicas\n(MaxConnectionAge=5m)"]
        COMP["spec-compiler replicas\n(MaxConnectionAge=5m)"]
        GRAPH["spec-graph replicas"]
        MEM["hybrid-memory replicas"]
        ID["identity-tenant replicas"]
    end

    CLI -->|"UDP 443 (QUIC) / TCP 443"| TLS
    Browser -->|"UDP 443 (QUIC) / TCP 443"| TLS
    GitHub -->|"TCP 443 (TLS)"| TLS

    TLS --> GW
    TLS --> WH

    GW -->|"HTTP/2 mTLS"| LB
    LB --> VER
    LB --> COMP
    LB --> MEM
    LB --> ID
    COMP -->|"HTTP/2 mTLS"| GRAPH
    COMP -->|"HTTP/2 mTLS"| MEM
```

---

## 3. External Edge: HTTP/3 (QUIC) Evaluation & Constraints

* **Reality Check (No Free Lunch):** HTTP/3 does **not** magically increase server throughput or fix slow database queries. On low-latency datacenter links (such as GitHub webhook delivery), HTTP/2 over TCP performs equivalently or better due to kernel TCP optimizations (TSO/GSO).
* **Where HTTP/3 Helps:** Remote developers running `specgate-cli` or the Web Dashboard over Wi-Fi, VPNs, or cellular networks benefit from 0-RTT/1-RTT QUIC handshakes, connection migration across IP changes, and independent stream loss recovery.
* **Mandatory Fallback Rules:**
  1. Edge proxy (Traefik v3) listens on **both TCP 443 and UDP 443** with identical TLS 1.3 certificates.
  2. TCP responses advertise `Alt-Svc: h3=":443"; ma=2592000`.
  3. Clients behind corporate firewalls that drop UDP 443 seamlessly stay on HTTP/2 over TCP without errors.
  4. Health checks from upstream load balancers must target **TCP** (or HTTPS `/health`), never UDP 443.
* **Why NOT gRPC over HTTP/3 Internally:** `grpc-go` and Python `grpcio` do not offer production-grade, standardized HTTP/3 QUIC transports, and internal datacenter networks have negligible packet loss where HTTP/2 over TCP is faster, simpler, and fully compatible with standard mTLS and tracing middleware.

---

## 4. Internal gRPC Load Balancing (The HTTP/2 Sticky-Connection Trap)

### The Problem with L4 Load Balancing for gRPC
HTTP/2 multiplexes thousands of concurrent gRPC calls over **a single long-lived TCP connection**. If an L4 load balancer (such as a virtual IP / IPVS / TCP LB) distributes traffic per-connection:
* Client 1 opens 1 TCP connection → pinned to Replica A forever.
* Scaling from 2 replicas to 6 replicas leaves Replicas C–F at **0% utilization** while Replicas A–B saturate.

### SpecGate's Deployment-Agnostic Solution
SpecGate mandates **two complementary mechanisms** independent of the underlying runtime:
1. **Per-RPC Request Balancing (Choose One Based on Environment):**
   * **Client-Side Load Balancing (Preferred):** Headless/multi-record DNS discovery (`dns:///verifier.internal:9090`) paired with gRPC's built-in `round_robin` balancing policy (`grpc.WithDefaultServiceConfig('{"loadBalancingPolicy":"round_robin"}')`). Each client opens HTTP/2 subchannels to all healthy replica IPs and balances individual RPCs round-robin.
   * **L7 HTTP/2 Proxy Alternative:** Route internal gRPC through an L7 HTTP/2-aware proxy that unpacks HTTP/2 frames and balances per-stream across backends.
2. **Server-Side Connection Cycling (`MaxConnectionAge`):**
   * Every gRPC server configures `MaxConnectionAge: 5m` (±10% jitter) and `MaxConnectionAgeGrace: 30s`.
   * When a connection reaches 5 minutes, the server sends an HTTP/2 `GOAWAY` frame, finishes in-flight RPCs gracefully, and forces clients to re-resolve DNS and reconnect—automatically absorbing newly scaled replicas and draining rolling restarts with zero dropped requests.
