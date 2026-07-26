# Cluster host identity and DNS ownership

## Conclusion

An Envoy dynamic-module cluster can own how hosts are discovered, grouped, reconciled, and
selected. This is compatible with Envoy's cluster model. The module owns the stronger logical
identity; Envoy owns the resulting runtime host objects and data plane.

The ownership boundary is:

| Module owns | Envoy owns |
|-------------|------------|
| Discovery inputs and refresh policy | Runtime `Host` implementation |
| Stable logical endpoint keys | Priority-set publication to workers |
| Membership reconciliation | Connection pools and connections |
| Priority, locality, weight, metadata, and health inputs | TLS transport sockets |
| Load-balancing and exact host-handle selection | Statistics and lifecycle integration |

The cluster uses `CLUSTER_PROVIDED` because the module, rather than an Envoy load-balancing policy,
chooses the exact host.

## Why own host distribution

A dynamic-module cluster can be instantiated from static bootstrap configuration. After that, the
module does not require CDS or EDS unless its design explicitly chooses to consume xDS. It can
obtain its target inventory from DNS, a local agent, a file, an embedded policy, or another control
channel and publish the resulting runtime hosts directly.

This is useful when xDS is unavailable, undesirable for a deployment, or not the authority for the
endpoint model. It does not eliminate Envoy configuration entirely: the bootstrap still loads and
configures the dynamic-module cluster.

For a controlled target set, module-owned distribution can provide stricter semantics than normal
DFP:

- every DNS answer can become a separately load-balanced host;
- the logical target remains part of host identity;
- two targets can intentionally share an address;
- the module controls refresh, reconciliation, health, and target-local balancing;
- host selection can use module-specific policy rather than only request hostname lookup.

This makes the module a better fit than DFP for this particular problem. It is not a general
replacement for DFP: DFP remains the better built-in choice for arbitrary hostnames discovered on
demand from request traffic.

## Address is not always host identity

An address such as `192.0.2.10:443` identifies a socket destination. It does not necessarily
identify a logical endpoint:

```text
192.0.2.10:443 -> service-a.example
192.0.2.10:443 -> service-b.example
```

The two entries can require different SNI, SAN validation, metadata, health, or selection policy.
They therefore need distinct runtime `Host` objects even though their socket addresses match.

The hostname-aware dynamic-module ABI creates an independent host for each input and returns its
exact host handle. A module using this mode must retain those handles and use its own stable logical
keys for reconciliation.

Envoy's cross-priority host map remains keyed by address and can represent only one host for a
shared address. It is an auxiliary index, not the authority for a cluster with stronger identity.
Consequently, address-based lookup callbacks must not be used to distinguish shared-address hosts.

This is an existing Envoy pattern. Strict DNS keeps a separate host map for every configured DNS
resolve target. Its implementation explicitly permits two resolve targets to contain different
hosts with the same resolved address and notes that the cross-priority address map cannot find the
expected host in that case.

## Comparison with built-in cluster models

### Strict DNS

Strict DNS begins with a configured set of resolve targets. Each target periodically resolves to
zero or more addresses and owns a target-local address-to-host map:

```text
configured DNS target
  +-- resolved address -> host handle
  +-- resolved address -> host handle
```

The target's logical hostname is copied to every host created from its DNS answers. Two configured
targets can resolve to the same address while retaining separate hosts.

Strict DNS provides refresh timing, TTL handling, failure backoff, jitter, lookup-family policy,
per-target result reconciliation, and standard Envoy load balancing.

### Logical DNS

Logical DNS retains one logical host and changes the address used by that host as DNS results
change. It is appropriate when logical identity matters but the cluster does not expose every DNS
answer as a separately load-balanced host.

The current Go demo is closer to this shape because it stores one host handle per logical name. The
demo uses fixed addresses and does not perform DNS resolution.

### Dynamic forward proxy

DFP is request-driven. Its authoritative key is normalized `hostname:port`, not resolved address:

```text
request hostname:port
  +-- DNS cache entry
        +-- stable LogicalHost
              +-- current address or address list
```

The DFP load balancer obtains the logical host from filter state, HTTP authority, or downstream
SNI. It looks up the host by name and can resolve it asynchronously on a cache miss.

DFP is the natural choice for arbitrary request-selected names, cache TTL, and eviction. Its normal
mode is closer to Logical DNS. Its subcluster mode can create a separate Strict DNS subcluster for
each `hostname:port`.

### Dynamic-module cluster

A dynamic-module cluster is appropriate when the module supplies the endpoint inventory or needs a
custom selection policy. The module can use identifiers that Envoy cannot infer, such as a service
name, shard ID, tenant, or control-plane endpoint ID.

The module should return the exact stored host handle from `ChooseHost`. It should not convert the
logical key back to an address and then ask Envoy to rediscover the host.

## Implementing Strict DNS semantics in Go

It is possible to implement Strict DNS-like behavior in a Go dynamic module. Doing so is more than
calling `net.Resolver`: the module becomes responsible for the discovery and reconciliation half of
the cluster.

Use two levels of identity:

```go
type TargetKey string

type ResolvedHostKey struct {
	Target  TargetKey
	Address string
}
```

For example:

```text
service-a.example
  +-- (service-a.example, 192.0.2.10:443) -> host handle A1
  +-- (service-a.example, 192.0.2.11:443) -> host handle A2

service-b.example
  +-- (service-b.example, 192.0.2.10:443) -> host handle B1
```

`A1` and `B1` intentionally remain distinct. The target name supplies their logical hostname and
TLS identity; the address supplies the concrete DNS-answer identity within that target.

A refresh cycle would:

1. Resolve one logical target outside the Envoy main thread.
2. Normalize and deduplicate addresses only within that target's DNS answer.
3. Build the desired `ResolvedHostKey -> HostSpec` snapshot.
4. Schedule reconciliation on Envoy's main thread.
5. Add new keys with the hostname-aware ABI and retain every returned host handle.
6. Preserve pointers for unchanged keys.
7. Remove disappeared keys by exact pointer.
8. Publish one membership update for the batch.

Host mutation callbacks are main-thread-only. A background Go resolver must not call add, remove, or
health-update callbacks directly; it must deliver its result through the cluster scheduler or
another main-thread lifecycle callback.

The module must additionally define:

- DNS refresh rate, TTL policy, jitter, and failure backoff;
- IPv4/IPv6 lookup and ordering behavior;
- readiness behavior before initial resolutions complete;
- load balancing among the addresses for a target;
- health state preservation when answers remain stable;
- behavior when resolution returns no addresses;
- concurrency and shutdown cancellation;
- limits for targets, addresses, and pending resolutions.

These responsibilities are why DNS behavior should be a separate follow-up rather than part of the
logical-hostname ABI change.

## Decision guide

Use:

- Strict DNS for configured DNS targets and standard Envoy load balancing.
- Logical DNS for one stable logical host whose destination address changes.
- DFP for arbitrary hostnames discovered on demand from request traffic.
- A dynamic-module cluster for module-controlled inventory or custom host distribution and
  selection.
- A module-owned Strict DNS layer only when the custom inventory or selection requirements cannot
  be expressed with the built-in clusters.

## Invariants for module-owned host distribution

1. A stable logical key, not an address, determines endpoint continuity.
2. Every active logical endpoint retains its exact returned host handle.
3. Shared addresses never use address lookup for selection or removal.
4. Reconciliation is idempotent at the module's logical-key layer.
5. Membership mutations occur on Envoy's main thread.
6. `Host::hostname()` contains the effective logical hostname used by automatic SNI and SAN
   validation.
7. A host replacement creates a new pointer before the old pointer is discarded.
8. Shutdown cancels discovery work before module-owned host state is destroyed.
