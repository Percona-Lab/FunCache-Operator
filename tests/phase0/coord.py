from lib import *
# The operator replaces one FoundationDB pod, which is a coordinator, while proxies of both client versions run.
P = {n: ip for n, ip, _ in pods("x") if n.startswith("good")} | {n: ip for n, ip, _ in pods("proxy")[:1]}
cs = lambda: sh("kubectl -n fdb get foundationdbcluster fdb -o jsonpath='{.status.connectionString}'")
a = open('cs0').read() if os.path.exists('cs0') else cs(); open('cs0','w').write(a)
t0 = time.time(); ch = None; down = collections.Counter(); n = 0
while time.time() - t0 < 100:
    n += 1
    for k, ip in P.items():
        try:
            if not any(l.startswith("funcache_foundationdb_available") and l.endswith(" 1") for l in metrics(ip)): down[k] += 1
        except Exception as e: down[k + " no answer"] += 1
    if ch is None and cs() != a: ch = round(time.time() - t0); print("COORD | coordinators changed after", ch, "s"); 
    if ch is not None and time.time() - t0 > ch + 30: break
    time.sleep(1)
print("COORD | of", n, "looks, FoundationDB not available in:", dict(down)); print(sh("kubectl -n fdb get pod -l foundationdb.org/fdb-cluster-name=fdb"))
for k in P: print("COORD |", k, "file now:", sh(f"kubectl -n fc exec {k} -c funcache -- cat /run/fc/fdb.cluster")[-250:] .strip() == cs().strip()[-250:] and "updated" or "old")
