export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh
q() { mysql -h orders-cache.shop.svc --ssl-mode=VERIFY_IDENTITY --ssl-ca=/root/ca.crt -uroot -ptest shop -Nse "$1" 2>&1 | grep -v Warning; }
echo "verified TLS, query: $(q 'select count(*) from item')"
C='/* sqlcache: ttl=60s */ select max(v) from acc where id=199'
echo "cached: $(q "$C")"; mysql -h mysql.db.svc -uroot -ptest shop -e 'update acc set v=v+1000 where id=199' 2>/dev/null; sleep 1; echo "after a direct change, +1000 expected: $(q "$C")"
which psql >/dev/null || apt-get install -y -qq postgresql-client >/dev/null 2>&1
echo "postgresql: $(PGPASSWORD=test psql "host=reports-cache.shop.svc user=postgres dbname=shop sslmode=verify-full sslrootcert=/root/ca.crt" -Atc 'select 41+1' 2>&1)"
# a pod of somebody else
P=$(kubectl -n shop get pod cache-node-0 -o jsonpath='{.status.podIP}'); F=$(kubectl -n shop get pod -l foundationdb.org/fdb-cluster-name=cache-fdb -o jsonpath='{.items[0].status.podIP}'); S=$(kubectl -n shop get svc orders-cache -o jsonpath='{.spec.clusterIP}')
kubectl -n db delete pod other --ignore-not-found >/dev/null; kubectl -n db run other --restart=Never --image=docker.io/library/busybox:1.37 --command -- sh -c "for a in '$S 3306' '$P 3390' '$F 4501'; do timeout 3 nc -z \$a && echo \"\$a open\" || echo \"\$a closed\"; done" >/dev/null
for i in $(seq 20); do kubectl -n db get pod other -o jsonpath='{.status.phase}' | grep -q 'Succeeded\|Failed' && break; sleep 1; done
echo "from a pod elsewhere (Service open; cache node and FoundationDB closed):"; kubectl -n db logs other
kubectl -n shop get fcc,fcg -o wide; kubectl -n shop get fcc cache -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
