#!/bin/bash
# A machine is lost for good; 100 s later an empty one with another name joins
cd ~/funcache-op; S="ssh -F ssh.conf"; M=$(cat master); T=$(cat token)
cat > t/look.sh <<'E'
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n fdb"
echo "$(date +%T) $($K get pod -l foundationdb.org/fdb-cluster-name=fdb -o json | jq -r '[.items[]|.metadata.name[12:]+"@"+(.spec.nodeName//"-")+":"+.status.phase]|join(" ")') avail=$($K get foundationdbcluster fdb -o jsonpath='{.status.health.available}') full=$($K get foundationdbcluster fdb -o jsonpath='{.status.health.fullReplication}') coord=$($K get foundationdbcluster fdb -o jsonpath='{.status.connectionString}' | grep -o 'storage-[0-9]*' | cut -c9- | tr '\n' ' ')"
E
scp -qF ssh.conf t/look.sh fco-1:/root/t/; look() { $S fco-1 bash /root/t/look.sh; }
look; $S fco-3 '/usr/local/bin/k3s-killall.sh >/dev/null 2>&1; systemctl disable --now k3s-agent; /usr/local/bin/k3s-agent-uninstall.sh >/dev/null 2>&1; rm -rf /var/lib/rancher /etc/rancher'; echo "fco-3 is gone"
$S fco-1 'kubectl delete node fco-3'
for i in 1 2 3 4 5; do sleep 20; look; done
$S fco-3 "IP=\$(ip -4 -o a show ens7 | awk '{print \$4}' | cut -d/ -f1); curl -sfL https://get.k3s.io | INSTALL_K3S_CHANNEL=stable K3S_TOKEN=$T K3S_URL=https://$M:6443 sh -s - agent --node-name fco-3b --node-ip \$IP --flannel-iface ens7 >/dev/null 2>&1"; echo "new machine fco-3b"
for i in $(seq 24); do sleep 20; look | tee -a lost.log; tail -1 lost.log | grep -q 'full=true' && [ "$(tail -1 lost.log | sed 's/.*coord=//' | xargs -n1 | grep -c -v -x "$LOST")" = 3 ] && ! tail -1 lost.log | grep -q "$LOST" && break; done
