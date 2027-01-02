# Tests on a real cluster

Scripts as they were run by hand on January 1 and 2, 2027, on three machines with k3s: not yet a suite that runs by itself. They run on a machine of the cluster as root, from the directory above this one under the name `e`, and need `mysql`, `psql`, `jq` and PyMySQL. They write the names of Services into `/etc/hosts`. `db.yaml` makes databases with the password `test`, `tier.yaml` a tier.

| | |
|---|---|
| `basic.sh` | queries with verified certificates, PostgreSQL, network policies |
| `cache.sh` | results are shared, and end when data changes |
| `under.sh NAME SECONDS COMMAND` | runs a command while 40 clients run transactions, and counts what they notice |
| `more.sh` | scaling both ways, pods deleted while the operator is away, a tenant removed |
| `alone.sh` | three standalone proxies, and removal |
| `pause.sh` | pause and back |
| `cm.sh` | cert-manager, PodMonitor, MongoDB |
| `lost-machine.sh` | a Kubernetes node with a FoundationDB member is lost for good. Runs elsewhere, with SSH to the nodes |
| `failed-member.sh` | a FoundationDB member fails on a healthy machine. Runs elsewhere, too |
| `tenants.sh` | tenants come, have a mistake and go under load, and nobody is disconnected |
| `rules.sh` | `FunCacheRules`: conflicts, live changes, emergencies |
| `reuse.sh` | a new group with the name of a former one has no rules of it |
| `kill.sh` | `KILL` and cancel requests that reach another proxy |
| `nodes.sh` | cache nodes that are two thirds full are replaced, and keep their results |
| `repl.sh` | one name for three replicating servers, failover, admin interface with TLS, rules without FoundationDB |
| `rolls.sh`, `image.sh` | a setting that needs new proxies, and a new image, under load; a group deleted while the tier is paused |
| `last.sh` | MongoDB through several proxies, namespaces deleted, then `helm.sh`, then all deleted |
| `final.sh` | a mistake in a new tier, maximum age of connections, then `more.sh` and `fill.sh` |
| `helm.sh` | the chart in place of the bundle; the tier removed and made again |
| `fill.sh` | memory with full caches |
| `alone-mistakes.sh` | FunCache by itself, without the operator: configurations with mistakes, `skip_invalid_groups` |
| `skip.sh` | new tiers with one right and one wrong group |
| `variable.sh`, `carotate.sh` | FunCache by itself: `FUNCACHE_SKIP_INVALID_GROUPS`; the authority of a database changes |
| `ca.sh`, `ca2.sh` | the Secret with a tenant's authority is overwritten with something else |
