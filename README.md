# auto-sni-choose-host

Minimal dynamic-module cluster example for the `auto_host_sni` hostname ABI patch.

The Go module imports Envoy's upstream dynamic-modules SDK package paths. Its
`go.mod` uses a pinned replacement to the SDK work prepared on the `dio/envoy`
fork; it does not use Transit.

Patch/prototype context:
https://gist.github.com/dio/965d1e555909c02013ca882a2b3caa78

Umbrella issue:
https://github.com/envoyproxy/envoy/issues/45962

The module registers a cluster named `auto-sni-choose-host`. At cluster init it
adds two HTTPS hosts with both a concrete socket address and a logical hostname.
At request time `ChooseHost` reads `x-target-host` and returns the matching host.

This is intentionally smaller than Plum: no product config model, no async body
handoff, and no upstream HTTP filters.

## Envoy patch

The patch is split into two reviewable Envoy branches. Each branch link follows
its current tip; the commit link pins the source used for the downloadable demo
binary:

1. **Runtime logical hostnames**
   ([branch tip](https://github.com/dio/envoy/tree/dio/dynamic-module-runtime-hostnames-base),
   [demo build commit](https://github.com/dio/envoy/commit/cabe9883039d77b05017587d1c9a1ed5af116e03))
   adds
   `envoy_dynamic_module_callback_cluster_add_hosts_with_hostnames`. A module
   passes the concrete `IP:port` used for the connection separately from the
   logical hostname stored on the runtime `Host`. Existing address-only callers
   keep their synthesized hostname and existing deduplication behavior.
2. **Shared-address logical hosts**
   ([branch tip](https://github.com/dio/envoy/tree/dio/dynamic-module-shared-address-hosts),
   [demo build commit](https://github.com/dio/envoy/commit/ccd14092397c767ad680d28eb1782a871828f0db))
   changes only the new callback so a later
   logical host is not discarded merely because another host has the same
   `IP:port`. In this mode the module retains each returned host handle and owns
   logical deduplication. The existing address-only callback remains
   address-deduplicated.

The first layer is sufficient for the default public-host demo. The optional
shared-address scenario requires both layers.

The Go cluster SDK support is prepared on
[`dio/dynamic-module-go-cluster-sdk-hostnames`](https://github.com/dio/envoy/tree/dio/dynamic-module-go-cluster-sdk-hostnames)
and pinned in `go.mod` at
[`283a519e4f04`](https://github.com/dio/envoy/commit/283a519e4f04ff86de049647e17e946446b78247).
It adds the upstream Go cluster interfaces and ABI bridge needed by this demo,
including the post-initialization callback used by the incremental
shared-address scenario. The replacement is compile-time only; the downloaded
Envoy binaries still correspond to the C++ ABI patch layers described above.

The patch does not add an xDS field or modify DNS behavior. Envoy already reads
`HostDescription::hostname()` for `auto_host_sni` and
`auto_sni_san_validation`; the missing piece is allowing a dynamic-module
cluster to populate that value. Upstream TLS session caching by effective SNI
was fixed separately in
[envoyproxy/envoy#45982](https://github.com/envoyproxy/envoy/pull/45982).

## Run

```sh
make run
```

`make run` builds `.bin/libauto_sni_choose_host.so`, renders `.bin/envoy.yaml`,
and downloads the base patched Envoy binary from this repository's
`envoy-runtime-hostnames-v1` release when it is not present.

Use a local Envoy binary instead:

```sh
make run ENVOY_BIN=/path/to/patched/envoy
```

The repository has two patch-specific release pages:

- [`envoy-runtime-hostnames-v1`](https://github.com/dio/auto-sni-choose-host/releases/tag/envoy-runtime-hostnames-v1)
  contains
  `envoy-<os>-<arch>-runtime-hostnames`, built from the base hostname ABI
  branch.
- [`envoy-runtime-hostnames-shared-address-v1`](https://github.com/dio/auto-sni-choose-host/releases/tag/envoy-runtime-hostnames-shared-address-v1)
  contains
  `envoy-<os>-<arch>-runtime-hostnames-shared-address`, built from the base
  patch plus the stacked shared-address branch.

The published `darwin-arm64` assets are optimized builds with Wasm disabled
and require macOS 13.3 or later. The `linux-amd64` assets are fastbuild
binaries. These binaries are for reproducing the demos, not for production
deployment.

Override the trust bundle if your platform uses a different path:

```sh
make run TRUSTED_CA=/etc/ssl/certs/ca-certificates.crt
```

In another shell:

```sh
make request-example
make request-iana
```

The important config is in `config/envoy.yaml.in`:

- `auto_host_sni: true`
- `auto_sni_san_validation: true`
- one shared `UpstreamTlsContext`
- a dynamic-module cluster whose hosts carry `hostname`
- DNS names are resolved before `AddHosts`; the original hostname is still
  passed separately for SNI.

Without the patched hostname ABI, runtime-added hosts do not provide the logical
hostname that `auto_host_sni` needs.

## Shared-address host-handle scenario

The optional shared-address scenario demonstrates selecting two logical TLS
sites that use the same `IP:port`. It relies on the additional Envoy change
that disables address-based deduplication only for the new hostname-aware
callback. It runs a local Go TLS server on `127.0.0.1:18443` with two logical
sites:

```text
127.0.0.1:18443 -> service-a.test
127.0.0.1:18443 -> service-b.test
```

The server creates one ephemeral certificate valid for both names. The
upstream response reports both the HTTP host and the SNI observed during the TLS
handshake. The Envoy config permits only one request per upstream connection,
and the check alternates sites repeatedly to verify logical host selection and
the resulting SNI. TLS session-cache behavior is intentionally outside this
scenario.

Start the upstream in the first shell:

```sh
make run-shared-address-upstream
```

Start the shared-address Envoy config in a second shell, using the patched
Envoy:

```sh
make run-shared-address-envoy
```

When overriding the stacked binary, use:

```sh
make run-shared-address-envoy \
  SHARED_ADDRESS_ENVOY_BIN=/path/to/stacked-patched/envoy
```

Run the two requests in a third shell:

```sh
make request-shared-a
make request-shared-b
make check-shared-address
```

Each response reports its independently selected logical site:

```text
site=service-a.test
requested_host=service-a.test
sni=service-a.test

site=service-b.test
requested_host=service-b.test
sni=service-b.test
```

This does not perform reverse DNS or map the address back to a logical name.
The module keeps the `ClusterHostHandle` returned for each logical name and
returns that exact handle from `ChooseHost`. Envoy therefore has two distinct
runtime host objects with the same socket address and different hostnames.

The scenario intentionally adds the hosts in two lifecycle batches:

1. `service-a.test` is added during cluster initialization.
2. `service-b.test` is added after server initialization, while
   `service-a.test` already owns `127.0.0.1:18443`.

This covers the incremental shared-address case. The module keys its host map
by logical name, retains both returned `ClusterHostHandle` values, and never
relies on address lookup to distinguish the hosts. Mutable DNS refresh under a
stable logical host identity is outside this scenario.

See [Cluster host identity and DNS ownership](docs/cluster-host-identity.md) for
the ownership boundary, comparison with Strict DNS and DFP, and a design sketch
for implementing Strict DNS-like host distribution in Go.
