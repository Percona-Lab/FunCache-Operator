from lib import *
# 40 clients with short transactions through the Service while all three proxies are replaced
d = con(svc("db"), 3306); one(d, "CREATE TABLE IF NOT EXISTS tx (id bigint auto_increment primary key, who int)"); d.close()
ip = svc("shop-cache"); stop = time.time() + 55; n = collections.Counter(); L = threading.Lock()
def run(i):
    c = None
    while time.time() < stop:
        step = "connect"
        try:
            if c is None: c = con(ip, 3306)
            step = "begin"; one(c, "BEGIN"); step = "in transaction"; one(c, f"INSERT INTO tx(who) VALUES ({i})"); time.sleep(.03); one(c, "SELECT 1"); step = "commit"; one(c, "COMMIT")
            with L: n["committed"] += 1
            time.sleep(.01)
        except Exception as e:
            with L: n[f"failed: {step} ({e.args[0]})"] += 1
            c = None; time.sleep(.05)
T = [threading.Thread(target=run, args=(i,)) for i in range(40)]; [t.start() for t in T]
time.sleep(5); sh("kubectl -n fc rollout restart deploy/proxy"); print("DRAIN |", sh("kubectl -n fc rollout status deploy/proxy --timeout 45s").splitlines()[-1])
[t.join() for t in T]
for k, v in n.most_common(): print("DRAIN |", v, k)
