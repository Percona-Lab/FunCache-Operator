# What FunCache needs to run well on Kubernetes

For the developers of [FunCache](https://github.com/Percona-Lab/FunCache), from the [operator](design.md).

**As of January 2, 2027, FunCache 27.1.2. Everything that was asked for here is done, except for the optional warm start. Thank you.** The operator uses nearly all of it, and [the two were tested together](status.md). What follows is what we found while doing that.

## Open now

### Bugs

| | What happens | What should happen |
|---|---|---|
| **B3** | **With `reload_interval`, a reload that failed is not tried again.** If the new configuration names a file that is not there yet, such as `monitor.password_file` or `backend.ca`, the reload fails, rightly. But when the file comes, nothing happens: FunCache waits for another hash of the configuration itself (`look` in `src/reload.rs` compares with `seen`, which is also set after a failure). The process keeps its old settings until somebody asks. **Seen** with the image 27.1.2: the error stayed 8 s after the file had come, also after `touch`, and `POST /v1/reload` repaired it at once. Kubernetes updates each mounted Secret and ConfigMap at a time of its own, so this order is usual there. Our operator avoids it by keeping everything in one Secret | try again at each interval while the last attempt has failed, or when a file that the configuration names has changed. Log it only if the error is a different one |
| **B4** | `docs/running.md`: an empty line splits the table at the top, so its last three rows (logs, TLS, connection pools) are not shown as a table. Below, "an operator is being designed": it exists | |

### Requests, the most useful first

| | What | Why |
|---|---|---|
| **R1** | **Say which server group an error in the configuration belongs to**, always, and for programs: for example `config.error_group` in `/v1/state`, `null` if it is not about a group. Now, "group shop: …" is in the text for some errors. For an unknown or misspelt setting it has only a line number: `TOML parse error at line 20, column 1 … unknown field \`colour\``. If easy: all groups with errors, and not only the first | the operator takes back the settings of the tenant who made the mistake, so that the others can go on changing theirs. Without the name it has to take back all that have changed since the last time |
| **R2** | **Start without the groups that are wrong**, as a choice: `[reload] skip_invalid_groups = true`, or whatever fits. The others work, and the wrong ones are a problem `GroupInvalid` in `/v1/state`. The same for a reload | when a process starts, one mistake of one tenant ends it for all of them. The operator can only put back settings that worked once, so a new tier with one wrong group does not start |
| **R3** | **Among replicas with equally few sessions, take a random one.** `replica()` in `src/topology.rs` takes the first one. **Seen:** 12 of 12 sessions one after another went to the same of two replicas | with many proxies and few sessions in each, all of them choose the same replica |
| **R4** | Take the fix for clients with two libraries and a coordinator name that is gone ([#14338](https://github.com/apple/foundationdb/pull/14338)) when FoundationDB releases it after 8.0.1 | until then, a managed FoundationDB cannot be upgraded safely while FunCache is connected |
| **R5** | Optional: a **warm start**. A new proxy fetches its most used results from the cache nodes before it is ready, for a few seconds at most. Only if measurements say that it helps | |

## How to use this

- Names of settings, paths and fields are proposals: if another name fits FunCache better, use it and tell us.
- **Nothing may change for people who run FunCache without Kubernetes.** New settings are off by default.
- Nothing should depend on the Kubernetes API: FunCache must not talk to it.
- Every item needs a test, documentation, and a line in `docs/releases.md`.
- When you are done with a part, tell us the version or commit, the final names, and what differs from this page.

## Done

The full text of each item is in the [history of this file](https://github.com/Percona-Lab/FunCache-Operator/blob/275234a/docs/funcache-requirements.md). "Tested" means with the operator on a cluster; otherwise we rely on FunCache's own tests.

| | Item | Since | Here |
|---|---|---|---|
| 1 | Container image | 27.1.2 | tested |
| 2 | Health endpoints | 27.1.2 | tested |
| 3 | Draining connections | 27.1.2 | tested |
| 4 | Start in any order; B1, empty cluster file | 27.1.2 | tested |
| 5 | Secrets from files | 27.1.2 | tested |
| 6 | Cluster file on a read-only mount, client library 8.0 | 27.1.2 | tested |
| 7 | Cache nodes: a name apart from the address | 27.1.2 | tested |
| 8 | Cache nodes: ready means refilled | 27.1.2 | tested: nothing was lost |
| 9 | Reload without a restart | 27.1.2 | tested: no client was disconnected. Open: B3 |
| 10 | State for programs | 27.1.2 | tested. Open: R1 |
| 11 | Rules with an owner | 27.1.2 | tested |
| 12 | `KILL` and cancel behind a load balancer, `loadBalanced=true` | 27.1.2 | tested |
| 13 | One Galera writer for all proxies, `backend.writer` | 27.1.2 | not tested here |
| 14 | Promises about versions | 27.1.2 | tested from 27.1.2 to `6631323` |
| 15 | Export, import and removal | 27.1.2 | removal tested |
| 16 | Memory within a container limit | 27.1.2 | used, not tested at the limit |
| 17 | Logs as JSON | 27.1.2 | tested |
| 18 | TLS for the admin interface and FoundationDB | 27.1.2 | admin interface tested; FoundationDB not used yet |
| 19 | Maximum age of connections | 27.1.2 | tested |
| 20 | Names with several addresses, `funcache_load`, time of certificates | 27.1.2 | names tested |

## Not needed

So that nobody builds it: FunCache need not know the Kubernetes API, elect leaders by it, find databases by labels, create database accounts, or make certificates. The operator does these.
