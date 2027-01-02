export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
kubectl apply --server-side -f https://github.com/cert-manager/cert-manager/releases/latest/download/cert-manager.yaml >/dev/null
kubectl apply --server-side -f https://raw.githubusercontent.com/prometheus-operator/prometheus-operator/main/example/prometheus-operator-crd/monitoring.coreos.com_podmonitors.yaml
kubectl create ns cm; kubectl -n cm apply -f - <<'Y'
apiVersion: v1
kind: Service
metadata: {name: mongo}
spec: {selector: {app: mongo}, ports: [{port: 27017}]}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: mongo}
spec:
  selector: {matchLabels: {app: mongo}}
  template:
    metadata: {labels: {app: mongo}}
    spec: {containers: [{name: mongo, image: "docker.io/library/mongo:8"}]}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheCluster
metadata: {name: cache}
spec: {image: "ghcr.io/percona-lab/funcache:27.1.2", admin: {tls: true}, proxy: {size: 3, localCache: 64Mi, maxConnections: 200}, tls: {issuerRef: {name: self}}}
---
apiVersion: funcache.fundataworks.com/v1alpha1
kind: FunCacheServerGroup
metadata: {name: docs}
spec: {clusterRef: {name: cache}, protocol: mongodb, backend: {hosts: [mongo]}}
Y
sleep 6; kubectl -n cm get fcc -o wide
kubectl -n cert-manager rollout status deploy/cert-manager-webhook --timeout 50s | tail -1
for i in $(seq 10); do kubectl -n cm apply -f - <<< '{"apiVersion":"cert-manager.io/v1","kind":"Issuer","metadata":{"name":"self"},"spec":{"selfSigned":{}}}' 2>/dev/null && break; sleep 2; done
for i in $(seq 35); do [ "$(kubectl -n cm get fcc cache -o jsonpath='{.status.state}')" = ready ] && break; sleep 1; done
kubectl -n cm get fcc,fcg,certificate,podmonitor -o wide
kubectl -n cm exec deploy/mongo -- mongosh --quiet "mongodb://docs-cache:27017/shop?tls=true&tlsAllowInvalidCertificates=true&directConnection=true" --eval 'db.a.insertOne({x:5}); print("mongodb through the tier:", db.a.findOne().x)' 2>&1 | tail -3
kubectl -n cm get podmonitor cache -o jsonpath='{.spec.podMetricsEndpoints[0]}{"\n"}'
kubectl -n cm exec deploy/mongo -- mongosh --quiet "mongodb://docs-cache:27017/shop?tls=true&tlsAllowInvalidCertificates=true&loadBalanced=true" --eval 'for (let i=0;i<3000;i++) ; db.b.insertMany([...Array(3000).keys()].map(i=>({i,x:"y".repeat(500)}))); let n=0; for (let r=0;r<20;r++) n+=db.b.find().batchSize(100).toArray().length; print("60000 expected:", n)' 2>&1 | tail -2
