# One tenant's CA is overwritten with something else. What becomes of the others?
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="kubectl -n ca"; kubectl create ns ca --dry-run=client -o yaml | kubectl apply -f - >/dev/null
openssl req -x509 -newkey rsa:2048 -nodes -keyout /dev/null -out /root/some-ca -subj /CN=x 2>/dev/null
sec() { $K create secret generic ca --from-file=ca.crt=$1 --dry-run=client -o yaml | $K apply -f - >/dev/null; }; sec /root/some-ca
g() { printf -- '---\napiVersion: funcache.fundataworks.com/v1alpha1\nkind: FunCacheServerGroup\nmetadata: {name: %s}\nspec: {clusterRef: {name: c}, protocol: mysql, backend: {hosts: [mysql.db.svc]%s}%s}\n' "$1" "$2" "$3"; }
T=', tls: {mode: verify, caSecretRef: {name: ca, key: ca.crt}}'
(printf 'apiVersion: funcache.fundataworks.com/v1alpha1\nkind: FunCacheCluster\nmetadata: {name: c}\nspec: {image: "ghcr.io/percona-lab/funcache:%s", proxy: {size: 2, localCache: 64Mi}}\n' $1; g secure "$T"; g other) | $K apply -f - >/dev/null
r() { for i in $(seq 60); do [ "$($K get fcg $1 -o jsonpath='{.status.conditions[?(@.type=="Applied")].status} {.status.observedGeneration}')" = "True $($K get fcg $1 -o jsonpath='{.metadata.generation}')" ] && break; sleep 0.5; done; echo "$2: $((i/2)) s"; }
r other "started"; r secure "secure"; ${BAD:-eval echo nonsense} > /root/non; sec /root/non; sleep 12; $K get fcg -o wide
$K patch fcg other --type merge -p "{\"spec\":{\"limits\":{\"everyUser\":{\"maxConnections\":$RANDOM}}}}" >/dev/null; sleep 2; r other "other tenant's change used after (30 = never)"; $K get fcg,fcc -o wide | cut -c1-240
$K delete pod -l app.kubernetes.io/component=proxy --wait=false >/dev/null; sleep 20; echo "proxies replaced:"; $K get pods --no-headers
sec /root/some-ca; sleep 15; echo "repaired:"; $K get fcg,fcc -o wide | cut -c1-200
