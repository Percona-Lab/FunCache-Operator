export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n shop"
pods() { $K get pod -l app.kubernetes.io/component=proxy -o name | cut -d- -f4 | xargs; }; echo "before: $(pods)"
bash e/under.sh threads 75 "$K patch fcc cache --type merge -p '{\"spec\":{\"configuration\":\"threads = 2\n[shared]\nshare = \\\"always\\\"\"}}'; sleep 8"; echo "after:  $(pods)"
$K get events --field-selector reason=Restart -o custom-columns=N:.message --no-headers
