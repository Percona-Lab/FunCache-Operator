from lib import *
import sys, os
tag, N = sys.argv[1], int(os.environ.get("N", 1500))
d = con(svc("db"), 3306); t = "r_" + tag
one(d, f"DROP TABLE IF EXISTS {t}"); one(d, f"CREATE TABLE {t} (id int primary key, v mediumtext)")
for i in range(0, N, 50): one(d, f"INSERT INTO {t} VALUES " + ",".join(f"({j}, CONCAT(" + ",".join(["HEX(RANDOM_BYTES(1000))"] * 15) + "))" for j in range(i, i + 50)))
L = [p[1] for p in pods("local")]; 
def read(ip):
    b = answers(ip)
    def part(k):
        c = con(ip)
        for i in range(k, N, 6): one(c, f"/* sqlcache: ttl=3600s */ SELECT id, v FROM {t} WHERE id = {i}")
    T = [threading.Thread(target=part, args=(k,)) for k in range(6)]; [x.start() for x in T]; [x.join() for x in T]
    a = answers(ip); return {k: a[k] - b.get(k, 0) for k in a if a[k] != b.get(k, 0)}
print(f"ROLL {tag} | filling:", read(L[0]))
print(f"ROLL {tag} | read by another proxy before:", read(L[1]))
s = time.time(); sh("kubectl -n fc rollout restart sts/node"); sh("kubectl -n fc rollout status sts/node --timeout 90s"); print(f"ROLL {tag} | all nodes replaced in {time.time()-s:.0f} s"); time.sleep(4)
print(f"ROLL {tag} | read by a third proxy after:", read(L[2]))
for p in pods("node"):
    for l in sh(f"kubectl -n fc logs {p[0]} -c funcache").splitlines(): 
        if "handed" in l or "leaving" in l: print(f"ROLL {tag} | {p[0]}:", l.split("funcache::")[-1][-110:])
