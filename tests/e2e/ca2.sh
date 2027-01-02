# The same with a damaged certificate, and what a client sees with one that is none
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n ca"
printf -- '-----BEGIN CERTIFICATE-----\nMIIBdamaged!!\n-----END CERTIFICATE-----\n' > /root/dam
kubectl -n db exec deploy/mysql -- cat /var/lib/mysql/ca.pem > /root/real-ca 2>/dev/null; grep -c BEGIN /root/real-ca
q() { echo "$1: $(kubectl -n db exec deploy/mysql -- mysql -h $($K get svc secure-c -o jsonpath='{.spec.clusterIP}') -uroot -ptest --connect-timeout=5 -Nse 'select "answers"' 2>&1 | grep -v 'Warn\|exit code')"; }
s() { $K create secret generic ca --from-file=ca.crt=$1 --dry-run=client -o yaml | $K apply -f - >/dev/null; sleep 12; }
m=$(grep -o 'verify[-a-z]*\|VerifyCA\|verifyCA' /root/mode 2>/dev/null | head -1)
s /root/real-ca; q "right CA"; echo nonsense >/root/non; s /root/non; q "no certificate in it"; $K get fcg secure --no-headers
s /root/dam; $K patch fcg other --type merge -p "{\"spec\":{\"limits\":{\"everyUser\":{\"maxConnections\":$RANDOM}}}}" >/dev/null; sleep 12; echo "damaged:"; $K get fcg,fcc -o wide | cut -c1-260; q "damaged"
$K delete pod -l app.kubernetes.io/component=proxy --wait=false >/dev/null; sleep 20; $K get pods --no-headers
s /root/real-ca; sleep 15; echo "repaired:"; $K get fcg,fcc; 
