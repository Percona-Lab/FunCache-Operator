# Everyday tasks

## Connect a database

One `FunCacheServerGroup` for each database, in the namespace of its `FunCacheCluster`. Its Service is called `<group>-<cluster>`.

| You have | Write |
|---|---|
| one address that always leads to the primary | `backend.hosts: ["host:port"]`. Nothing else is needed |
| several servers that replicate | all of them in `backend.hosts`, or one name that leads to all, such as a headless Service; and `monitor` with an account, so that FunCache finds the primary |
| the address in a Secret or ConfigMap | `backend.hostsFrom`, with `portKey` if the port has a key of its own |
| a certificate to check | `backend.tls: {mode: verify, caSecretRef: {name: …, key: ca.crt}}` |
| replicas that should answer reads | `reads: {}`. A second Service, `<group>-<cluster>-reads` |
| results that end when their data changes | `invalidation`, with an account that may read the log of the database |

Secrets with accounts have the keys `username` and `password`; `usernameKey` and `passwordKey` name others. Which rights the accounts need is in [FunCache's settings](https://github.com/Percona-Lab/FunCache/blob/main/funcache.example.toml). The passwords of applications never pass through the operator.

Addresses and Secrets are looked at every 30 seconds. **What changes is used within seconds, and nobody is disconnected**, except clients of a server that is not in the list any more and of a group that is deleted. Only a few settings in `configuration` need new proxies, such as `threads`. FunCache says which, and the operator then replaces the proxies one after another, with an event.

**MongoDB:** add `loadBalanced=true` to the connection string, so that the driver stays on one connection for long results and transactions.

**A mistake in one group stays there.** If its Secret is missing or a setting is wrong, the group says so in its status, and the proxies go on with its settings from before. This also holds for what only FunCache finds out. **In a tier that has never run**, the other groups start without it, from FunCache 27.1.3 on. With 27.1.2, or if no group is left, the proxies do not start; `kubectl get fcc -o wide` shows it.

## Rules

`FunCacheRules` say what is cached and what users and queries may do: [example](../deploy/examples/rules.yaml). The operator sets them again every 30 seconds.

| | |
|---|---|
| Somebody set the same rule live before | `Conflict`, and nothing is changed, until `takeOver: true` |
| Two resources have the same rule | `Conflict` for the second |
| Somebody changes such a rule live | refused; with `--force` it lasts until the next time the operator sets it |
| Other rules that are set live | stay |
| Emergencies: `funcache suspend`, `--blocked true` | always work, and stay until they are taken back |

To allow nothing but these and emergencies, put this into `configuration` of the cluster: `[admin]` and `live_rules = "deny"`. Without FoundationDB, a new proxy has the rules a few seconds after it is ready. For MongoDB, give `id` in place of `sql`.

## Update

- **FunCache:** change `spec.image`. Cache nodes go first, then proxies. If a pod does not become ready, the update stops there, the others go on, and `kubectl get fcc -o wide` says why. Put the old image back, or a better one, and it continues.
- **The operator:** apply the new `bundle.yaml`, or `helm upgrade`. Helm does not update CRDs: apply those in `charts/funcache-operator/crds` first.

Clients see a closed connection when their proxy is replaced, between two transactions. Connection pools open a new one. What takes longer than `proxy.drain.timeout` is cut.

## Scale

`kubectl scale fcc cache --replicas=5` changes the proxies, `spec.cacheNodes.size` the cache nodes. Without FoundationDB, limits hold for each proxy, so more proxies allow more.

Connection pools keep their connections, so a new proxy gets no work from them. `proxy.connectionMaxAge: 30m` changes that. An autoscaler can use the `scale` part of the resource: processor time works as usual, and the metric `funcache_load` also counts connections.

## Certificates

Without any setting, the operator makes an authority for each tier, and a certificate with the names of all Services. Clients that check it need `ca.crt`:

```sh
kubectl get secret cache-tls -o jsonpath='{.data.ca\.crt}' | base64 -d > ca.crt
```

`tls.issuerRef` uses cert-manager, and `tls: {mode: Secret, secretName: …}` your own.

## Ask FunCache itself

```sh
POD=$(kubectl get pod -l app.kubernetes.io/instance=cache,app.kubernetes.io/component=proxy -o name | head -1)
kubectl port-forward $POD 3380 &
export FUNCACHE_TOKEN=$(kubectl get secret cache-admin -o jsonpath='{.data.token}' | base64 -d)
funcache --admin 127.0.0.1:3380 report
```

With `admin.tls: true`, use `--admin https://localhost:3380 --ca ca.crt`, with the `ca.crt` from above. Without it, tokens cross the network of your cluster as they are.

`read-token` in the same Secret only lets you look. **Without FoundationDB this is one proxy of several**: a rule that you set there holds only there, and until the pod is replaced. Use `FunCacheRules` or comments in queries then, which hold everywhere.

## Keep tenants apart

Results and rules of all groups are in the cache nodes and in FoundationDB. Network policies let only the pods of the tier in, **if the network of your cluster enforces them**. For FoundationDB, also set `foundationdbOperatorNamespace` in the Helm chart; otherwise a pod in any namespace with the label of that operator gets in.

Who may create a `FunCacheServerGroup` can use every Secret in its namespace that fits. Do not give that right to people who may not read them.

## When something is wrong

`kubectl get fcc,fcg -o wide` has one sentence for each, `kubectl describe` the conditions and events.

| Reason | |
|---|---|
| `NoServerGroups` | proxies start with the first group |
| `FoundationDBOperatorMissing` | install it as shown in the [README](../README.md#two-ways-to-run-it) |
| `FoundationDBReady` with `Degraded` | works, but a member is missing. It is replaced after `replaceAfter` (2 hours), or 5 minutes if its machine has left the Kubernetes cluster. With three machines this waits for a new third one |
| `Stalled`, `PodsFail` | the message has the last line of the log of the pod |
| `ServiceConflict` | there is a Service with the name of the group already, which somebody else made. It is not touched |
| `Refused`, `ConfigurationRefused` | FunCache does not take a setting in `configuration`. The message has its words |
| `Applying` | not all proxies use the new settings yet. Usually a matter of seconds |
| `NoPrimary`, `ServerUnreachable`, `MonitorLoginFailed`, `ChangesNotFollowed`, `ChangesLoginFailed` | codes of FunCache about the database, [explained there](https://github.com/Percona-Lab/FunCache/blob/main/docs/running.md#state-for-programs) |
| `Healthy` is false | the same about proxies and cache nodes, such as `MemoryShort` |
| `Draining`, `RemovingData` | a group is being deleted. If FoundationDB is gone for good, set its `deletionPolicy` to `Retain`, and it goes without |
| `NotMonitored` | not a fault: without `monitor`, FunCache only notices when a client connects |

## Remove

`pause: true` stops all pods and keeps everything declared. Deleting the `FunCacheCluster` removes all that belongs to it, except a managed FoundationDB with its rules: delete that yourself, or set `deletionPolicy: Delete` before. A new tier with the same name in the same namespace takes it over.

Deleting a group removes its Service, its settings, and then its rules, limits and usage in FoundationDB, so that a later one with its name starts empty. It is gone when that is done, usually after 10 seconds, at most a minute or two after its last client has left. `deletionPolicy: Retain` keeps its rules for a later group with the same name. When the cluster is deleted first or together with its groups, everything in FoundationDB stays.

**Delete clusters, groups and rules before you remove the operator.** Groups and rules wait for it to clean up, and so does their namespace. If it is too late for that, take the entry in `metadata.finalizers` out by hand.
