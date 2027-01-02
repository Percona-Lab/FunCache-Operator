export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
kubectl -n cm get fcg,fcc -o wide | cut -c1-150
for o in "&loadBalanced=true" "&directConnection=true"; do echo "$o"; kubectl -n cm exec deploy/mongo -- mongosh --quiet "mongodb://docs-cache:27017/shop?tls=true&tlsAllowInvalidCertificates=true&retryWrites=false$o" --eval 'db.b.drop(); db.b.insertMany([...Array(3000).keys()].map(i=>({i,x:"y".repeat(500)}))); let n=0; for (let r=0;r<20;r++) n+=db.b.find().batchSize(100).toArray().length; print("60000 expected:", n)' 2>&1 | tail -2; done
t=$(date +%s); kubectl delete ns repl cm --timeout 100s; echo "namespaces gone after $(($(date +%s)-t)) s"
bash e/helm.sh
kubectl -n shop delete fcc,fcg --all --wait=false; t=$(date +%s); kubectl -n shop wait --for delete fcc,fcg --all --timeout 60s; echo "all gone after $(($(date +%s)-t)) s"; kubectl -n shop get deploy,sts,svc,secret,cm,pdb,networkpolicy,job,foundationdbcluster --no-headers 2>/dev/null | awk '{print $1}' | xargs
