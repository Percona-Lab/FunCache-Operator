from lib import *
P = pods("proxy")
res = collections.Counter()
def victim(c, out):
    t = time.time()
    try: one(c, "SELECT SLEEP(4)"); out.append(("done", time.time() - t))
    except Exception as e: out.append(("error " + str(e.args[0]), time.time() - t))
for a in P:
    for b in P:
        v, out = con(a[1]), []
        cid = one(v, "SELECT CONNECTION_ID()")[0][0]
        th = threading.Thread(target=victim, args=(v, out)); th.start(); time.sleep(.5)
        try: one(con(b[1]), f"KILL QUERY {v.thread_id()}"); k = "ok"
        except Exception as e: k = f"error {e.args[0]}"
        th.join()
        res[("same proxy" if a == b else "other proxy", "KILL " + k, "query ran full time" if out[0][1] > 3.5 else "query ended")] += 1
for k, n in res.items(): print("KILL |", n, *k, sep=" | ")
ids = collections.Counter(con(p[1]).thread_id() for p in P)
print("KILL | connection ids given out by the three proxies:", dict(ids))
