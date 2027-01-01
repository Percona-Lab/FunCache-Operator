# under.sh NAME SECONDS COMMAND: run COMMAND 5 s after the load has started, show when the tier is ready again
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; . e/prep.sh 2>/dev/null
python3 e/load.py $2 40 /root/$1.json & L=$!; sleep 5; t=$(date +%s); eval "$3"; sleep 4
for i in $(seq 60); do s=$(kubectl -n shop get fcc cache -o jsonpath='{.status.state}'); [ "$s" = ready ] && break; kill -0 $L 2>/dev/null || break; sleep 2; done
echo "$1: $s after $(($(date +%s)-t)) s"; wait $L; cat /root/$1.json | tr -d '\n ' ; echo
