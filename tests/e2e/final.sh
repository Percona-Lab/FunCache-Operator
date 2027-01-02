export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n shop"
helm -n ops uninstall fco >/dev/null; kubectl apply --server-side --force-conflicts -f deploy/bundle.yaml >/dev/null; kubectl -n funcache-operator rollout status deploy/funcache-operator --timeout 60s | tail -1
kubectl create ns first; kubectl -n first apply -f - >/dev/null <<'Y'
{apiVersion: funcache.fundataworks.com/v1alpha1, kind: FunCacheCluster, metadata: {name: cache}, spec: {image: "ghcr.io/percona-lab/funcache:27.1.3", logFormat: JSON, proxy: {size: 1, localCache: 64Mi, maxConnections: 100, connectionMaxAge: 10s}}}
---
{apiVersion: funcache.fundataworks.com/v1alpha1, kind: FunCacheServerGroup, metadata: {name: app}, spec: {clusterRef: {name: cache}, protocol: mysql, backend: {hosts: [mysql.db.svc]}, configuration: "colour = 5"}}
Y
$K apply -f e/tier.yaml >/dev/null; $K apply -f e/g3.yaml >/dev/null; for i in $(seq 80); do [ "$($K get fcc cache -o jsonpath='{.status.state}')" = ready ] && break; sleep 1; done
kubectl -n first get fcc cache -o jsonpath='{.status.state} {.status.message}{"\n"}' | head -c 300; echo; kubectl -n first patch fcg app --type merge -p '{"spec":{"configuration":""}}' >/dev/null
bash e/more.sh
echo "repaired: $(kubectl -n first get fcc cache -o jsonpath='{.status.state}')"
H=$(kubectl -n first get svc app-cache -o jsonpath='{.spec.clusterIP}'); python3 - $H <<'P'
import pymysql,sys,time
c=pymysql.connect(host=sys.argv[1],user="root",password="test"); u=c.cursor(); u.execute("select 1"); time.sleep(12)
try: u.execute("select 1"); print("after 12 s still open")
except Exception as e: print("connectionMaxAge 10s: closed after 12 s", e.args[0])
P
bash e/fill.sh; $K get fcc -o jsonpath='{.items[0].status.message}'
