# Status of version 0.1

January 1, 2027. Experimental: `v1alpha1` may change, and nobody has run this in production.

## What was tested

On three machines (4 CPUs and 16 GB each) with k3s 1.37, FunCache `main-cbc06685aca5`, FoundationDB 8.0.1 and its operator 2.41.0. Each was run once or twice, by hand, with the [scripts](../tests/e2e). "Clients" are 40 connections with short MySQL transactions, which connect again when they are closed.

| | Result |
|---|---|
| Three standalone proxies, no FoundationDB | ready after 4 s |
| Coordinated tier, all from nothing | clients can connect after less than a minute, all is ready after 3 minutes: that long FoundationDB takes |
| Security profile *restricted* | the whole tier, with FoundationDB |
| MySQL 8.4, PostgreSQL 18, MongoDB 8 | queries through the tier. Certificates verified with MySQL and PostgreSQL |
| Shared results | the same query of 20 clients ran twice on the database |
| Results end when data changes (MySQL) | within a second, which is when we looked |
| A tenant added: all proxies replaced | 45,716 transactions, none broken. Each client was disconnected once, between transactions |
| A new image, cache nodes first | 51,463 transactions, none broken, the same |
| An image that does not exist | stopped at the first cache node; 28,108 transactions, nobody noticed. Went on with a good image |
| Proxies 3 → 5 → 2, cache nodes 3 → 2, then a proxy and a cache node deleted with the operator switched off | 31,356 transactions, none broken |
| Network policies | a pod elsewhere reaches the Services, and neither cache nodes nor FoundationDB |
| Certificates of cert-manager, PodMonitor | made. Nobody scraped the metrics |
| Pause and back, removal | as described |
| A Kubernetes node with a FoundationDB member is lost for good | test is running |

The API, and what the operator does with mistakes, with Secrets that change or are missing, and with names that are taken, is tested on each commit against a real API server.

## What is missing

| | Until then |
|---|---|
| **Rules as resources** (`FunCacheRules`), 0.2 | comments in queries, or the `funcache` command |
| **Changes without replacing proxies**, needs [FunCache](funcache-requirements.md#9-reload-without-a-restart) | each new tenant disconnects the clients of all others once |
| **Removing the data of a tenant** from FoundationDB, needs [FunCache](funcache-requirements.md#15-export-import-and-removal) | do not use the name of a former tenant again |
| A proxy on every Kubernetes node, autoscaling of proxies, references to databases of other operators: 0.2 | |
| Groups in other namespaces, 0.3 | |
| IPv6 only clusters | proxies listen on IPv4 |
| A FoundationDB made by this operator for another tier | the network policy keeps others out. Make a `FoundationDBCluster` of your own and use `clusterRef` in both |

## Not tested

- FoundationDB with five machines (`triple`), its updates, `clusterRef` and `clusterFileFrom`
- Replicated databases behind a group: failover, `reads`
- Load balancers, managed Kubernetes of cloud services, ARM, other network plugins
- Large caches. The memory limits that the operator calculates are estimates. In the test, caches were nearly empty
- The Helm chart was checked, not installed. What was installed is `bundle.yaml`, which is made from it
