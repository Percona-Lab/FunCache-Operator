export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; python3 e/kill.py
# psql sends the cancel request through the Service on a new connection
. e/prep.sh 2>/dev/null; for i in 1 2 3 4 5 6; do (s=$(date +%s%N); PGPASSWORD=test timeout -s INT 1 psql "host=reports-cache.shop.svc user=postgres dbname=shop sslmode=require" -Atc 'select pg_sleep(6)' 2>&1 | tr '\n' ' '; echo " $((($(date +%s%N)-s)/1000000)) ms") & done; wait
