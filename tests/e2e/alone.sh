export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
kubectl create ns alone; kubectl -n alone apply -f - <<'Y'
apiVersion: v1
kind: Secret
metadata: {name: db}
stringData: {host: mysql.db.svc, port: "3306"}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheCluster
metadata: {name: cache}
spec: {image: "ghcr.io/percona-lab/funcache:main-cbc06685aca5", proxy: {localCache: 64Mi, maxConnections: 200}}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata: {name: app}
spec: {clusterRef: {name: cache}, protocol: mysql, backend: {hostsFrom: {secretKeyRef: {name: db, key: host}, portKey: port}}}
Y
for i in $(seq 40); do [ "$(kubectl -n alone get fcc cache -o jsonpath='{.status.state}')" = ready ] && break; sleep 1; done; echo "ready after $i s"
kubectl -n alone get fcc,fcg,pods,pvc -o wide | cut -c1-170
IP=$(kubectl -n alone get svc app-cache -o jsonpath='{.spec.clusterIP}'); for i in 1 2 3 4 5 6; do mysql -h $IP -uroot -ptest shop -Nse '/* sqlcache: ttl=60s */ select count(*) from item' 2>/dev/null; done | sort | uniq -c
T=$(kubectl -n alone get secret cache-admin -o jsonpath='{.data.read-token}' | base64 -d)
for p in $(kubectl -n alone get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[*].status.podIP}'); do curl -s -H "Authorization: Bearer $T" $p:3380/v1/status | jq -c '[.local_cache.entries, .shared_state]'; done
kubectl -n alone delete fcc cache; sleep 5; kubectl -n alone get deploy,svc,secret,cm,networkpolicy,pdb --no-headers 2>/dev/null
