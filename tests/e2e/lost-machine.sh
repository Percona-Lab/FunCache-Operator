#!/bin/bash
# The operator replaces a FoundationDB member whose machine is lost for good; 7 minutes later an empty machine joins
cd ~/funcache-op; S="ssh -F ssh.conf"; M=$(cat master); T=$(cat token)
cat > e/look.sh <<'X'
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n shop"
echo "$(date +%T) $($K get pod -l foundationdb.org/fdb-cluster-name=cache-fdb -o json | jq -r '[.items[]|.metadata.name[18:]+"@"+(.spec.nodeName//"-")+":"+.status.phase+(if .metadata.labels["funcache.fundataworks.com/leaving"] then ":leaving" else "" end)]|join(" ")') | $($K get fcc cache -o jsonpath='{.status.state} {.status.conditions[?(@.type=="FoundationDBReady")].status} {.status.conditions[?(@.type=="FoundationDBReady")].message}') | coord $($K get foundationdbcluster cache-fdb -o jsonpath='{.status.connectionString}' | grep -o 'storage-[0-9]*' | cut -c9- | sort -u | tr '\n' ' ')"
X
scp -qF ssh.conf e/look.sh fco-1:/root/e/; look() { $S fco-1 bash /root/e/look.sh; }
look; $S fco-3 '/usr/local/bin/k3s-killall.sh >/dev/null 2>&1; systemctl disable --now k3s-agent; /usr/local/bin/k3s-agent-uninstall.sh >/dev/null 2>&1; rm -rf /var/lib/rancher /etc/rancher'; $S fco-1 'kubectl delete node fco-3'; echo "$(date +%T) fco-3 is gone"
for i in $(seq 21); do sleep 20; look; done
$S fco-3 "IP=\$(ip -4 -o a show ens7 | awk '{print \$4}' | cut -d/ -f1); curl -sfL https://get.k3s.io | INSTALL_K3S_CHANNEL=stable K3S_TOKEN=$T K3S_URL=https://$M:6443 sh -s - agent --node-name fco-3b --node-ip \$IP --flannel-iface ens7 >/dev/null 2>&1"; echo "$(date +%T) new machine fco-3b"
$S fco-2 cat /root/op.tar | $S fco-3 'k3s ctr -n k8s.io images import - >/dev/null'; $S fco-2 cat /root/fc.tar | $S fco-3 'k3s ctr -n k8s.io images import - >/dev/null'
for i in $(seq 27); do sleep 20; L=$(look); echo "$L"; grep -q leaving <<< "$L" || ! grep -q ' ready True available' <<< "$L" || break; done
