# What FunCache needs to run well on Kubernetes

A specification for the developers of [FunCache](https://github.com/Percona-Lab/FunCache), written for the operator described in [design.md](design.md).
It is based on FunCache commit `0caf1a6` (27.1.2-dev, January 1, 2027). Statements about present behaviour come from reading that source. Items marked **Seen** were then confirmed with the release 27.1.1 on a Kubernetes cluster: [results](phase0-results.md). Where another statement turns out to be wrong, the *required* behaviour still counts.

**Update, January 1, 2027, 20:00: the six P0 items are in `main`** (`cbc0668`) and work with the operator: image, health, draining, start in any order, secrets from files, cluster file. Two things were found while using them:

- **An empty cluster file ends the process** ("fdb.cluster is empty"), while a missing one is waited for. The FoundationDB operator creates its ConfigMap with an empty value first. Please wait for that, too, when `[health]` is on. The operator works around it: it starts no pods until the file has content.
- **After draining, the client sees error 2013 and not 4031** (PyMySQL 1.1, MySQL 8.4, 40 clients): the next statement fails with "Lost connection to MySQL server during query". No transaction was broken. Check whether the packet with 4031 gets lost if the socket is closed right after it, or whether this is only how PyMySQL reports it.

Next in importance for the operator: [9](#9-reload-without-a-restart) (each new tenant replaces all proxies now), [15](#15-export-import-and-removal) (a new tenant with an old name gets old rules), [8](#8-cache-nodes-ready-means-refilled), [10](#10-status-for-programs).

## How to use this

- Each item says what is needed and how to know that it is done. Names of settings, paths and fields are proposals: if another name fits FunCache better, use it and tell us.
- **Nothing may change for people who run FunCache without Kubernetes.** Every new setting is off by default, or its default is today's behaviour, unless the item says otherwise.
- Most of this helps with systemd, Docker and Nomad as well. Nothing should depend on the Kubernetes API: FunCache must not talk to it.
- Every item needs a test, documentation, and a line in `docs/releases.md`.

| | Item | Priority | The operator without it |
|---|---|---|---|
| [1](#1-container-image) | Container image | **P0** | cannot start |
| [2](#2-health-endpoints) | Health endpoints, for proxies and cache nodes | **P0** | cannot tell a working pod from a broken one |
| [3](#3-draining-connections) | Draining connections | **P0** | every update breaks running transactions |
| [4](#4-start-in-any-order) | Start in any order | **P0** | crash loops when FoundationDB is late |
| [5](#5-secrets-from-files) | Secrets from files | **P0** | passwords in the middle of a configuration file |
| [6](#6-cluster-file-of-foundationdb) | Cluster file on a read-only mount, and newer client library | **P0** | needs an init container; clients can hang |
| [7](#7-cache-nodes-a-name-apart-from-the-address) | Cache nodes: a name apart from the address | P1 | a restarted node is found late |
| [8](#8-cache-nodes-ready-means-refilled) | Cache nodes: ready means refilled | P1 | updating all nodes can lose most results |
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

P0 is needed for the first usable version of the operator, P1 before anybody should call it beta. A good order: 1, 2, 4, 5, 6 (small), 3, then P1 as listed.

---

## 1. Container image

**Now:** releases are archives. There is no image.

**Required**
- The release workflow publishes one image for `linux/amd64` and `linux/arm64`, for example `ghcr.io/fundataworks/funcache:27.1.2`. A published version tag never changes. A build of `main` gets its own tag, such as `main-<commit>`.
- It contains the build *with* FoundationDB and `libfdb_c`; the same image runs `serve`, `node` and the CLI.
- It runs as a numeric user that is not root (`USER 1001:1001`), and also as **any other user id**, with a read-only root file system, without capabilities and without privilege escalation: the *restricted* profile of the Pod Security Standards. The only places it writes to are those named in its configuration, and `/tmp`.
- `ENTRYPOINT ["funcache"]`. As process 1 it handles SIGTERM, and nothing in the operator relies on a shell.
- Labels `org.opencontainers.image.version`, `.revision`, `.source`, `.licenses`.
- Small base with regular security updates, such as `debian:12-slim` or distroless with glibc ≥ 2.35. Rebuild when the base has fixes.

**Done when** CI starts the image with `docker run --read-only --user 12345 --cap-drop ALL --security-opt no-new-privileges` on both architectures, as `serve` and as `node`, and queries work.

## 2. Health endpoints

**Seen:** a plain TCP probe on the SQL port can open a connection to the database each time.

**Now:** `/metrics` and `/v1/*` are on the admin address and need the token if that is not local. `funcache node` has no HTTP at all. A probe would need the token in the pod specification, where many can read it.

**Required:** a listener of its own, for both commands, without authentication, and with nothing confidential:

```toml
[health]
# Not set by default.
listen = "0.0.0.0:3381"
# Serve /metrics here as well, without a token. Off by default: it contains names of users and texts of queries.
metrics = false
```

| Path | 200 means | 503 otherwise |
|---|---|---|
| `GET /livez` | the runtime still does its work. Never depends on a database, FoundationDB or another node | stuck: should be killed |
| `GET /readyz` | new connections (or, for a node, requests) should come here | starting, draining, stopping |

The answer is a small JSON with the reasons: `{"ready": false, "reasons": ["draining"]}`.

- **A proxy is ready** when all listeners are bound and reading the rules has been tried once, and it is not draining. **It stays ready when a database or FoundationDB is away.** Otherwise one dead database would take the whole tier of all tenants away, and an outage of FoundationDB, which today no query notices, would become an outage of everything.
- **A cache node is ready** when it has joined the list; see also [8](#8-cache-nodes-ready-means-refilled).
- The listener opens first, before anything that can take time, so that `/livez` answers during a slow start.
- `/metrics` also works for `funcache node`: memory, limit, entries, evictions, connected proxies, results handed over and received, whether FoundationDB answers, whether it is leaving.

**Done when** tests show both endpoints through: start with the database down, start with FoundationDB down, loss of each while running, drain and stop.

## 3. Draining connections

**Now:** after SIGTERM, `serve` lets its cache node leave, writes its accounts and ends. Client connections are cut, also in the middle of a transaction. New ones are accepted until the end.

**Seen:** 40 clients with short transactions while three proxies were replaced: 41 transactions broken, 19 connections refused.

**Required:** SIGTERM starts an orderly end, with

```toml
[shutdown]
# Keep accepting connections for this long after the signal, while load balancers learn that we are going.
delay = "0s"
# Then let sessions finish for at most this long. 0s: cut them, as before.
drain = "0s"
```

1. At once: `/readyz` says 503. Everything else goes on for `delay`, including new connections. Load balancers need some seconds to react, and a refused connection is an error for the application.
   Also at once, give up the roles that one proxy has for all (following the log, leading refreshes, and the like), so that another takes them over without waiting for the lease to end.
2. After `delay`: stop accepting, and close the listeners.
3. Close each session at the first moment when it is idle and not in a transaction, as is done already when the primary changes (`Msg::Leave`). Spread this over the first part of `drain`, about a third, so that thousands of clients do not all log in again in the same second.
4. Sessions in a transaction or a query, with `LOCK TABLES`, an open cursor or `COPY` may finish it, and are then closed. Sessions with other state (temporary tables, `GET_LOCK`, advisory locks, `LISTEN`) are closed last of those that are idle.
5. Tell the client why, in the way its driver understands:
   - PostgreSQL: `FATAL` with `57P01` (`admin_shutdown`).
   - MySQL 8.0.24 or later: the error packet that the server sends before it closes an idle connection, if the client can take it. Otherwise close.
   - MongoDB: new operations get `ShutdownInProgress` (91) with the label for retries, so that drivers repeat them elsewhere.
6. After `drain`: cut what is left, and log how many and whose.
7. A `[node]` in the same process leaves at the same time as 1 to 6, not before.
8. End when all is done, at the latest after `delay + max(drain, node.leave_time)` and 5 seconds. A second signal ends it at once, as today. The exit code is 0.

Metrics: `funcache_draining` (0 or 1), and `funcache_drained_connections_total{how="idle|finished|cut"}`.

**Done when:** 50 clients with short transactions, which connect again after a *clean* close, run through a proxy that is replaced by another one behind a load balancer, and not one transaction fails in the middle. The same for the three protocols. A transaction that outlasts `drain` is cut and counted.

## 4. Start in any order

In Kubernetes all parts start together, and nobody can promise an order. A process that ends because something is missing is started again after pauses that grow to 5 minutes, so it is also missing long after the cause is gone.

**Now:** a proxy starts while the database or FoundationDB is away. But `shared::server::start` returns an error when it cannot read the secret or join the list. So `funcache node` ends, and so does `serve` with a `[node]` section, **Seen**, both, as crash loops, and it contradicts "FunCache is started while FoundationDB is away: it passes everything on" in `docs/deployment.md`.

**Required**
- A cache node waits and tries again, with a pause of up to 5 s and a log line once per minute, until it can join. It is alive, and not ready.
- `serve` with `[node]` serves its clients meanwhile.
- `fdb.cluster_file` does not exist yet: also wait, when `[health]` is on. Otherwise an error as now.
- Names that do not resolve *yet* (`backend.address`, `mirror.address`) are never a reason to end, and each new attempt resolves them again: pods get new addresses all the time. Also verify this for connections of the monitor, for following changes and for refreshes.
- End only for what a restart cannot repair: a wrong configuration, a port in use, files that cannot be read. With one clear line that names the setting.

**Done when** each of database, FoundationDB and DNS starts two minutes late, in all combinations, and all works within 10 s after the last, without a restart.

## 5. Secrets from files

**Now:** passwords and tokens are values in the TOML file. The operator would have to put the whole configuration into a Secret, and could not show or compare it.

**Required**
- For every secret, a second setting with `_file`: `password_file` in `[monitor]`, `[monitor.servers.*]`, `[invalidation]`, `[prefetch]`, `[mirror]` and their forms in groups; `token_file` and `read_token_file` in `[admin]`.
- The same for user names of such accounts: `user_file`. Secrets of database operators contain both, and rotation may change both.
- One newline at the end is ignored. Both forms of the same setting: an error.
- A changed file is used for the next connection, without a restart or a signal. Kubernetes replaces mounted files by changing a symbolic link, so compare the content, every 10 s or before use, and do not watch the inode.
- If a login with the new content fails and the previous one still works, keep using the previous one and report the problem. Secret and database never change at the same moment.
- During a rotation of admin tokens both are valid: a file may have several lines, each a valid token.
- Never log secrets, and never show them in the status, `explain`, `capture` or errors.

## 6. Cluster file of FoundationDB

**Now:** FunCache opens `fdb.cluster_file` directly. The client library rewrites this file when the coordinators change, so the file and its directory must be writable. A mounted ConfigMap or Secret is not.

**Required**
- `fdb.state_dir = "/var/lib/funcache"` (not set by default): FunCache copies the cluster file there and opens the copy. The copy is replaced when the given file has changed since it was last copied, at the start and while running. Otherwise the copy stays, since the client library may have updated it.
- **The client library must include the fix for clients that hang if one coordinator's host name no longer resolves** ([apple/foundationdb#14338](https://github.com/apple/foundationdb/pull/14338), in 7.4.9). Builds use 7.4.8. **Seen:** it matters as soon as additional client libraries are loaded, which the next point asks for: then 7.4.8 never connects, and 7.4.11 does. Without them 7.4.8 works. The FoundationDB operator uses host names for coordinators by default, and in Kubernetes a name that stops resolving is normal. On January 1, 2027, 7.4.9 to 7.4.11 are marked as pre-releases, so decide which to use and test it against servers of 7.4.8.
- Support `FDB_NETWORK_OPTION_EXTERNAL_CLIENT_DIRECTORY` and put the client library of the next FoundationDB version into the image as soon as it is supported there. The FoundationDB operator refuses an upgrade as long as one connected client lacks the new protocol.
- `funcache status` shows the version of the client library and the server.

**Done when** FunCache runs for an hour with its cluster file on a read-only mount while all coordinators are replaced one after another, and a restart afterwards works.

## 7. Cache nodes: a name apart from the address

**Now:** `node.address` is where proxies connect, and also the name from which the share of the keys is calculated. In Kubernetes a restarted pod has a new IP address. With the IP as address, every restart moves all keys (**Seen:** 10% of the results lost where the DNS name lost none). With the DNS name of the pod, proxies may go on trying the old IP until the DNS cache lets go, often 30 s.

**Required:** `node.name`, by default the same as `address`. It alone is used for the calculation and as the key in the list. The operator sets `name = "cache-0"` and `address` to the IP of the pod.

- The record gets a field that older proxies can ignore, or `wire::VERSION` goes up. Say which in the release notes.
- If a record with the same name and a newer `joined` appears, proxies use the new address at once, and the old process, should it still live, may not overwrite the record with its heartbeat.
- Both must be possible from the environment, since all pods share one configuration: accept `${NAME}` in string values of the configuration, **only** for variables that exist (else an error), and with `$${` for a literal `${`. If you prefer not to, `--node-name`, `--node-address` and `--name` on the command line are enough.
- Statuses and metrics show the name.

## 8. Cache nodes: ready means refilled

**Now:** a restarted node gives its results to the others, and takes them back when it returns. If the next node stops before that is done, results are lost. Kubernetes replaces the next pod as soon as this one is *ready*, so *ready* has to mean that the next may go. **Seen:** with 420 MB in three nodes of 256 MB, 45% of the results were lost; with a pause of 15 s after each node, at most 9%.

**Required**
- `/readyz` of a node says 200 when it has joined **and** all other nodes have handed over what belongs to it (`settled` in `NodeStats` says something close to this already), or after `node.ready_wait`, 60 s by default. New clusters and single nodes are ready at once.
- Once ready, it stays ready until it leaves. That another node comes or goes changes nothing.
- While a node is leaving: metrics for the results left to hand over, and a last log line with how many were handed over and how many were not. Expensive results go first, so that what does not fit into `leave_time` is worth least.
- If all nodes are leaving at the same time, which is the end of the cluster, they stop at once and wait for nothing.

**Done when** three nodes, each filled to 60%, are replaced one after another with only `/readyz` as the guide, under load, and at least 95% of the shared results that have not expired are still there.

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
