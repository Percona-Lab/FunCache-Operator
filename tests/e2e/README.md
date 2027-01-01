# Tests on a real cluster

Scripts as they were run by hand on January 1, 2027, on three machines with k3s: not yet a suite that runs by itself. They run on a machine of the cluster as root, from the directory above this one under the name `e`, and need `mysql`, `psql`, `jq` and PyMySQL. They write the names of Services into `/etc/hosts`. `db.yaml` makes databases with the password `test`, `tier.yaml` a tier.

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
| `helm.sh` | the chart in place of the bundle; the tier removed and made again |
| `fill.sh` | memory with full caches |
