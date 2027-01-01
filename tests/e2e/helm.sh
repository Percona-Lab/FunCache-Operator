# The bundle goes, the chart comes, for one namespace only. The tier goes on. Then it is removed, and made again on the same FoundationDB
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null
which helm >/dev/null || curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash >/dev/null 2>&1
U=$(kubectl -n shop get deploy cache-proxy -o jsonpath='{.metadata.uid}{.metadata.generation}')
kubectl delete ns funcache-operator --timeout 60s; kubectl delete clusterrole,clusterrolebinding funcache-operator
helm install fco charts/funcache-operator -n ops --create-namespace --skip-crds --set 'watchNamespaces={shop}' --set foundationdbOperatorNamespace=fdb-operator | grep STATUS
kubectl -n ops rollout status deploy/fco --timeout 40s; sleep 10; kubectl -n ops logs deploy/fco | grep -v '"info"' | tail -5 | cut -c1-400
echo "proxies untouched: $U $(kubectl -n shop get deploy cache-proxy -o jsonpath='{.metadata.uid}{.metadata.generation}')"; kubectl -n shop get fcc -o wide
mysql -h orders-cache.shop.svc -uroot -ptest shop -Nse 'select 1' 2>/dev/null; T=$(kubectl -n shop get secret cache-admin -o jsonpath='{.data.token}' | base64 -d)
P=$(kubectl -n shop get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[0].status.podIP}')
curl -s -X PUT -H "Authorization: Bearer $T" -H 'content-type: application/json' "$P:3380/v1/rules/tables/shop.item?server_group=orders" -d '{"ttl":"33s"}'; echo
kubectl -n shop delete fcc cache; sleep 8; echo "left:"; kubectl -n shop get foundationdbcluster,deploy,sts,svc,secret,cm,pdb,networkpolicy --no-headers 2>/dev/null | awk '{print $1}' | tr '\n' ' '; echo
kubectl -n shop apply -f e/tier.yaml | grep cluster; sleep 5; for i in $(seq 50); do [ "$(kubectl -n shop get fcc cache -o jsonpath='{.status.state}')" = ready ] && break; sleep 1; done; kubectl -n shop get fcc -o wide
T=$(kubectl -n shop get secret cache-admin -o jsonpath='{.data.token}' | base64 -d); P=$(kubectl -n shop get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[0].status.podIP}'); echo "the rule from before: $(curl -s -H "Authorization: Bearer $T" "$P:3380/v1/rules?server_group=orders" | jq -c .rules.tables)"
