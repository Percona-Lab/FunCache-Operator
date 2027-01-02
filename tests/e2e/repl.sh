# One name for three replicating servers, without FoundationDB; admin interface with TLS; rules in each proxy; failover; fewer servers
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n repl"; kubectl create ns repl; $K apply -f e/repl.yaml >/dev/null
$K rollout status sts repl --timeout 90s | tail -1
m() { $K exec repl-$1 -- mysql -uroot -ptest -Nse "$2" 2>/dev/null; }
m 0 "create user if not exists r@'%' identified by 'r'; grant replication slave on *.* to r@'%'"
follow() { m $1 "stop replica; reset replica all; change replication source to source_host='repl-$2.repl', source_user='r', source_password='r', source_auto_position=1, get_source_public_key=1; start replica; set global super_read_only=1"; }
for i in 1 2; do m $i "reset binary logs and gtids"; done; follow 1 0; follow 2 0; m 0 "create database d; create table d.t(a int primary key, h varchar(20)); insert into d.t values (1,'x')"
for i in $(seq 60); do [ "$($K get fcg app -o jsonpath='{.status.state}')" = ready ] && break; sleep 1; done; sleep 6; $K get fcc,fcg,fcr -o wide | cut -c1-200
A=$($K get svc app-cache -o jsonpath='{.spec.clusterIP}'); B=$($K get svc app-cache-reads -o jsonpath='{.spec.clusterIP}')
echo "writes: $(for i in $(seq 9); do mysql -h $A -uroot -ptest -Nse 'select @@hostname' 2>/dev/null; done | sort | uniq -c | xargs)"; echo "reads: $(for i in $(seq 12); do mysql -h $B -uroot -ptest -Nse 'select @@hostname' 2>/dev/null; done | sort | uniq -c | xargs)"
$K get secret cache-tls -o jsonpath='{.data.ca\.crt}' | base64 -d > /root/ca2.crt; T=$($K get secret cache-admin -o jsonpath='{.data.read-token}' | base64 -d)
for p in $($K get pod -l app.kubernetes.io/component=proxy -o jsonpath='{.items[*].status.podIP}'); do curl -s --cacert /root/ca2.crt --connect-to localhost:3380:$p:3380 -H "Authorization: Bearer $T" "https://localhost:3380/v1/rules" | jq -c '.rules.tables'; curl -s -m 2 http://$p:3380/v1/state | head -c 60; done
$K logs -l app.kubernetes.io/component=proxy --tail 1 | head -2 | cut -c1-200
echo "failover:"; t=$(date +%s%N); m 1 "stop replica; reset replica all; set global super_read_only=0; set global read_only=0" & $K delete pod repl-0 --grace-period=0 --force --wait=false 2>/dev/null; wait
for i in $(seq 200); do mysql -h $A -uroot -ptest d --connect-timeout 1 -e "insert into t values ($i+10, @@hostname)" 2>/dev/null && break; sleep 0.1; done; echo "writes again after $((($(date +%s%N)-t)/1000000)) ms on $(mysql -h $A -uroot -ptest d -Nse 'select h from t where a>10' 2>/dev/null)"
follow 2 1; sleep 12; $K get fcg app -o jsonpath='{.status.primary} {.status.state} {.status.message}{"\n"}'; $K get fcg app -o json | jq -r '.status.conditions[]|.type+" "+.status+" "+.reason+" "+(.message|.[:150])'
