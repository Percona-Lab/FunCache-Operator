export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null
q() { mysql -c -h orders-cache.shop.svc -uroot -ptest shop -Nse "$1" 2>/dev/null; }; direct() { mysql -h mysql.db.svc -uroot -ptest shop -Nse "$1" 2>/dev/null; }
sel() { direct "select sum(count_star) from performance_schema.events_statements_summary_by_digest where digest_text like 'SELECT SUM ( \`v\` )%'"; }
C='/* sqlcache: ttl=60s */ select sum(v)+7 from acc where id>=199'
a=$(sel); for i in $(seq 20); do q "$C"; done | uniq -c; echo "20 clients, of these on the database: $(( $(sel) - ${a/NULL/0} ))"
direct 'update acc set v=v+1000 where id=199'; sleep 1; echo "after a direct change (+1000): $(q "$C")"
T=$(kubectl -n shop get secret cache-admin -o jsonpath='{.data.read-token}' | base64 -d); for p in $(kubectl -n shop get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[*].status.podIP}'); do curl -s -H "Authorization: Bearer $T" $p:3380/v1/status | jq -c '.server_groups[0] | [.local_cache.entries, .shared_state, .shared_cache.nodes[].entries]'; done
kubectl top pod -n shop 2>/dev/null
