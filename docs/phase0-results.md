# First tests on Kubernetes

January 1, 2027. FunCache 27.1.1 (release build) on k3s 1.37.4, three machines with 4 CPUs and 16 GB, private network. FoundationDB 7.4.8 with its operator 2.41.0; MySQL 8.4.13 in a pod as the database from outside. Three proxies, three cache nodes (256 MB each), all under the *restricted* security profile with user id 12345. Scripts: [tests/phase0](../tests/phase0).

**Single runs**, to find out what works at all. Not benchmarks.

| Question | Result |
|---|---|
| Does FunCache run with the *restricted* profile, read-only, as any user? | **Yes**, with an init container that prepares the configuration and a writable copy of the cluster file |
| Are three pods enough for FoundationDB? | **Yes.** `storage: 3`, all other classes `-1`: healthy, `double`, goes on without one machine, about 40 MB of memory each when nearly idle. Starting took 4 minutes, because the first `configure new` came before the pods were ready and the operator tried again only after 73 s |
| Can FoundationDB replace a member on three machines? | **Not reliably.** See [below](#foundationdb-on-exactly-three-machines) |
| Does a Service keep connections on the same machine? | **Yes.** `trafficDistribution: PreferSameNode`: 60 of 60. A cached answer took 0.09 ms from the proxy on the same machine, 0.45 ms from another one, and 0.78 ms from the database (medians) |
| What happens to clients when all proxies are replaced? | 40 clients with short transactions: **41 transactions broken** (35 at `COMMIT`, 6 before), 11 failures at `BEGIN`, 19 refused connections; 24,106 succeeded. FC 3 |
| Do shared results survive when all cache nodes are replaced? | **Depends on how full they are.** See [below](#replacing-cache-nodes). FC 8 |
| Does `KILL QUERY` work through a Service? | Through the same proxy 3 of 3, **through another one 0 of 6** (error 1094, and the query runs on). Two proxies had given out the same connection id. FC 12 |
| Start while FoundationDB is away | A proxy serves its clients. `funcache node`, and `serve` with `[node]`, **end and are restarted again and again**. FC 4 |
| One host name of three coordinators is gone | Works as FunCache is now. With additional client libraries (`FDB_NETWORK_OPTION_EXTERNAL_CLIENT_DIRECTORY`) 7.4.8 **never connects**, 7.4.11 does. FC 6 |
| A coordinator is replaced while proxies run, with a writable copy of the cluster file | All proxies followed, with both client versions, and the copies were updated. FoundationDB was not available to them for about 2 s |
| TCP probes on the SQL port | Each can open a connection to the database: 52 in 20 s from 6 proxies while it was starting, about 0.6 per second later. FC 2 |

## Replacing cache nodes

`kubectl rollout restart`, readiness is an open port. Results of 30 KB, a proxy with an empty local cache reads all of them before and after.

| | Results | Took | Had to be made again |
|---|---|---|---|
| nearly empty nodes, DNS name as address | 1,500 (45 MB) | 13 s | 0 |
| nearly empty nodes, **IP of the pod** as address | 1,500 | 15 s | 147 (10%) |
| nodes more than half full | 14,000 (420 MB) | 15 s | **6,315 (45%)** |
| the same, but 15 s pause after each node | 14,000 | 44 s | at most 1,208 (9%) |

Every node said that it had handed over all it had. The losses come from stopping the next node before this one has its results back. In the last run the nodes were nearly full with results of earlier runs, and some were pushed out before the restart as well, so 9% is an upper bound.

## FoundationDB on exactly three machines

To replace a member, the operator starts a fourth pod first. It only *prefers* a machine without a member. Here the new pod came to a machine that had one, and the operator got no further: `Could only select 2 processes, but 3 are required`. The database stayed available. When we made it start another pod on the free machine, by closing the other two to new pods, the coordinators changed 2 minutes later: it waits that long after each change, for safety.

### Solved: three machines are enough

The second test, the same day, with a spread rule in the pods of FoundationDB ([fdb3.yaml](../tests/phase0/fdb3.yaml)): at most one member for each machine, always counting three machines (`minDomains: 3`), and **members that are leaving do not count**. They get the label `funcache.fundataworks.com/leaving` before their removal is asked for. So the new member fits only on the machine that is about to be free.

| | What happened | Time |
|---|---|---|
| A member is replaced as planned | The new one started on the same machine as the old one, took over as coordinator, and the old one was removed | 5 minutes, nearly all of it safety pauses of the FoundationDB operator |
| A machine is lost for good | The replacement **waited** and did not go to one of the two others. 40 s after an empty machine had joined, the new member ran there | all done 5 minutes after the machine had joined |

At the end `fdbcli` said: three coordinators on three machines, healthy, goes on without one. The operator reported the database as available all the time; we did not measure this with a client in these two runs.

**What does not work:** required anti-affinity in place of the spread rule. Kubernetes applies it in both directions, so the rule of the *leaving* member keeps the new one away, label or not.

With two of three machines left, FoundationDB goes on, but cannot lose another one. The third has to come back or be replaced, as with any system of three.
