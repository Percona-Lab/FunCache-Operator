# Tenants come, have a mistake and go while 40 clients work. Nobody may be disconnected.
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null; K="kubectl -n shop"
pods() { $K get pod -l app.kubernetes.io/component=proxy -o json | jq -rc '[.items[]|.metadata.name[-5:]+":"+(.status.containerStatuses[0].restartCount|tostring)]|sort'; }
w() { t=$(date +%s%N); for i in $(seq 150); do [ "$($K get fcg $1 -o jsonpath="$2" 2>/dev/null)" = "$3" ] && break; sleep 0.2; done; echo "$4: $((($(date +%s%N)-t)/1000000)) ms: $($K get fcg $1 -o jsonpath='{.status.state} {.status.message}' 2>/dev/null)"; }
B=$(pods); python3 e/load.py 60 40 /root/tenants.json & L=$!; sleep 4
$K apply -f e/g3.yaml; w blog '{.status.state}' ready "blog added"
IP=$($K get svc blog-cache -o jsonpath='{.spec.clusterIP}'); for i in 1 2 3; do mysql -h $IP -uroot -ptest shop --ssl-mode=VERIFY_CA --ssl-ca=/root/ca.crt -Nse 'select "blog answers"' 2>&1 | grep -v Warn; done | sort | uniq -c
echo | openssl s_client -connect $IP:3306 -starttls mysql 2>/dev/null | openssl x509 -noout -ext subjectAltName | grep -o 'DNS:blog-cache,'
$K patch fcg blog --type merge -p '{"spec":{"configuration":"colour = 5"}}'; w blog '{.status.conditions[?(@.type=="Accepted")].reason}' Refused "blog has a mistake"
$K get fcg,fcc -o wide | cut -c1-260
$K patch fcg reports --type merge -p '{"spec":{"limits":{"everyUser":{"maxConnections":50}}}}'; sleep 1; w reports '{.status.state}' ready "another group changes meanwhile"
$K patch fcg blog --type merge -p '{"spec":{"configuration":""}}'; w blog '{.status.state}' ready "blog repaired"
$K delete fcg blog --wait=false; wait $L; tr -d '\n ' < /root/tenants.json; echo; echo "before $B"; echo "after  $(pods)"
$K get fcg,job -o wide | cut -c1-250
