# What FunCache needs to run well on Kubernetes

For the developers of [FunCache](https://github.com/Percona-Lab/FunCache), from the [operator](design.md).

**As of January 2, 2027, FunCache `aa39994`, which is to become 27.1.3: B3, B4, R1 to R3, R6 and R7 are done and [tested](#3cec7b5-and-aa39994-before-the-release). Nothing here has to hold up the release.**

## Open now

| | What | Why |
|---|---|---|
| **R8** | Small: take an **empty** `FUNCACHE_SKIP_INVALID_GROUPS` as not set. Now FunCache ends with `invalid value '' for '--skip-invalid-groups'` | Compose files and templates often give `${NAME:-}`, which is empty. Our operator always gives `true`, so it does not need this |
| **R4** | Take the fix for clients with two libraries and a coordinator name that is gone ([#14338](https://github.com/apple/foundationdb/pull/14338)) when FoundationDB releases it after 8.0.1 | until then, a managed FoundationDB cannot be upgraded safely while FunCache is connected |
| **R5** | Optional: a **warm start**. A new proxy fetches its most used results from the cache nodes before it is ready, for a few seconds at most. Only if measurements say that it helps | |

### `3cec7b5` and `aa39994` before the release

With the image `main-3cec7b55c01c` and version 0.1.0 of the operator, on three machines; the last three rows with `main-aa3999492732`, on one.

| | Result |
|---|---|
| A whole tier from 27.1.2 to this, cache nodes first, under load | 33,625 transactions, none broken, 49 s |
| A tenant added, given a wrong setting, repaired and deleted under load | 17,768 transactions, nobody disconnected |
| B3: a password file and a CA that come later | in use within 2.5 s, with a look each second. The error is in the log once |
| R1 | `error_group` and `errors` are right for misspelt settings, missing files and ports that are taken, for several groups at once as well |
| R2: start and reload with a wrong group | the others work, also when settings for all of them change at the same time. Repaired groups come back by themselves. In a new tier on Kubernetes, the right group answers and the wrong one shows its mistake |
| R3: 12 sessions one after another, two replicas | 5 and 7 |
| The primary of three MySQL servers killed, another promoted by hand | writes again after 1.3 s |
| A port that stays taken, tried again 10 times a second for a minute | memory grew by 1 MB at most, no more open files |
| `overview` over MCP, `funcache_problems` | show `GroupInvalid` |
| R6: the variable | 27.1.2 ignores it. `true`, `1`, `yes` and `on` switch it on, also if the file says `false`; `false` and `0` do not. Counts for reloads, too |
| R6 on Kubernetes: two proxies of 27.1.2 with the variable, updated, a tenant with a mistake added, then both proxies deleted | both new ones started and the right tenant answers. The other one works 6 s after its repair |
| R7: mistakes for all groups and in one group at once, with `local_size = "40%"` | both with the right line |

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
| 9 | Reload without a restart | 27.1.2 | tested: no client was disconnected. B3: `3cec7b5` |
| 10 | State for programs | 27.1.2 | tested. R1: `3cec7b5` |
| 11 | Rules with an owner | 27.1.2 | tested |
| 12 | `KILL` and cancel behind a load balancer, `loadBalanced=true` | 27.1.2 | tested |
| 13 | One Galera writer for all proxies, `backend.writer` | 27.1.2 | not tested here |
| 14 | Promises about versions | 27.1.2 | tested from 27.1.2 to `aa39994` |
| 15 | Export, import and removal | 27.1.2 | removal tested |
| 16 | Memory within a container limit | 27.1.2 | used, not tested at the limit |
| 17 | Logs as JSON | 27.1.2 | tested |
| 18 | TLS for the admin interface and FoundationDB | 27.1.2 | admin interface tested; FoundationDB not used yet |
| 19 | Maximum age of connections | 27.1.2 | tested |
| 20 | Names with several addresses, `funcache_load`, time of certificates | 27.1.2 | names tested |
| B3, B4, R1, R2, R3, R6, R7 | Failed reloads are tried again; the group with the mistake; `skip_invalid_groups`, also as a variable; a random replica; right lines | after 27.1.2 | tested with `3cec7b5` and `aa39994` |

## Not needed

So that nobody builds it: FunCache need not know the Kubernetes API, elect leaders by it, find databases by labels, create database accounts, or make certificates. The operator does these.
