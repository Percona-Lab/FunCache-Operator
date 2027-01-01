# Everyday tasks

## Connect a database

One `FunCacheServerGroup` for each database, in the namespace of its `FunCacheCluster`. Its Service is called `<group>-<cluster>`.

| You have | Write |
|---|---|
| one address that always leads to the primary | `backend.hosts: ["host:port"]`. Nothing else is needed |
| several servers that replicate | all of them in `backend.hosts`, and `monitor` with an account, so that FunCache finds the primary |
| the address in a Secret or ConfigMap | `backend.hostsFrom`, with `portKey` if the port has a key of its own |
| a certificate to check | `backend.tls: {mode: verify, caSecretRef: {name: …, key: ca.crt}}` |
| replicas that should answer reads | `reads: {}`. A second Service, `<group>-<cluster>-reads` |
| results that end when their data changes | `invalidation`, with an account that may read the log of the database |

Secrets with accounts have the keys `username` and `password`; `usernameKey` and `passwordKey` name others. Which rights the accounts need is in [FunCache's settings](https://github.com/Percona-Lab/FunCache/blob/main/funcache.example.toml). The passwords of applications never pass through the operator.

Addresses and Secrets are looked at every 30 seconds. **A new password restarts nothing.** A new address, a new group or a new certificate authority replaces the proxies one after another.

**A mistake in one group stays there.** If its Secret is missing or a setting is wrong, the group says so in its status, and the proxies go on with its settings from before.

## Update

- **FunCache:** change `spec.image`. Cache nodes go first, then proxies. If a pod does not become ready, the update stops there, the others go on, and `kubectl get fcc -o wide` says why. Put the old image back, or a better one, and it continues.
- **The operator:** apply the new `bundle.yaml`, or `helm upgrade`. Helm does not update CRDs: apply those in `charts/funcache-operator/crds` first.

Clients see a closed connection when their proxy is replaced, between two transactions. Connection pools open a new one. What takes longer than `proxy.drain.timeout` is cut.

## Scale

`kubectl scale fcc cache --replicas=5` changes the proxies, `spec.cacheNodes.size` the cache nodes. Without FoundationDB, limits hold for each proxy, so more proxies allow more.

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

`read-token` in the same Secret only lets you look. **Without FoundationDB this is one proxy of several**: a rule that you set there holds only there, and until the pod is replaced. Use comments in queries then, which hold everywhere.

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
| `BackendProblem` | FunCache's own words about the database |
| `NotMonitored` | not a fault: without `monitor`, FunCache only notices when a client connects |

## Remove

`pause: true` stops all pods and keeps everything declared. Deleting the `FunCacheCluster` removes all that belongs to it, except a managed FoundationDB with its rules: delete that yourself, or set `deletionPolicy: Delete` before. A new tier with the same name in the same namespace takes it over.

Deleting a group removes its Service and its settings. Its rules and limits stay in FoundationDB for now, so **do not give a new tenant the name of a former one.**
