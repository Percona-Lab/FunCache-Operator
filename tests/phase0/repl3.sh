# Planned replacement on three machines: first without our label, then with it
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n fdb"; L=foundationdb.org/fdb-cluster-name=fdb
show() { echo "$(date +%T) $($K get pod -l $L -o json | jq -r '[.items[]|.metadata.name[12:]+"@"+(.spec.nodeName//"-")+":"+.status.phase+(if .metadata.labels["funcache.fundataworks.com/leaving"] then "(leaving)" else "" end)]|join(" ")') avail=$($K get foundationdbcluster fdb -o jsonpath='{.status.health.available}') coord=$($K get foundationdbcluster fdb -o jsonpath='{.status.connectionString}' | grep -o 'storage-[0-9]*' | cut -c9- | tr '\n' ' ')"; }
P=$($K get pod -l $L -o name | head -1); G=${P#pod/fdb-}; echo "replace $G"; show
$K label $P funcache.fundataworks.com/leaving=true >/dev/null
$K patch foundationdbcluster fdb --type merge -p "{\"spec\":{\"processGroupsToRemove\":[\"$G\"]}}" >/dev/null; echo "label set, then removal asked"
for i in $(seq 30); do sleep 20; show; $K get $P >/dev/null 2>&1 || { echo "old member removed"; break; }; done
