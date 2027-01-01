export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
# the host knows the Services by name
sed -i '/# fc$/d' /etc/hosts
for x in $(kubectl get svc -A --no-headers | awk '$4 ~ /^[0-9]/ {print $1"/"$2"/"$4}'); do IFS=/ read ns s ip <<< "$x"; [[ $ns = shop || $ns = db ]] && echo "$ip $s.$ns.svc # fc" >> /etc/hosts; done
kubectl -n shop get secret cache-tls -o jsonpath='{.data.ca\.crt}' | base64 -d > /root/ca.crt
mysql -h mysql.db.svc -uroot -ptest shop 2>/dev/null <<'S'
CREATE TABLE IF NOT EXISTS acc (id INT PRIMARY KEY, v INT); INSERT IGNORE INTO acc WITH RECURSIVE n AS (SELECT 0 i UNION ALL SELECT i+1 FROM n WHERE i<200) SELECT i,0 FROM n;
CREATE TABLE IF NOT EXISTS item (id INT PRIMARY KEY AUTO_INCREMENT, k INT); INSERT INTO item(k) WITH RECURSIVE n AS (SELECT 0 i UNION ALL SELECT i+1 FROM n WHERE i<900) SELECT i%50 FROM n;
S
