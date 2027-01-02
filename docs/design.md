# Design of the FunCache operator

**Version 0.1 is built, January 2, 2027**: [what works and was tested](status.md). This document also describes what comes later; the [plan](#plan) says when.

An operator that runs [FunCache](https://github.com/Percona-Lab/FunCache) on Kubernetes through its whole life: install, configure, connect to databases, secure, watch, scale, update, pause, and remove. Apache 2.0.

What FunCache itself has to learn for this is in [funcache-requirements.md](funcache-requirements.md); "FC 3" below means item 3 there.

## In short

- **Three resources:** `FunCacheCluster` (the tier: proxies, cache nodes, FoundationDB), `FunCacheServerGroup` (one database or tenant behind it), `FunCacheRules` (caching rules and limits from Git).
- **Proxies** are a Deployment, or a DaemonSet for a cache on every Kubernetes node. **Cache nodes** are a StatefulSet.
- **A cache tier of its own, for databases from anywhere:** run by any operator, on virtual machines, in a cloud service, in another cluster. The operator deploys FunCache and never a database. An address is enough to connect one; for databases of well-known operators and cloud services it can look up address and certificates itself.
- **Every server group gets a Service of its own** on the usual port of its database, so an application changes only the host name.
- **FoundationDB** is run by its own operator, or you bring a cluster. We do not write another FoundationDB operator. **Only a coordinated tier needs it:** several standalone proxies work side by side without.
- **The operator is not needed while nothing changes.** If it is down, pods still drain, hand over, restart and follow failovers: that is in FunCache and plain Kubernetes.
- It is a project of its own, not a Percona product. Where Percona operators have good conventions, it follows them, so that it is familiar to their users, and it has the status fields that OpenEverest needs. OpenEverest gets a provider of its own later.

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
                                 │              │                          (from anywhere)
                                 ▼              ▼
                       cache nodes        FoundationDB
                       (StatefulSet)      (its operator, or external)
```

| Topology | When | How |
|---|---|---|
| **Standalone** | a cache without anything else to run | any number of proxies, each with its own cache, rules and limits. No cache nodes, no FoundationDB |
| **Coordinated tier** | one shared cache, one set of rules and limits | Deployment of proxies, cache nodes, FoundationDB |
| **Local cache and tier** | answers in tens of microseconds | `proxy.mode: PerNode`: a proxy on each Kubernetes node, behind the same Services |

**Why a DaemonSet and not a sidecar.** A Service can prefer the proxy on the same node. That gives almost all of the gain of a local cache: FunCache measured 0.07 ms with a socket and 0.09 ms with TCP on one machine, and we measured 0.09 ms through such a Service, against 0.45 ms to another machine. It needs no injection into application pods, no `hostPath` (which even the *baseline* security profile forbids), and one cache serves all pods of the node.
There is a second reason: a sidecar would need access to FoundationDB and the cache nodes from application pods, and **who can read FoundationDB can read all shared results of all tenants**. A sidecar makes sense for a single trusted application; we document how to write one by hand, and automate it only if people ask.

Proxy and cache node in one process, as FunCache also allows, is not offered: Kubernetes places separate pods well enough, and they can grow separately.

## Resources

Group `funcache.fundataworks.com`, version `v1alpha1`. All are namespaced.

### FunCacheCluster (`fcc`)

```yaml
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheCluster
metadata:
  name: cache
spec:
  crVersion: 0.1.0              # filled in by the operator if empty
  image: ghcr.io/percona-lab/funcache:27.1.3
  pause: false

  proxy:
    size: 3
    mode: Deployment            # or PerNode: 0.2
    localCache: 512Mi
    maxConnections: 5000
    resources: {requests: {cpu: "1", memory: 1Gi}, limits: {memory: 1Gi}}
    drain: {delay: 10s, timeout: 60s}
    autoscaling: {enabled: false, minSize: 3, maxSize: 10, targetCPU: 70}    # 0.2

  cacheNodes:
    size: 3
    memory: 4Gi                 # for results; the limit of the container is calculated from it
    leaveTime: 30s              # calculated from memory if empty

  foundationdb:                 # exactly one of these, or the section is left out
    managed: {redundancy: double, storage: {size: 10Gi}, deletionPolicy: Retain}
    # clusterRef: {name: fdb}                       a FoundationDBCluster that exists already
    # clusterFileFrom: {secretKeyRef: {name: fdb, key: fdb.cluster}}

  tls:
    mode: Auto                  # cert-manager if issuerRef is set, else our own authority; or Secret, Off
    issuerRef: {}
  admin: {mcp: read}            # full, read or off
  monitoring: {podMonitor: Auto}
  networkPolicy: {enabled: true}

  configuration: |              # anything else, in FunCache's own TOML
    [cache]
    compress = "auto"
```

`proxy` and `cacheNodes` both take the usual settings of Percona operators: `image`, `resources`, `affinity` with `antiAffinityTopologyKey`, `tolerations`, `nodeSelector`, `topologySpreadConstraints`, `priorityClassName`, `labels`, `annotations`, `serviceAccountName`, and `podTemplatePatch` for everything else, such as sidecars.

`configuration` is merged below what the operator sets. A setting that belongs to the operator, such as `listen`, is refused with its name.

### FunCacheServerGroup (`fcg`)

```yaml
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata:
  name: shop
spec:
  clusterRef: {name: cache}     # cannot be changed
  protocol: mysql               # what FunCache has to speak: mysql (also MariaDB), postgresql, mongodb

  backend:
    hosts: ["db1.example.com:3306", "db2.example.com:3306"]    # anything that the proxies can reach
    # hostsFrom: {secretKeyRef: {name: shop-db, key: host}}    or a ConfigMap: where others publish the address
    # clusterRef: {apiGroup: postgresql.cnpg.io, kind: Cluster, name: shop}    a database of an operator we know
    tls: {mode: verify, caSecretRef: {name: shop-db-ca, key: ca.crt}}

  monitor:      {credentialsSecretRef: {name: shop-funcache-monitor}}     # names of the keys can be set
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
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheRules
metadata:
  name: shop-rules
spec:
  serverGroupRef: {name: shop}
  queries:
    - sql: "SELECT id, name, price FROM products WHERE featured = ? ORDER BY rank"
      database: shop
      ttl: 30s
    - {id: 2c0c9e3f7a514b7e, databaseTimeout: 10m, databaseRunning: 1}
  tables: [{name: "shop.prices", ttl: 5s, hard: true}]
  users:  [{name: reports, ttl: 5m}]
  userLimits: [{name: reports, databaseRunning: 2}]
```

**Live and declared rules live side by side.** DBAs and AI assistants change rules while looking at the effect, and Git holds what should last. Each declared rule carries its owner in FunCache (FC 11):

| | |
|---|---|
| A live rule that no resource names | stays. The operator never deletes it |
| Somebody changes a declared rule live | refused with the name of the owner; `--force` holds until the next synchronization |
| A resource names a rule that exists live | condition `Conflict`, nothing is changed, until `takeOver: true` |
| Two resources name the same rule | the first one has it, the other gets `Conflict` |
| Emergency: suspend a user, block a query | always possible live, and stays until taken back live |
| A live rule proved good | `funcache export` prints it. Later as a `FunCacheRules` |

FunCache compares by content and not only by name, after each change and every 30 seconds.

## How things work

### FoundationDB

It holds rules, limits, usage and the list of cache nodes: little data, but all proxies need it. It is required for cache nodes, and for proxies that should act as one. Without it, each proxy is on its own, and `status.mode` says `Standalone`.

- **External or existing:** a reference, and we only read it.
- **Managed:** the operator creates a small `FoundationDBCluster` if that CRD is installed. If it is not, the condition `FoundationDBReady=False` with the reason `FoundationDBOperatorMissing` shows the command for installing it. We look for the CRD at run time and use untyped objects, so our operator has no dependency on it.
- **Why not our own StatefulSet?** It is easy to start and hard to keep: changing coordinators, excluding members before removal, and updates in which all processes must restart together. That operator has tens of thousands of lines because of this.
- **Size:** three pods with `double`, each both storage and log. The default of that operator would be 14 pods with 8 GB each. Three worked [in our test](phase0-results.md).
- **Three Kubernetes nodes are enough** ([tested](phase0-results.md#solved-three-machines-are-enough)). The FoundationDB operator starts a new member before it removes the old one, and without help the new one can come to the wrong machine and get stuck. So:
  - a spread rule allows one member for each machine, does not count those that are leaving, and makes a replacement for a lost machine wait for a new one;
  - ordinary changes restart members where they are (`podUpdateStrategy: Delete`), and need no additional place;
  - replacements are started by our operator and not by the automatic ones of the FoundationDB operator, since the label has to come first. It replaces a member if its machine is gone from the Kubernetes cluster, or if it has failed for 2 hours;
  - while a replacement waits for a machine, `FoundationDBReady` stays true with the reason `Degraded`.
- Several `FunCacheCluster`s can use one FoundationDB, each with a prefix made from namespace and name.
- **Deleting** a `FoundationDBCluster` deletes its data. So with `Retain`, the default, it stays when the `FunCacheCluster` goes, and the operator says so in an event.

Without FoundationDB, a rule that is set live holds in one proxy only, and is lost with its pod. Limits count for each proxy. What is in the resources, and comments in queries, hold everywhere. So do `FunCacheRules`, which the operator gives to each proxy.

### Changing the configuration

Secrets are mounted as files (FC 5), names and addresses of pods come from the environment (FC 7). FunCache applies what it can by itself (FC 9), and the operator looks at the state of each pod: has it the new checksum, and does it need a restart? Only then are pods replaced. So **adding a tenant or renewing a certificate disconnects nobody.**

- The file of the proxies is in the same Secret as the passwords and certificates that it names, so both change in the same moment. The ConfigMap has a copy for people, and the settings that the proxies used last.
- The kubelet may take more than a minute to notice a changed Secret. An annotation on the pods makes it look at once.
- FunCache takes a file as a whole or not at all. If it refuses one, the operator puts back the settings of the group that is to blame, and remembers what was refused.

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
- Cache nodes without FoundationDB are refused by the API server (CEL). Any number of proxies is allowed.

### Updates

1. **The operator** is updated first. Changes that would restart pods depend on `crVersion`, so nothing restarts until you raise it.
2. **FunCache** is updated by changing `image`: cache nodes first, then proxies, each step only if the one before is healthy. If a pod does not become ready, it stops with `Stalled` and the old ones go on.
3. Two releases that follow each other work together (FC 14). Once FunCache says which jumps it allows (FC 14), the operator refuses the others.

There is no automatic choice of versions, and no version service.

### Pause and removal

`pause: true` scales proxies and cache nodes to zero. Applications lose this way to the database, so `Available` becomes false; FoundationDB and everything declared stay.

Removal: proxies drain, cache nodes end at once. Removing a server group closes its Service, drains its sessions and purges its data, so that a later group of the same name starts clean, unless its `deletionPolicy` is `Retain`. A finalizer, `funcache.fundataworks.com/data`, holds the resource until then. A Job does it, because there may be no proxy any more. `FunCacheRules` have a finalizer as well, which takes their rules out of FunCache. Both let go if the cluster is gone.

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
  version: 27.1.3
  proxy:      {size: 3, ready: 3, updated: 3}
  cacheNodes: {size: 3, ready: 3, updated: 3}
  conditions: [Ready, Available, Progressing, FoundationDBReady, TLSReady, Healthy]
```

A `FunCacheServerGroup` has `Ready`, `Accepted`, `Applied`, `BackendReachable` and `ChangesFollowed`; `FunCacheRules` has `Ready`, with the reasons `Synced`, `Conflict` and `Invalid`. **A problem of one database makes its group not ready, and never the cluster**, because other tenants are not concerned.

### Databases from anywhere

The tier and the databases have separate lives: either can be created, updated, moved or removed without the other. All that connects them is what a `FunCacheServerGroup` says:

| | Needed | |
|---|---|---|
| Address | always | one or several: a Service, pods, host names, IP addresses, the endpoint of a cloud service, a load balancer. Written down, or read from a Secret or ConfigMap in which something else publishes it |
| Protocol | always | FunCache has to know which language to speak on this port. It is the only thing that differs between databases here |
| Certificate authority | to check the server | a Secret, with any name of the key |
| Monitoring account | to follow a failover and to read from replicas | not needed if one address always leads to the primary |
| Account for reading the log | for results that end when their data changes | otherwise they end with their TTL |

- **The accounts are created by whoever runs the database**, unless a reference (below) is told to do it.
- **A change of an address or a Secret is followed**, whoever made it. So moving a database from a virtual machine to an operator is a change of one field, and the applications notice nothing but a new connection.
- **Names with several addresses**, such as a headless Service, count as a list of servers (FC 20). This finds new members with every operator and with plain DNS, without code for any of them.
- **Outside the Kubernetes cluster:** the database has to allow the addresses from which pods connect, usually those of the Kubernetes nodes or a NAT gateway. Our network policies leave outgoing connections to databases open.

**References to other operators and cloud services** are a convenience on top, as is usual for operators. With `backend.clusterRef` the operator reads the resource of the database and takes from it the address, the certificate authority and, where there is one, a suitable account.

- **Always optional.** All that a reference finds can be written by hand, with the same result. No CRD of another operator has to be installed.
- **Only for connecting.** The operator never creates, sizes, updates or deletes a database. If the database goes, the group says `BackendReachable=False` and waits.
- **Small and separate:** each kind is one file with one function, from the resource to an address and Secrets, that reads untyped objects. So no release of ours depends on one of theirs. Good candidates: CloudNativePG, the Percona operators, mariadb-operator; for cloud services, the resources of AWS Controllers for Kubernetes, Config Connector and Crossplane, which publish address and password in a Secret, so `hostsFrom` often is enough.
- **Accounts:** if an operator has a way to declare users that two can write to safely, `createUsers: true` may use it. Off by default, since the account for the log can read all data.

**Recipes** in the documentation cover the rest, and the same ground by hand: address, Secret and statements for the accounts, for each common operator, cloud service, and a server on a virtual machine.

### OpenEverest

Version 2.0 (December 31, 2026) has `Provider` and `Instance`. There are two ways to fit in:

1. **A provider of its own, `provider-funcache`**, whose instance refers to a database instance, or to an address outside OpenEverest. One provider for all databases, and independent releases. What knows about OpenEverest's databases is in the provider; the operator gets an address and Secrets. `provider-ducklake` refers to other instances in this way already. **This is the plan.**
2. **A kind of `proxy` in the provider of each database.** Nicest in the user interface, but it ties the tier to one database, and each provider has to change. Possible later with the same operator.

What it asks for is in this design from the start: `observedGeneration`, `Available` apart from `Ready`, labels that reach the pods and are never in selectors, pause, host and port in the status, explicit images, nothing written back into `spec` except `crVersion`, a Helm chart that works as a subchart, and the Go types as a small module of their own.

Known limits there: its user interface has no way to choose another instance, and it does not expose custom users.

## Building it

- **Go, kubebuilder, controller-runtime** in the versions of the Percona operators (0.25). Three controllers, one process, leader election.
- **Layout:** `api/v1alpha1` (own module), `internal/controller`, `internal/funcache` (client of its API, configuration as TOML), `config`, `deploy` (`bundle.yaml`, `cw-bundle.yaml`, `cr.yaml`), `charts/funcache-operator`, `charts/funcache`, `e2e-tests` (kuttl).
- **Tests:** unit tests; envtest for what the controllers create; kuttl on a real cluster for the scenarios below, with a client that counts every failed transaction:
  install, each topology, each protocol, databases run by an operator, on a machine outside the cluster and behind a single address, moving from one to another, failover of the database, new image, new certificate, tenant added and removed, scaling both ways, draining a Kubernetes node, killing any pod, FoundationDB away, operator away, pause, removal, restricted security, network policies.
- **Where:** nothing heavy on workstations. A temporary build machine, and temporary clusters with three nodes, created and deleted by a script, all with one label. GitHub Actions for unit tests, envtest and images.

## Plan

| | What | Needs from FunCache |
|---|---|---|
| **0. Try the risky parts** ([done](phase0-results.md)) | three-pod FoundationDB with its operator; FunCache against it with host names as coordinators; handover of cache nodes in a StatefulSet; a Service that prefers the same node | 1 |
| **1. Version 0.1** | `FunCacheCluster`, `FunCacheServerGroup` with databases from anywhere; standalone and tier; all protocols that FunCache has; TLS, policies, draining, scaling, updates, pause, removal; bundle and Helm chart. Since January 2 also `FunCacheRules` and changes without restart | done |
| **2. Version 0.2** | `PerNode`, autoscaling as a part of the resource, alerts, TLS to FoundationDB, first `clusterRef` kinds and recipes for common databases | – |
| **3. Version 0.3** | groups in other namespaces, PMM | – |
| **4. OpenEverest** | `provider-funcache` | – |
| Only if asked for | injected sidecars, OLM, rules through a user interface | |

FunCache is experimental, and so is this. `v1alpha1` may change without conversion until 0.3.

## Decisions

| | Decided |
|---|---|
| Separate tier | the operator deploys FunCache and never a database; references to other operators are optional |
| Three machines | enough for a managed FoundationDB |
| FoundationDB | required for the coordinated tier only. Standalone proxies, also several, work without |
| A group and its cluster | in one namespace at first; others come with 0.3 |
| Names | API group `funcache.fundataworks.com`. The repository and the images stay in Percona-Lab until FunCache itself moves |
