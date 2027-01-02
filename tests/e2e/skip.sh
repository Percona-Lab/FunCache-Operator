# A new standalone tier with one right and one wrong group, with skip_invalid_groups; then two mistakes at once
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n skip"; kubectl create ns skip >/dev/null
t() { cat <<T
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheCluster
metadata: {name: $1}
spec: {image: "ghcr.io/percona-lab/funcache:main-3cec7b55c01c", proxy: {size: 2, localCache: 64Mi}, configuration: "$2"}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata: {name: $1-good}
spec: {clusterRef: {name: $1}, protocol: mysql, backend: {hosts: [mysql.db.svc]}}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata: {name: $1-bad}
spec: {clusterRef: {name: $1}, protocol: mysql, backend: {hosts: [mysql.db.svc]}, configuration: "colour = 5"}
---
T
}
(t skip "skip_invalid_groups = true"; t strict "") | $K apply -f - | wc -l; sleep 45
$K get fcc,fcg -o wide | cut -c1-330; $K get pods
IP=$($K get svc skip-good-skip -o jsonpath='{.spec.clusterIP}'); mysql -h $IP -uroot -ptest shop --connect-timeout=3 -Nse 'select "the good one answers"' 2>&1 | grep -v Warn
$K patch fcg skip-bad strict-bad --type merge -p '{"spec":{"configuration":""}}'; for i in $(seq 40); do [ "$($K get fcc,fcg -o jsonpath='{.items[*].status.state}')" = "ready ready ready ready ready ready" ] && break; sleep 1; done; echo "repaired after $i s"; $K get fcg
for g in strict-good strict-bad; do $K patch fcg $g --type merge -p '{"spec":{"configuration":"colour = 5"}}'; done; sleep 20; echo "two mistakes at once in a running tier:"; $K get fcg,fcc -o wide | cut -c1-260; $K get pods
