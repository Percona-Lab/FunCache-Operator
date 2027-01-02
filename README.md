# FunCache Operator

Runs [FunCache](https://github.com/Percona-Lab/FunCache), a caching tier for MySQL, MariaDB, PostgreSQL and MongoDB, on Kubernetes: installs, configures, scales, updates, pauses and removes it, and replaces what fails.

It is a tier of its own, for databases that run anywhere: with any operator, on virtual machines, or as a cloud service. It never deploys a database.

**Experimental, like FunCache itself: version 0.1, not for production.** What works, what was tested and what is missing: [status](docs/status.md).

## Start

```sh
kubectl apply --server-side -f https://raw.githubusercontent.com/Percona-Lab/FunCache-Operator/main/deploy/bundle.yaml
```

**0.1.0 is not released yet.** Until then, this takes the image of a tested commit:

```sh
kubectl -n funcache-operator set image deploy/funcache-operator manager=ghcr.io/percona-lab/funcache-operator:main-1893948d1642
```

Or with Helm, from a clone of this repository: `helm install funcache-operator charts/funcache-operator -n funcache-operator --create-namespace --set image.tag=main-1893948d1642`.

Then a tier, and a database behind it:

```yaml
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheCluster
metadata: {name: cache}
spec:
  image: ghcr.io/percona-lab/funcache:27.1.2
  proxy: {size: 3}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata: {name: shop}
spec:
  clusterRef: {name: cache}
  protocol: mysql                # or postgresql, mongodb
  backend: {hosts: ["db.example.com:3306"]}
```

```
$ kubectl get fcc,fcg
NAME     STATE   MODE         PROXIES   NODES   GROUPS   VERSION   AGE
cache    ready   Standalone   3         0       1        27.1.2    12s

NAME    CLUSTER   PROTOCOL   STATE   HOST                     PORT   AGE
shop    cache     mysql      ready   shop-cache.default.svc   3306   12s
```

Applications connect to `shop-cache` instead of the database, with the same user and password. Nothing is cached until a rule or a comment in a query [says so](https://github.com/Percona-Lab/FunCache#readme). Rules can be resources as well, `FunCacheRules`: [example](deploy/examples/rules.yaml).

**Databases, limits, rules, passwords and certificates change while the proxies run.** Nobody is disconnected when a tenant comes or goes.

## Two ways to run it

| | Standalone | Coordinated |
|---|---|---|
| Cache | each proxy has its own | shared, on cache nodes, besides a small one in each proxy |
| Rules and limits | for each proxy; what is set live is lost with the pod, `FunCacheRules` are not | one set for all, kept |
| Needs | nothing | FoundationDB |
| Example | [standalone.yaml](deploy/examples/standalone.yaml) | [tier.yaml](deploy/examples/tier.yaml) |

**FoundationDB** can be a cluster that you have (`foundationdb.clusterRef`, `clusterFileFrom`), or one that this operator sets up (`foundationdb.managed`). The latter needs the FoundationDB operator and three Kubernetes nodes:

```sh
kubectl apply --server-side -f https://raw.githubusercontent.com/Percona-Lab/FunCache-Operator/main/deploy/foundationdb-operator.yaml
```

## More

- [Everyday tasks](docs/operations.md): databases and accounts, updates, scaling, certificates, looking for problems
- [Status](docs/status.md): what works and was tested
- [Design](docs/design.md)
- [What FunCache needs for it](docs/funcache-requirements.md): a specification for the developers of FunCache
- Development: `make` needs only Go. `make bundle` writes the manifests

License: [Apache 2.0](LICENSE)
