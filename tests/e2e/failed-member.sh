#!/bin/bash
# A FoundationDB member fails for good on a healthy machine. The new one has to come to the same machine.
cd ~/funcache-op; S="ssh -F ssh.conf"; look() { $S fco-1 bash /root/e/look.sh; }
until grep -q 'ready True available, with all copies' <<< "$(look)"; do sleep 10; done; sleep 20; look
$S fco-1 'export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; kubectl -n shop patch fcc cache --type merge -p "{\"spec\":{\"foundationdb\":{\"managed\":{\"replaceAfter\":\"1m\"}}}}"; P=$(kubectl -n shop get pod -l foundationdb.org/fdb-cluster-name=cache-fdb -o name | head -1); echo "$P fails from now on"; kubectl -n shop set image $P foundationdb=ghcr.io/percona-lab/funcache:nope foundationdb-kubernetes-sidecar=ghcr.io/percona-lab/funcache:nope'
for i in $(seq 36); do sleep 20; L=$(look); echo "$L"; [ $i -gt 8 ] && ! grep -q leaving <<< "$L" && grep -q ' ready True available' <<< "$L" && break; done
