export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null
st() { kubectl -n shop get fcc cache -o jsonpath='{.status.state} proxies {.status.proxy.ready} nodes {.status.cacheNodes.ready} groups {.status.serverGroups} {.status.message}{"\n"}'; }
w() { for i in $(seq 40); do [ "$(kubectl -n shop get fcc cache -o jsonpath='{.status.state}')" = $1 ] && break; sleep 1; done; echo "$2: $(st)"; }
python3 e/load.py 70 40 /root/more.json & L=$!; sleep 2
kubectl -n shop scale fcc cache --replicas=5; sleep 6; w ready "5 proxies"
kubectl -n shop patch fcc cache --type merge -p '{"spec":{"cacheNodes":{"size":2},"proxy":{"size":2}}}'; sleep 6; w ready "2 and 2"
kubectl -n funcache-operator scale deploy/funcache-operator --replicas=0
kubectl -n shop delete pod $(kubectl -n shop get pod -l app.kubernetes.io/component=proxy -o name | head -1 | cut -d/ -f2) cache-node-1 --wait=false; sleep 12
echo "operator away, a proxy and a node deleted:"; kubectl -n shop get pods | grep -v fdb
kubectl -n funcache-operator scale deploy/funcache-operator --replicas=1; wait $L; tr -d '\n ' < /root/more.json; echo
kubectl -n shop delete fcg blog; sleep 6; w ready "blog deleted"; kubectl -n shop get svc | cut -c1-70
