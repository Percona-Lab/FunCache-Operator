# What FunCache needs to run well on Kubernetes

For the developers of [FunCache](https://github.com/Percona-Lab/FunCache), from the [operator](design.md).

**As of January 2, 2027, FunCache 27.1.3: all that was asked for is done and [tested](#2713), except for R4, which waits for FoundationDB, and the optional R5. New are R9 and R10, found with 27.1.3.**

## Open now

| | What | Why |
|---|---|---|
| **R9** | **A problem in `/v1/state` when TLS to the database fails.** **Seen** with `backend.tls = "verify"`, without `[monitor]`, and a certificate that does not have the name of the server: every client gets error 1105, `problems` is empty, and `primary` has the server. Only the log says why: `TLS to the server: invalid peer certificate: certificate not valid for name ...`. That text should be in the problem, as it is for a refused connection (`ServerUnreachable`), or with a code of its own. The same for an authority that is not the right one | the operator, dashboards and assistants say that all is well, and nobody can work. This is the most usual mistake when somebody switches verification on |
| **R10** | **A `backend.ca` (or `mirror.ca`) without any certificate is a mistake**, not an empty list. Now it is accepted without a word, at the start and while running, and every connection fails afterwards (see R9). **And a file that was replaced by a damaged one is a problem**, such as `SecretUnreadable`. Now `problems` is empty, FunCache goes on with what it has read before, and the next start fails. The message (`base64 decode error: InvalidCharacter(33)`) should name the setting and the file | somebody learns of it when a proxy restarts, maybe weeks later. The operator checks this itself from now on, but others have the same |
| **R4** | Take the fix for clients with two libraries and a coordinator name that is gone ([#14338](https://github.com/apple/foundationdb/pull/14338)) when FoundationDB releases it after 8.0.1 | until then, a managed FoundationDB cannot be upgraded safely while FunCache is connected |
| **R5** | Optional: a **warm start**. A new proxy fetches its most used results from the cache nodes before it is ready, for a few seconds at most. Only if measurements say that it helps | |

### 27.1.3

On three machines, with the operator of this day, which uses `FUNCACHE_SKIP_INVALID_GROUPS` and `errors`. Before that, `3cec7b5` and `aa39994` with version 0.1.0 of the operator.

| | 27.1.3 |
|---|---|
| A whole tier from 27.1.2, under load | 43,098 transactions, none broken, 43 s |
| A tenant added, given a wrong setting, repaired and deleted under load | 33,060 transactions, nobody disconnected |
| A new tier with a right and a wrong group | starts, the right one answers; the wrong one works 6 s after its repair |
| Two groups with mistakes at once, in a running tier | each has its own message and its settings from before |
| The authority of a database changes: both in the file, then a new certificate | used without a restart. It works |
| R8: an empty variable | counts as not set |

Before the release:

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
| 9 | Reload without a restart | 27.1.2 | tested: no client was disconnected. B3: 27.1.3 |
| 10 | State for programs | 27.1.2 | tested. R1: 27.1.3 |
| 11 | Rules with an owner | 27.1.2 | tested |
| 12 | `KILL` and cancel behind a load balancer, `loadBalanced=true` | 27.1.2 | tested |
| 13 | One Galera writer for all proxies, `backend.writer` | 27.1.2 | not tested here |
| 14 | Promises about versions | 27.1.2 | tested from 27.1.2 to 27.1.3 |
| 15 | Export, import and removal | 27.1.2 | removal tested |
| 16 | Memory within a container limit | 27.1.2 | used, not tested at the limit |
| 17 | Logs as JSON | 27.1.2 | tested |
| 18 | TLS for the admin interface and FoundationDB | 27.1.2 | admin interface tested; FoundationDB not used yet |
| 19 | Maximum age of connections | 27.1.2 | tested |
| 20 | Names with several addresses, `funcache_load`, time of certificates | 27.1.2 | names tested |
| B3, B4, R1, R2, R3, R6, R7, R8 | Failed reloads are tried again; the group with the mistake; `skip_invalid_groups`, also as a variable; a random replica; right lines; empty variables | 27.1.3 | tested |

## Not needed

So that nobody builds it: FunCache need not know the Kubernetes API, elect leaders by it, find databases by labels, create database accounts, or make certificates. The operator does these.
