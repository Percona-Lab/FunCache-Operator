# Design of the FunCache operator

**Status: proposal for review, January 1, 2027.** Nothing is built yet. Decisions that are still open are [at the end](#open-decisions).

An operator that runs [FunCache](https://github.com/Percona-Lab/FunCache) on Kubernetes through its whole life: install, configure, connect to databases, secure, watch, scale, update, pause, and remove. Apache 2.0.

What FunCache itself has to learn for this is in [funcache-requirements.md](funcache-requirements.md); "FC 3" below means item 3 there.

## In short

- **Three resources:** `FunCacheCluster` (the tier: proxies, cache nodes, FoundationDB), `FunCacheServerGroup` (one database or tenant behind it), `FunCacheRules` (caching rules and limits from Git).
- **Proxies** are a Deployment, or a DaemonSet for a cache on every Kubernetes node. **Cache nodes** are a StatefulSet.
- **Every server group gets a Service of its own** on the usual port of its database, so an application changes only the host name.
- **FoundationDB** is run by its own operator, or you bring a cluster. We do not write another FoundationDB operator. One proxy alone needs none.
- **The operator is not needed while nothing changes.** If it is down, pods still drain, hand over, restart and follow failovers: that is in FunCache and plain Kubernetes.
- It looks and behaves like a Percona operator, with status fields that OpenEverest needs. OpenEverest gets a provider of its own later.

## What we learned from others

Read in source on January 1, 2027; nothing was run.

| Project | What we take | What we avoid |
|---|---|---|
| **Percona operators** (PS, PXC, PSMDB, PG) | `crVersion`, `pause`, `unsafeFlags`, per-component sections, `status.state`, finalizers, `bundle.yaml` and cluster-wide variant, Helm charts, kuttl tests | Proxies there are a part of the database resource and stop with it. None has a hook for draining. A tier for many databases cannot belong to one of them |
| **OpenEverest 2.0** | Its provider contract: `observedGeneration`, *available* separate from *converged*, stable reasons, labels on pods, pause that keeps data, images per component | Version 1 (`DatabaseCluster`): only critical fixes until the end of 2027 |
| **ProxySQL operator** ([proxysql-on-k8s](https://github.com/ProxySQL/proxysql-on-k8s)), the closest relative | Pods and configuration in separate resources; changes without restart; count of proxies in sync | Draining is off by default. Synchronizing deletes what was set live, and compares only keys |
| **MaxScale** in mariadb-operator | Reference to a database *or* a plain list of servers | A change of the resource deletes everything that was made in the GUI |
| **CloudNativePG** `Pooler` | A small resource beside the database; application passwords are never copied; "what you do not name is left alone" | |
| **Vitess operator** | Lock server either managed or external | Changes that wait for a release without saying so; fixed size of etcd; pod settings added one field at a time |
| **TiDB operator v2** | A generic patch for pods; hot reload or restart as a choice; draining that a new scale-up can take back; surge for TiProxy | 36 resource types. Their v1 had one huge type. We need neither |
| **Scylla, ECK, Valkey operators** | Move data away first, then remove the pod | About 3,000 lines for that in ECK. FunCache does it by itself on SIGTERM, so we need almost none |
| **Cloud SQL Proxy operator, Istio, Linkerd** | If we ever inject sidecars: native sidecars, only in the same namespace | A webhook in the way of every pod; updates of the operator that restart applications |
| **FoundationDB operator** | We use it | Its Helm chart is in the repository but not published, so we cannot bundle it with a good conscience |

## Overview

```
 application pods ──► Service shop-cache        :3306 ─┐
                      Service shop-cache-reads  :3306 ─┤   FunCacheCluster "cache"
 application pods ──► Service reports-cache     :5432 ─┤
                                                       ▼
                            proxies (Deployment or DaemonSet) ───────────► databases
                                 │              │                          (operators, VMs, RDS …)
                                 ▼              ▼
                       cache nodes        FoundationDB
                       (StatefulSet)      (its operator, or external)
```

| Topology | When | How |
|---|---|---|
| **Standalone** | development, one small application | `proxy.size: 1`, no cache nodes, no FoundationDB |
| **Tier** | the default | Deployment of proxies, cache nodes, FoundationDB |
| **Local cache and tier** | answers in tens of microseconds | `proxy.mode: PerNode`: a proxy on each Kubernetes node, behind the same Services |

**Why a DaemonSet and not a sidecar.** A Service can prefer the proxy on the same node. That gives almost all of the gain of a local cache: FunCache measured 0.07 ms with a socket and 0.09 ms with TCP on one machine. It needs no injection into application pods, no `hostPath` (which even the *baseline* security profile forbids), and one cache serves all pods of the node.
There is a second reason: a sidecar would need access to FoundationDB and the cache nodes from application pods, and **who can read FoundationDB can read all shared results of all tenants**. A sidecar makes sense for a single trusted application; we document how to write one by hand, and automate it only if people ask.

Proxy and cache node in one process, as FunCache also allows, is not offered: Kubernetes places separate pods well enough, and they can grow separately.

## Resources

Group `funcache.percona.com`, version `v1alpha1`. All are namespaced.

### FunCacheCluster (`fcc`)

```yaml
apiVersion: funcache.percona.com/v1alpha1
kind: FunCacheCluster
metadata:
  name: cache
spec:
  crVersion: 0.1.0              # filled in by the operator if empty
  image: ghcr.io/percona-lab/funcache:27.1.2
  pause: false
  updateStrategy: RollingUpdate # or OnDelete
  unsafeFlags: {}               # proxySize, cacheNodeSize, foundationdbSize

  proxy:
    size: 3
    mode: Deployment            # or PerNode
    localCache: 512Mi
    maxConnections: 5000
    resources: {requests: {cpu: "1", memory: 1Gi}, limits: {memory: 1Gi}}
    drain: {delay: 10s, timeout: 60s}
    autoscaling: {enabled: false, minSize: 3, maxSize: 10, targetCPU: 70}

  cacheNodes:
    size: 3
    memory: 4Gi                 # for results; the limit of the container is calculated from it
    leaveTime: 30s              # calculated from memory if empty

  foundationdb:                 # exactly one of these, or the section is left out
    managed: {size: 3, redundancy: double, storage: {size: 10Gi}, deletionPolicy: Retain}
    # clusterRef: {name: fdb}                       a FoundationDBCluster that exists already
    # clusterFileFrom: {secretKeyRef: {name: fdb, key: fdb.cluster}}

  tls:
    mode: Auto                  # cert-manager if it is there, else our own authority; or Secret, Off
    issuerRef: {}
  admin: {mcp: read}            # full, read or off
  monitoring: {podMonitor: Auto, queryMetrics: true}
  networkPolicy: {enabled: true}

  configuration: |              # anything else, in FunCache's own TOML
    [cache]
    compress = "auto"
```

`proxy` and `cacheNodes` both take the usual settings of Percona operators: `image`, `resources`, `affinity` with `antiAffinityTopologyKey`, `tolerations`, `nodeSelector`, `topologySpreadConstraints`, `priorityClassName`, `labels`, `annotations`, `podDisruptionBudget`, `gracePeriod`, `serviceAccountName`, `sidecars`, and `podTemplatePatch` for all that we forgot.

`configuration` is merged below what the operator sets. A setting that belongs to the operator, such as `listen`, is refused with its name.

### FunCacheServerGroup (`fcg`)

```yaml
apiVersion: funcache.percona.com/v1alpha1
kind: FunCacheServerGroup
metadata:
  name: shop
spec:
  clusterRef: {name: cache}     # cannot be changed
  protocol: mysql               # mysql, postgresql, mongodb

  backend:
    hosts: ["shop-mysql-0.shop-mysql:3306", "shop-mysql-1.shop-mysql:3306"]
    # clusterRef: {kind: PerconaServerMySQL, name: shop}       version 0.2, see below
    tls: {mode: verify, caSecretRef: {name: shop-ssl, key: ca.crt}}

  monitor:      {credentialsSecretRef: {name: shop-funcache-monitor}}     # keys: username, password
  invalidation: {enabled: true, credentialsSecretRef: {name: shop-funcache-log}}
  reads:        {enabled: true, maxLag: 10s, fallback: primary}

  expose: {type: ClusterIP, port: 3306}
  limits:                       # first values; FunCacheRules and live changes count more
    group: {sharedSize: 2Gi, databaseRunning: 50}
    everyUser: {maxConnections: 100}
  configuration: ""             # more TOML for this group
```

- **Its Service** is `shop-cache` (name of the group and the cluster), and `shop-cache-reads` for replicas. Behind them is a port of the proxies that the operator assigns and keeps in the status. So ten MySQL databases can all be on port 3306, and FunCache's groups that share a port by user name are not needed.
- **Application passwords never pass through the operator.** Applications log in with their database accounts, as before. Only the accounts of FunCache itself are in Secrets.
- A group is a tenant, and its resource a unit for RBAC: a team can own its group without touching the tier. In the first version it is in the namespace of its cluster; groups in other namespaces need explicit permission by the cluster, and come later.

### FunCacheRules (`fcr`)

```yaml
apiVersion: funcache.percona.com/v1alpha1
kind: FunCacheRules
metadata:
  name: shop-rules
spec:
  serverGroupRef: {name: shop}
  liveRules: Allow              # Deny: everything must come from Git
  queries:
    - name: front-page
      sql: "SELECT id, name, price FROM products WHERE featured = ? ORDER BY rank"
      database: shop
      ttl: 30s
    - {name: monthly-report, id: 2c0c9e3f7a514b7e, databaseTimeout: 10m, databaseRunning: 1}
  tables: [{name: "shop.prices", ttl: 5s, hard: true}]
  users:  [{name: reports, ttl: 5m}]
  limits: {users: [{name: reports, databaseRunning: 2}]}
```

**Live and declared rules live side by side.** DBAs and AI assistants change rules while looking at the effect, and Git holds what should last. Each declared rule carries its owner in FunCache (FC 11):

| | |
|---|---|
| A live rule that no resource names | stays. The operator never deletes it, and reports how many there are |
| Somebody changes a declared rule live | refused with the name of the owner; `--force` holds until the next synchronization |
| A resource names a rule that exists live | condition `Conflict`, nothing is changed, until `takeOver: true` |
| Two resources name the same rule | the older one has it, the other gets `Conflict` |
| Emergency: suspend a user, block a query | always possible live, and stays until taken back live |
| A live rule proved good | `funcache export` prints it as a `FunCacheRules` |

The comparison is by content and not only by name, after each change and every 5 minutes.

## How things work

### FoundationDB

It holds rules, limits, usage and the list of cache nodes: little data, but all proxies need it. It is required for more than one proxy, for `PerNode`, and for cache nodes.

- **External or existing:** a reference, and we only read it.
- **Managed:** the operator creates a small `FoundationDBCluster` if that CRD is installed. If it is not, the condition `FoundationDBReady=False` with the reason `FoundationDBOperatorMissing` shows the command for installing it. We look for the CRD at run time and use untyped objects, so our operator has no dependency on it.
- **Why not our own StatefulSet?** It is easy to start and hard to keep: changing coordinators, excluding members before removal, and updates in which all processes must restart together. That operator has tens of thousands of lines because of this.
- **Size:** three pods with `double`, each both storage and log. The default of that operator would be 14 pods with 8 GB each. *That three are enough follows from reading the source; it is the [first thing to test](#plan).*
- Several `FunCacheCluster`s can use one FoundationDB, each with a prefix made from namespace and name.
- **Deleting** a `FoundationDBCluster` deletes its data. So with `Retain`, the default, it stays when the `FunCacheCluster` goes, and the operator says so in an event.

Without FoundationDB, rules set live are lost with the pod, since a standalone proxy has no volume. The status says so. Those in `FunCacheRules` come back.

### Changing the configuration

One ConfigMap has the configuration, Secrets are mounted as files (FC 5), names and addresses of pods come from the environment (FC 7). FunCache applies what it can by itself (FC 9), and the operator looks at the state of each pod: has it the new checksum, and does it need a restart? Only then are pods replaced. So **adding a tenant or renewing a certificate disconnects nobody.**

Until FC 9 is there, the checksum is an annotation of the pods, and each change replaces them one by one.

### Replacing and removing pods

| | Proxies | Cache nodes |
|---|---|---|
| Kind | Deployment or DaemonSet, 1 more and 0 fewer | StatefulSet, one at a time, in order |
| On SIGTERM | not ready; 10 s for the load balancers; sessions end between transactions; the rest is cut after 60 s (FC 3) | hands its results to the others |
| The next one goes when | this one is ready | this one is ready, which means **refilled** (FC 8) |
| `terminationGracePeriodSeconds` | `delay + timeout` and 15 s | `leaveTime` and 15 s |
| PodDisruptionBudget | at most 1 away | at most 1 away |

All of it happens in the pod, so draining a Kubernetes node or an eviction is as gentle as an update by the operator. `leaveTime` is calculated as if 1 Gbit/s were available, unless set.

**Clients do see a closed connection** when a proxy is replaced, as with any proxy. It happens between transactions, and connection pools open a new one.

### Scaling

- Proxies: `proxy.size`, `kubectl scale`, or autoscaling by processor time. Long-lived connections stay where they are, so a new proxy fills slowly (FC 19).
- Cache nodes: `cacheNodes.size`; results move to where they belong. A new `memory` replaces one after another. They are not scaled automatically: memory pays off over hours, not minutes.
- More than one proxy without FoundationDB is refused by the API server (CEL), as is less than 2 cache nodes without `unsafeFlags`.

### Updates

1. **The operator** is updated first. Changes that would restart pods depend on `crVersion`, so nothing restarts until you raise it.
2. **FunCache** is updated by changing `image`: cache nodes first, then proxies, each step only if the one before is healthy. If two pods in a row do not become ready, it stops with `UpgradeStalled` and the old ones go on.
3. Two releases that follow each other work together (FC 14). The operator refuses jumps and downgrades that the release does not allow, unless `unsafeFlags` says otherwise.

There is no automatic choice of versions, and no version service.

### Pause and removal

`pause: true` scales proxies and cache nodes to zero. Applications lose this way to the database, so `Available` becomes false; FoundationDB and everything declared stay.

Removal: proxies drain, cache nodes end at once. Finalizers, all optional as in other Percona operators: `funcache.percona.com/delete-ssl`, `funcache.percona.com/purge-data` (rules and usage in a FoundationDB that stays). Removing a server group closes its Service, drains its sessions and purges its data, so that a later group of the same name starts clean. A finalizer that cannot finish because FoundationDB is gone gives up after 5 minutes with an event.

### Security

- **Pods** fit the *restricted* profile: not root, read-only, no capabilities, no token of the Kubernetes API.
- **Network policies** are on by default: FoundationDB and the cache nodes can be reached only by proxies, cache nodes and the operators. This is the separation between tenants, not a nicety. Where the network plugin does not enforce policies, they do nothing, and the documentation says so clearly.
- **TLS** to clients and databases. Certificates from cert-manager, or from an authority that the operator makes. Names of all Services are in them.
- **The admin interface** has two generated tokens (full and read) in the Secret `<cluster>-admin`. MCP is `read` by default, unlike in FunCache alone.
- **The operator** has rights in its own namespace, or in all with the cluster-wide variant. It needs no admission webhook: validation is CEL in the CRDs.

### Watching it

PodMonitor and alerts if Prometheus' CRDs are there, FunCache's Grafana dashboard in the Helm chart, and events for everything that restarts or refuses something. Alerts come from the stable problem codes (FC 10). PMM: as an external service, later.

### Status

```yaml
status:
  observedGeneration: 4
  state: ready                  # initializing, ready, updating, paused, stopping, error
  host: shop-cache.default.svc  # of a server group
  port: 3306
  version: 27.1.2
  proxy:      {size: 3, ready: 3, updated: 3, inSync: 3}
  cacheNodes: {size: 3, ready: 3, updated: 3, memory: 12Gi}
  conditions: [Ready, Available, Progressing, FoundationDBReady, ConfigurationApplied, TLSReady]
```

A `FunCacheServerGroup` has `Ready`, `BackendReachable`, `ChangesFollowed`; `FunCacheRules` has `Applied`, `Conflict`, and the number of live rules. **A problem of one database makes its group not ready, and never the cluster**, because other tenants are not concerned.

### Beside Percona's database operators

From version 0.2, `backend.clusterRef` names a cluster, and the operator finds addresses and certificates:

| Operator | Connect to | Certificate authority |
|---|---|---|
| MySQL (PS) | the MySQL pods, FunCache follows the primary | `<c>-ssl`, `ca.crt` |
| XtraDB Cluster (PXC) | `<c>-haproxy`, until all proxies agree on one writer (FC 13) | `<c>-ssl`, `ca.crt` |
| MongoDB (PSMDB) | `<c>-mongos`, or the members of the replica set | `<c>-ssl`, `ca.crt` |
| PostgreSQL (PG) | `<c>-primary` and `<c>-replicas` | `<c>-cluster-ca-cert`, `root.crt` |

**Accounts.** The existing `monitor` users do not suffice for following changes, since they may not read the log. All four operators can create users from `spec.users`, so the documentation has a ready piece for each. With `createUsers: true` ours adds them by server-side apply, for PS and PG. For PXC it does not, because its list cannot be edited by two writers safely.

To be tested for each: is the binary log in the format that is needed; does `REPLICATION` arrive through `options` in PG; do change streams work with the roles in PSMDB.

### OpenEverest

Version 2.0 (December 31, 2026) has `Provider` and `Instance`. There are two ways to fit in:

1. **A provider of its own, `provider-funcache`**, whose instance refers to a database instance. One provider for all databases, and independent releases. `provider-ducklake` refers to other instances in this way already. **This is the plan.**
2. **A kind of `proxy` in the providers of PXC, PostgreSQL and so on.** Nicest in the user interface, but each provider has to change. Possible later with the same operator.

What it asks for is in this design from the start: `observedGeneration`, `Available` apart from `Ready`, labels that reach the pods and are never in selectors, pause, host and port in the status, explicit images, nothing written back into `spec` except `crVersion`, a Helm chart that works as a subchart, and the Go types as a small module of their own.

Known limits there: its user interface has no way to choose another instance, and it does not expose custom users.

## Building it

- **Go, kubebuilder, controller-runtime** in the versions of the Percona operators (0.25). Three controllers, one process, leader election.
- **Layout:** `api/v1alpha1` (own module), `internal/controller`, `internal/funcache` (client of its API, configuration as TOML), `config`, `deploy` (`bundle.yaml`, `cw-bundle.yaml`, `cr.yaml`), `charts/funcache-operator`, `charts/funcache`, `e2e-tests` (kuttl).
- **Tests:** unit tests; envtest for what the controllers create; kuttl on a real cluster for the scenarios below, with a client that counts every failed transaction:
  install, each topology, each protocol, failover of the database, new image, new certificate, tenant added and removed, scaling both ways, draining a Kubernetes node, killing any pod, FoundationDB away, operator away, pause, removal, restricted security, network policies.
- **Where:** nothing heavy on workstations. A temporary build machine, and temporary clusters with three nodes, created and deleted by a script, all with one label. GitHub Actions for unit tests, envtest and images.

## Plan

| | What | Needs from FunCache |
|---|---|---|
| **0. Try the risky parts** | three-pod FoundationDB with its operator; FunCache against it with host names as coordinators; handover of cache nodes in a StatefulSet; a Service that prefers the same node | 1 |
| **1. Version 0.1** | `FunCacheCluster`, `FunCacheServerGroup` with `hosts`; standalone and tier; TLS, policies, draining, scaling, updates, pause, removal; bundle and Helm chart. MySQL first, then PostgreSQL | P0 |
| **2. Version 0.2** | `FunCacheRules`, changes without restart, `PerNode`, autoscaling, `clusterRef` to Percona operators | 7 to 16 |
| **3. Version 0.3** | MongoDB, groups in other namespaces, `createUsers`, PMM | 12 for MongoDB |
| **4. OpenEverest** | `provider-funcache` | – |
| Only if asked for | injected sidecars, OLM, rules through a user interface | |

FunCache is experimental, and so is this. `v1alpha1` may change without conversion until 0.3.

## Open decisions

| | Question | Proposal | Otherwise |
|---|---|---|---|
| 1 | API group | `funcache.percona.com`, like `ps.percona.com`. Hard to change later | a neutral one, such as `funcache.io` |
| 2 | FoundationDB operator as a prerequisite for the tier | yes, installed by one documented command | FunCache gets another store for rules and the list of nodes, such as Kubernetes itself or etcd. More work there, one large dependency fewer |
| 3 | Where images are | `ghcr.io/percona-lab` | `docker.io/perconalab`, as for Percona's other test images |
| 4 | Which database first | MySQL with Percona's operator for it, then PostgreSQL | |
| 5 | A group and its cluster in one namespace at first | yes | namespaces of tenants from the start: RBAC and Secrets need more thought |
