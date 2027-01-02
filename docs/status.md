# Status of version 0.1.0

January 2, 2027. Experimental: `v1alpha1` may change, and nobody has run this in production.

## What was tested

On three machines (4 CPUs and 16 GB each) with k3s 1.37, FunCache 27.1.2, FoundationDB 8.0.1 and its operator 2.41.0. Each was run once or twice, by hand, with the [scripts](../tests/e2e). The lost machine, the failed member and the image that does not exist are from the day before, with FunCache `main-cbc06685aca5`; what does them in the operator has changed little since. "Clients" are 40 connections with short MySQL transactions, which connect again when they are closed.

| | Result |
|---|---|
| Three standalone proxies, no FoundationDB | ready after 4 s |
| Coordinated tier, all from nothing | clients can connect after less than a minute, all is ready after 3 minutes: that long FoundationDB takes |
| Security profile *restricted* | the whole tier, with FoundationDB |
| MySQL 8.4, PostgreSQL 18, MongoDB 8 | queries through the tier. Certificates verified with MySQL and PostgreSQL |
| Shared results | the same query of 20 clients ran twice on the database |
| Results end when data changes (MySQL) | within a second, which is when we looked |
| A tenant added, given a wrong setting, repaired and deleted, and another one changed meanwhile | 32,193 transactions, and **no client was disconnected**. A new tenant can connect after 6 s, with a new certificate that has its name. The wrong setting reached nobody else |
| A setting that needs new proxies (`threads`) | 36,614 transactions, none broken. Each client was disconnected once, between transactions |
| A new image, cache nodes first | 48,398 transactions, none broken, the same. 72 s |
| An image that does not exist | stopped at the first cache node; 28,108 transactions, nobody noticed. Went on with a good image |
| Proxies 3 → 5 → 2, cache nodes 3 → 2, then a proxy and a cache node deleted with the operator switched off | 34,647 transactions, none broken |
| Cache nodes of 256 MB, 65% full of results of 30 KB, replaced one after another | 44 s. Of 15,000 queries afterwards, 92 went to the database, and 162 before |
| A group deleted, and a new one with its name | gone after 12 s, or 49 s if the tier was paused right before. The new one had no rules of the old one |
| `FunCacheRules` | a rule that was set live is a conflict, then taken over; a forced change is taken back; a blocked query stays blocked; deleted with the resource |
| `KILL QUERY` from each of three proxies for a session of each other one, and Ctrl-C in `psql` through the Service | 9 of 9, and 6 of 6 |
| Three replicating MySQL servers behind one name, without FoundationDB; the primary killed and another promoted by hand | writes again after a second |
| MongoDB through three proxies, `loadBalanced=true` | 20 results of 3,000 documents, read in parts, all complete |
| `connectionMaxAge: 10s` | an idle connection was closed within 12 s |
| A new tier whose only group has a wrong setting | does not start, and says which setting; runs once it is repaired |
| Admin interface with TLS | the operator and `curl` ask it. Nobody scraped the metrics |
| Network policies | a pod elsewhere reaches the Services, and neither cache nodes nor FoundationDB |
| Certificates of cert-manager, PodMonitor | made. Nobody scraped the metrics |
| Pause and back, removal | as described |
| A Kubernetes node with a FoundationDB member is lost for good, and no other is there | after 5 minutes the operator asks for a replacement, which waits. 5 minutes after an empty machine had joined, all three copies were complete. The tier reported ready in every look, one in 20 seconds |
| A FoundationDB member fails for good on a healthy machine (`replaceAfter: 1m`) | the new one started on the same machine; done 4½ minutes later |
| Helm, for one namespace only, in place of the bundle | took over the running tier without touching a pod |
| The tier deleted and made again | ready after 9 s on the FoundationDB that had stayed, with the rule from before |
| Proxies with a full cache of 64 MB, 24 clients, results up to 400 KB | at most 93 of 174 MiB used |

The files of the release were tried once more after they had been built: `bundle.yaml`, `foundationdb-operator.yaml`, and the chart from its address.

The API, and what the operator does with mistakes, with Secrets that change or are missing, and with names that are taken, is tested on each commit against a real API server.

## After 0.1.0, not released yet

With [FunCache 27.1.3](funcache-requirements.md#2713), on the same kind of machines:

- **A mistake of one tenant does not keep a new tier from starting.** Needs FunCache 27.1.3; 27.1.2 works as before.
- FunCache names the groups with mistakes, so nobody else's changes are taken back with theirs.
- **Fixed:** a damaged certificate in `backend.tls.caSecretRef` of one tenant was passed on, and every proxy of the tier that started afterwards ended again and again. Now the tenant's status says so, and the former one stays in use. Anything else that is no certificate is found as well; with that, the tenant's connections failed while its state was `ready`.
- An update of the operator from 0.1.0 replaces the proxies once, one after another: 29,200 transactions, none broken, each client disconnected once between transactions.

## What is missing

| | Until then |
|---|---|
| TLS between FunCache and FoundationDB | network policies. Who can read FoundationDB can read all shared results |
| Alerts | the metric `funcache_problems` has all codes |
| A proxy on every Kubernetes node, autoscaling of proxies, references to databases of other operators: 0.2 | |
| Groups in other namespaces, 0.3 | |
| IPv6 only clusters | proxies listen on IPv4 |
| A FoundationDB made by this operator for another tier | the network policy keeps others out. Make a `FoundationDBCluster` of your own and use `clusterRef` in both |

## Not tested

- FoundationDB with five machines (`triple`), its updates, `clusterRef` and `clusterFileFrom`
- Replicated databases other than MySQL behind a group; Galera
- Load balancers, managed Kubernetes of cloud services, ARM, other network plugins
- Large caches, full cache nodes and thousands of connections. The memory limits that the operator calculates follow the table of FunCache, which was tested there with 256 MB and 2,000 connections
