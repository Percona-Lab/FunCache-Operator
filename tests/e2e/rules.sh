export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null; K="kubectl -n shop"
T=$($K get secret cache-admin -o jsonpath='{.data.token}' | base64 -d); PP=($($K get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[*].status.podIP}'))
api() { curl -s -X $1 -H "Authorization: Bearer $T" -H 'content-type: application/json' "${PP[$4]:-}:3380$2" ${3:+-d "$3"}; }
st() { $K get fcr orders -o jsonpath='{.status.state} {.status.conditions[0].reason}: {.status.conditions[0].message}{"\n"}'; }
q() { mysql -h orders-cache.shop.svc -uroot -ptest shop -Nse "$1" 2>&1 | grep -v Warning; }
echo "1 live rule first: $(api PUT '/v1/rules/tables/shop.item?server_group=orders' '{"ttl":"5s"}' 0 | cut -c1-80)"
$K apply -f e/rules.yaml; sleep 2; st
$K patch fcr orders --type merge -p '{"spec":{"takeOver":true}}' >/dev/null; sleep 2; st; $K get fcr orders -o jsonpath='{.status.queryIDs}{"\n"}'
for i in 0 1 2; do api GET '/v1/rules?server_group=orders' '' $i | jq -c '[.rules.tables, (.rules.queries|length), (.owners // .rules.owners)]'; done
echo "blocked: $(q 'select sleep(0)+99')"
echo "3 live change: $(api PATCH '/v1/rules/tables/shop.item?server_group=orders' '{"ttl":"7s"}' 1)"
echo "forced: $(api PATCH '/v1/rules/tables/shop.item?server_group=orders&force=true' '{"ttl":"7s"}' 1 | cut -c1-120)"
ID=$($K get fcr orders -o jsonpath='{.status.queryIDs[0]}'); echo "emergency: $(api PATCH "/v1/rules/queries/$ID?server_group=orders" '{"blocked":true}' 2 | cut -c1-120)"
sleep 32; echo "after the next synchronization: $(api GET '/v1/rules?server_group=orders' '' 0 | jq -c '.rules.tables, (.emergency // .rules.emergency)')"; echo "still blocked: $(q 'select count(*)+17 from item where k>3')"
api PATCH "/v1/rules/queries/$ID?server_group=orders" '{"blocked":false}' 2 | cut -c1-80; echo
$K delete fcr orders; echo "left: $(api GET '/v1/rules?server_group=orders' '' 0 | jq -c .rules)"
