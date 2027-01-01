# What FunCache needs to run well on Kubernetes

A specification for the developers of [FunCache](https://github.com/Percona-Lab/FunCache), written for the operator described in [design.md](design.md).

**As of January 1, 2027, FunCache `5ee2300`.** Items 1 to 8 are done, thank you. What follows first is what is open now.

## Open now

### Bugs

| | What happens | What should happen |
|---|---|---|
| **B1** | **An empty cluster file ends the process.** A missing one is waited for since `82ffc8b`, but with an empty one `funcache serve` and `funcache node` end at the start: "/etc/funcache/fdb/fdb.cluster is empty" (`ensure!` in `src/cache/cluster_file.rs`). Seen on Kubernetes as a crash loop of all pods: the FoundationDB operator makes its ConfigMap with an empty value first, and fills it in later. Our operator works around it by starting no pods until the file has content; with `clusterFileFrom` it cannot | with `[health]` on, treat empty or incomplete like missing: wait, and say so once per minute |
| **B2** | `docs/shared-cache.md`, "Settings": the paragraph "Nodes can share one configuration file" stands in the middle of the table, so the last two rows are not shown as a table | move it below |

### Requests, the most useful first

| | Item | Why now |
|---|---|---|
| 1 | [9 Reload without a restart](#9-reload-without-a-restart) | every new tenant, changed address and new certificate replaces all proxies and disconnects all clients of all tenants once. Adding and removing groups helps most, then certificates. `funcache check` is small and useful by itself: today, a mistake in the settings of one tenant is only found when a new proxy does not start |
| 2 | [15 Removal of a group's data](#15-export-import-and-removal) | a new tenant with the name of a former one gets its rules, and maybe its results. `purge --server-group` first; export and import can wait |
| 3 | [11 Rules with an owner](#11-rules-with-an-owner) | the base for rules as Kubernetes resources, the main part of version 0.2 of the operator |
| 4 | [10 Status for programs](#10-status-for-programs) | the operator reads `/v1/status` now and passes on texts |
| 5 | [20 Names with several addresses](#20-smaller-items), [12 `KILL` behind a load balancer](#12-kill-and-cancel-behind-a-load-balancer), [16 Memory](#16-memory-within-a-container-limit), [14 Versions](#14-promises-about-versions) | needed before anybody should call it beta |
| 6 | the rest | |

### What the tests with the operator showed

Draining works: about 128,000 transactions of 40 clients while proxies were replaced for a new tenant, a new image, and by scaling, and none was broken. Health endpoints, secrets from files, the read-only cluster file and the image do what the operator needs, in the *restricted* profile and with FoundationDB 8.0.1. All results: [status](status.md). Items 7 and 8 came later; the operator does not use them yet, and we have not tested them.

## How to use this

- Each item says what is needed and how to know that it is done. Names of settings, paths and fields are proposals: if another name fits FunCache better, use it and tell us.
- **Nothing may change for people who run FunCache without Kubernetes.** Every new setting is off by default, or its default is today's behaviour, unless the item says otherwise.
- Statements about present behaviour in the items come from commit `0caf1a6`; those marked **Seen** were confirmed on a Kubernetes cluster with 27.1.1: [results](phase0-results.md).
- Most of this helps with systemd, Docker and Nomad as well. Nothing should depend on the Kubernetes API: FunCache must not talk to it.
- Every item needs a test, documentation, and a line in `docs/releases.md`.

| | Item | Priority or state | The operator without it |
|---|---|---|---|
| [1](#1-container-image) | Container image | done | |
| [2](#2-health-endpoints) | Health endpoints, for proxies and cache nodes | done | |
| [3](#3-draining-connections) | Draining connections | done | |
| [4](#4-start-in-any-order) | Start in any order | done | |
| [5](#5-secrets-from-files) | Secrets from files | done | |
| [6](#6-cluster-file-of-foundationdb) | Cluster file on a read-only mount, and newer client library | done | |
| [7](#7-cache-nodes-a-name-apart-from-the-address) | Cache nodes: a name apart from the address | done | |
| [8](#8-cache-nodes-ready-means-refilled) | Cache nodes: ready means refilled | done | |
| [9](#9-reload-without-a-restart) | Reload without a restart | P1 | a new tenant or certificate disconnects everybody |
| [10](#10-status-for-programs) | Status for programs | P1 | has to guess from texts |
| [11](#11-rules-with-an-owner) | Rules with an owner | P1 | declared and live rules overwrite each other |
| [12](#12-kill-and-cancel-behind-a-load-balancer) | `KILL` and cancel behind a load balancer | P1 | cancelling a query mostly fails with several proxies |
| [13](#13-one-galera-writer-for-all-proxies) | One Galera writer for all proxies | P1 | must go through HAProxy |
| [14](#14-promises-about-versions) | Promises about versions | P1 | cannot decide how to upgrade |
| [15](#15-export-import-and-removal) | Export, import and removal of a group's data | P1 | a deleted tenant leaves its rules to the next one |
| [16](#16-memory-within-a-container-limit) | Memory within a container limit | P1 | guesses, and is killed when wrong |
| [17](#17-logs-as-json) | Logs as JSON | P1 | |
| [18](#18-tls-for-the-admin-interface-and-foundationdb) | TLS for the admin interface and FoundationDB | P2 | |
| [19](#19-maximum-age-of-connections) | Maximum age of connections | P2 | new proxies stay idle after scaling out |
| [20](#20-smaller-items) | Smaller items; the first, names with several addresses, is P1 | P2 | |

P1 is needed before anybody should call the operator beta.

---

## 1. Container image

**Done** in `6033340`: `ghcr.io/percona-lab/funcache:main-<commit>`, and the version for releases.

## 2. Health endpoints

**Done** in `82ffc8b`: `[health]`.

## 3. Draining connections

**Done** in `82ffc8b`: `[shutdown]`.

## 4. Start in any order

**Done** in `82ffc8b`. Open: [B1](#bugs).

## 5. Secrets from files

**Done** in `82ffc8b`: `user_file`, `password_file`, `token_file`, `read_token_file`.

## 6. Cluster file of FoundationDB

**Done** in `82ffc8b` and `cbc0668`: `fdb.state_dir`, client library 8.0.1. Open: [B1](#bugs). Also, when FoundationDB releases the fix for clients with two libraries and a coordinator name that is gone ([#14338](https://github.com/apple/foundationdb/pull/14338)) after 8.0.1, take it: until then, a managed FoundationDB cannot be upgraded safely to the next version while FunCache is connected.

## 7. Cache nodes: a name apart from the address

**Done** in `5ee2300`: `node.name`, `--node-name`, `--node-address`.

## 8. Cache nodes: ready means refilled

**Done** in `5ee2300`: `/readyz` with `refilling`, `node.ready_wait`.

## 9. Reload without a restart

**Now:** every change of the configuration needs a restart, which ends all connections. In a tier with 30 tenants, adding one disconnects the other 30.

**Required:** SIGHUP, `POST /v1/reload`, and optionally by itself:

```toml
# Look at this file and the files it names every so often, and apply changes. 0s = only when asked.
reload_interval = "0s"
```

- The new configuration is checked completely first. If it is wrong, nothing changes, and the status shows the error.
- **Applied while running:**
  - certificates and keys: `[tls]`, `backend.ca`. New connections use the new ones. **Without waiting for a signal**, as with [secrets](#5-secrets-from-files);
  - server groups: added, changed, removed. Adding one touches no other. Removing one drains *its* sessions as in [3](#3-draining-connections);
  - `backend.address`, `monitor`, `invalidation`, `reads`, `mirror`, `prefetch`, `listen` of a group. Sessions on servers that remain are not touched;
  - quotas, `cache.local_size`, `max_connections`, `proxy_protocol_from`, `stats`, `shutdown`, `shared`.
- **Everything else** is kept as it was and reported, as MySQL and PostgreSQL do with settings that need a restart: `"restart_needed": ["threads", "node.size"]`. The operator then restarts one pod after another.
- The status has the SHA-256 of the file that was last applied, and of the one last seen. So the operator knows when a change has arrived in each pod.
- `funcache check -c FILE` validates a file and ends with 0 or 1, without opening ports or connecting to anything.

If this is too much at once: certificates first, then adding and removing groups, then the rest.

## 10. Status for programs

**Now:** `/v1/status` is one object with one server group, and a list of them with several. Problems are texts. Both are fine for people.

**Required:** `GET /v1/state`, always the same form, allowed with `read_token`. Fields are only added within a `format`.

```json
{
  "format": 1,
  "name": "shop-cache-proxy-7d9f-x2x4k",
  "role": "proxy",
  "version": "27.1.2", "tree": "91be…", "wire": 1,
  "started": "2027-01-01T12:00:00Z",
  "config": { "applied": "sha256:…", "seen": "sha256:…", "error": null, "restart_needed": [] },
  "draining": false,
  "connections": { "open": 120, "active": 4, "in_transaction": 2, "max": 10000 },
  "foundationdb": { "configured": true, "available": true, "client": "7.4.11", "server": "7.4.11" },
  "cache_nodes": [ { "name": "cache-0", "address": "10.1.2.3:3390", "available": true, "leaving": false, "settled": true,
                     "bytes": 1, "max_bytes": 2 } ],
  "server_groups": [
    { "name": "shop", "protocol": "mysql", "suspended": false,
      "primary": "db-0:3306", "servers": [ { "address": "db-0:3306", "up": true, "role": "primary", "lag_ms": 0 } ],
      "changes": { "enabled": true, "followed": true },
      "rules": { "version": 17 } }
  ],
  "problems": [
    { "code": "NoPrimary", "severity": "error", "server_group": "shop", "since": "2027-01-01T12:03:00Z",
      "message": "no Galera node is synced and writable" }
  ]
}
```

- `code` is one word in CamelCase from a documented list, and keeps its meaning forever. It becomes the reason of a condition in Kubernetes, and alerts are built on it. At least: `NoPrimary`, `ServerUnreachable`, `MonitorLoginFailed`, `ChangesNotFollowed`, `ChangesLoginFailed`, `FoundationDBUnavailable`, `CacheNodeUnavailable`, `NoCacheNodes`, `ConfigInvalid`, `RestartNeeded`, `SecretUnreadable`, `CertificateExpiring`, `OtherWireVersion`.
- The number of problems of each code is also a metric: `funcache_problems{code, db_cluster}`.
- `name` is a new setting for the process (default: host name). It appears beside the random id wherever that is shown now.
- It answers within 1 s, also while databases and FoundationDB are away.

## 11. Rules with an owner

**Why:** rules come from two sides. Some are declared in Git, as Kubernetes objects. Others are set live, by a DBA in an incident or by an assistant over MCP, which is one of the best parts of FunCache. Other operators have no good answer: MaxScale's and ProxySQL's delete live changes at the next synchronization.

**Required**
- Each rule and quota can have an `owner`, a short text. Without it, the rule is live. `funcache rules`, the API and MCP show it, `explain` too.
- `PUT /v1/rules/owned/{owner}?server_group=G`, with the whole desired set in the form of `Rules`. In one transaction: create and change those, delete rules of *this* owner that are missing in the set, and **touch no others**. The answer says what changed. Calling it again with the same set changes nothing and wakes nobody up.
- **The same rule exists without this owner:** 409 with the list, and nothing is changed. With `?take_over=true` the owner gets them.
- **Somebody wants to change an owned rule** with the CLI, API or MCP: refused, with a message that names the owner: "This rule is managed by `k8s:shop/rules`. Change it there, or use --force; then it lasts until the next synchronization." With `--force` it is done. Assistants get no way to force over MCP.
- **Except for emergencies:** `suspended` of a group or user, and `blocked` of a query, can always be set live, and then win over the owned value until taken back live. Store them apart from the owned rule. Who stops a bad query at night must not see it return two minutes later.
- `GET /v1/rules` has a version that grows with each change, and accepts `If-Match` for changes, so that two writers notice each other.
- `[admin] live_rules = "allow" | "deny"`, per group, for those who want everything from Git. `deny` refuses all live changes but the emergencies above.
- Present data stays valid: old rules have no owner.
- Rules by the **text** of the query: accept `"sql": "SELECT … WHERE id = ?"` and `"database"` in place of the 16 digits, and answer with the id. People cannot review an id in Git. Say in the documentation whether ids stay the same across releases; if not, this is the only form that can be declared.

**Done when** live and owned rules with the same and different keys, two proxies, and a synchronization every second for a minute end in the right state, with no live rule lost.

## 12. KILL and cancel behind a load balancer

**Now:** a proxy translates `KILL 12345` and PostgreSQL's cancel requests with tables in its own memory (`conn_ids`, `cancel`). Both arrive on a *new* connection. Behind a Kubernetes Service with three proxies, that is another proxy in two of three cases, and the request fails (**Seen:** 6 of 6). This breaks `Ctrl-C` in the clients and `setQueryTimeout` in JDBC, while the query goes on loading the database.

**Required:** with FoundationDB configured, a proxy that gets a request for a connection it does not know finds the one that has it, and passes it on.

- A connection id must be enough to find the proxy, for example some of its bits are a number that each proxy reserves in FoundationDB. Ids must be unique among the living proxies anyway: now two proxies give out the same ones (**Seen**), and `KILL` with the id of a connection elsewhere could hit another one here.
- For PostgreSQL the key is made by the server. Either give clients a key of our own, or ask all proxies.
- The way between proxies can use TLS and the secret as cache nodes do. If it needs a listener, document the port for the network policy.
- The privileges are those of the one who asks, as now.
- If the other proxy is gone, the answer is the same as for an unknown id.
- MongoDB: say in the documentation what several proxies behind one address mean for cursors and transactions, which must stay with one proxy (`loadBalanced=true`, in `design-mongodb.md`). If they fail today, this is **P1 as well**: a Service is how everybody will connect.

**Done when** each of three proxies can cancel a query that runs through each other one, for MySQL and PostgreSQL.

## 13. One Galera writer for all proxies

**Now:** `keep_or_first` in `topology.rs` keeps the last primary, or takes the first usable one. Each proxy decides for itself. After node 1 was away for a while, the old proxies stay with node 2, and one that starts now takes node 1. Then two nodes get writes, which leads to conflicts and failed commits.

**Required:** with FoundationDB, the proxies of a server group agree on the writer: the first choice is stored, all follow it, and it changes only when that node is not usable. Without FoundationDB or while it is away, as now. `funcache servers` says where the choice comes from.

The same for every other case in which several servers could be the primary and only the history of one proxy decides.

**Also:** let the user fix the writer from outside, since HAProxy of the Percona operator, which other applications may use, makes its own choice: `backend.writer = "first"` always prefers the first usable server of the list, and goes back to it. This is what that HAProxy does.

## 14. Promises about versions

An update replaces one pod after another, so for some minutes two versions work together. The operator has to know whether that is allowed.

**Required**
- A written promise in `docs/releases.md`: proxies and cache nodes of two releases that follow each other work together and share results, or the release says that they do not. Then each uses only nodes of its own kind, without errors, as `docs/shared-cache.md` says.
- The same for the data in FoundationDB: a new version reads what the old one wrote, **and the old one can go on, or be installed again**, while both run. A format that the old one cannot read is used only after `funcache upgrade-state` was called, or from the release after the next.
- `funcache --version --json`: `{"version", "tree", "wire", "state", "fdb_client", "fdb_api", "protocols"}`.
- A new field in a record never makes an older proxy drop the record or panic.
- CI runs the last release and the new build together: a mixed cluster with load, in both orders of the update, and one way back.

## 15. Export, import and removal

**Required**
- `funcache export > file` and `funcache import file`: rules with owners, limits and emergency settings, for one group or all. Optionally usage records. For backups, for moving to another cluster, and for "I have tried this live, now put it into Git".
- `funcache purge --server-group G`: removes everything of this group from FoundationDB: rules, flushes, usage, savings, positions in the log, invalidation marks. Refuse while a proxy still serves it. Otherwise a new tenant with the name of a former one gets its rules, and possibly its cached results.
- `funcache purge --everything`: all keys below `fdb.prefix`, for a cluster that is deleted while FoundationDB stays.
- Both also over HTTP, and as a command that needs only the cluster file, since all proxies may be gone already.

## 16. Memory within a container limit

**Now:** `cache.local_size` is well kept, and the overhead is documented as "about 15 MB, and 14 KB for each connection", "more in a container with a hard limit if large results pass through", and for nodes "somewhat more". In a container, too much means that the process is killed with all its connections.

**Required**
- `memory.limit = "auto"` (not set by default; or a size). `auto` is the limit of the cgroup, v2 and v1. FunCache stays below it: local cache, node, connections, results on their way, queues of mirrors and refreshes.
- When it comes close, in this order: shrink the caches below their set size, stop refreshes and mirroring, pass large results on without collecting them, and refuse new connections with the error for too many. It logs this and reports the problem `MemoryShort`.
- `cache.local_size` and `node.size` also accept a part of this limit: `"60%"`.
- Say in the documentation which container limit belongs to a given `local_size`, `node.size` and number of connections, and keep it true with a test.
- `trace_status` reports the memory of the machine from `/proc/meminfo`; in a container it should be the limit.

**Done when** the image runs for an hour with a limit of 512 MB, `auto`, 2,000 connections, results from 1 KB to 8 MB, and is not killed.

## 17. Logs as JSON

- `FUNCACHE_LOG_FORMAT=json`, or a setting: one object per line with `time` (RFC 3339), `level`, `message`, and, where they apply, `server_group`, `user`, `server`, `cache_node`, `connection`. Default as now.
- `FUNCACHE_LOG` can be changed while running: `PATCH /v1/log`, until the next restart.
- No values from queries at level `info` and above.

## 18. TLS for the admin interface and FoundationDB

- `[admin.tls] cert, key`, reloaded like the others. With them, tokens no longer cross the network of the cluster in the open. Also for `/metrics` on `[health]`, if set.
- TLS to FoundationDB with its own settings (`FDB_TLS_CERTIFICATE_FILE`, `FDB_TLS_KEY_FILE`, `FDB_TLS_CA_FILE`, `FDB_TLS_VERIFY_PEERS`): the client library can do it. Test and document it. Who can read FoundationDB can read all shared results, so this is the door that matters most.

## 19. Maximum age of connections

- `connection_max_age = "0s"` (off): a session that is older is closed when it is idle and not in a transaction, exactly as in step 3 of [draining](#3-draining-connections). With up to 10% of chance, so that they do not go together.
- Without this, a proxy that was added gets no work from applications with a connection pool, and scaling out does not help.

## 20. Smaller items

- **`backend.address` with a name that has several addresses (P1)**, such as a headless Service: treat them as a list, and look again every few seconds. The operator does not know how a database is run, by which operator or on which machines. This finds new members everywhere, without a change of the configuration. Certificates are still checked against the name that was configured.
- **Metrics for autoscaling:** one gauge from 0 to 1 that says how busy a proxy is, `funcache_load`, from processor time against the limit of the container and connections against `max_connections`.
- **Time of certificates:** `funcache_certificate_expires_seconds{file}`.
- **Warm start:** a new proxy may fetch its most used results from the cache nodes before it is ready, for at most a few seconds. Worth it only if measurements say so.

---

## Not needed

So that nobody builds it: FunCache need not know the Kubernetes API, elect leaders by it, find databases by labels, create database accounts, or make certificates. The operator does these.

## When you are done with a part

Tell us the version or commit, the final names, and what differs from this page. The operator's end-to-end tests use exactly the scenarios under *Done when*.
