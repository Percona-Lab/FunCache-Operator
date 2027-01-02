# A former tenant's rules must not reach the next one with its name; also while the tier is paused.
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n shop"
T=$($K get secret cache-admin -o jsonpath='{.data.token}' | base64 -d)
p() { $K get pod -l app.kubernetes.io/component=proxy --field-selector status.phase=Running -o jsonpath='{.items[0].status.podIP}'; }
w() { for i in $(seq 120); do [ "$($K get fcg blog -o jsonpath='{.status.state}' 2>/dev/null)" = "$1" ] && break; sleep 0.5; done; }
rules() { curl -s -H "Authorization: Bearer $T" "$(p):3380/v1/rules?server_group=blog" | jq -c .rules.tables; }
$K apply -f e/g3.yaml >/dev/null; w ready; curl -s -X PUT -H "Authorization: Bearer $T" -H 'content-type: application/json' "$(p):3380/v1/rules/tables/shop.acc?server_group=blog" -d '{"ttl":"5s"}' | cut -c1-60; echo " -> $(rules)"
t=$(date +%s); $K delete fcg blog --wait=false; sleep 6; $K get fcg blog -o jsonpath='{.status.state}: {.status.message}{"\n"}'; $K wait --for delete fcg/blog --timeout 150s; echo "gone after $(($(date +%s)-t)) s"
$K apply -f e/g3.yaml >/dev/null; w ready; echo "rules of the next blog: $(rules)"
