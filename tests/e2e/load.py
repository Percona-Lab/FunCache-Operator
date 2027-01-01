"""load.py SECONDS CLIENTS OUT: short transactions through the tier, and cached reads. Connects again after a clean close
between transactions, as a pool does. Counts what an application would notice."""
import json, pymysql, random, ssl, sys, threading, time
secs, n, out = float(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
host = sys.argv[4] if len(sys.argv) > 4 else "orders-cache.shop.svc"
end, lock, C, errs = time.time() + secs, threading.Lock(), {}, {}
ctx = ssl.create_default_context(cafile="/root/ca.crt") if len(sys.argv) <= 5 else None
def count(k, e=None):
    with lock:
        C[k] = C.get(k, 0) + 1
        if e is not None: errs[f"{k}: {e}"[:160]] = errs.get(f"{k}: {e}"[:160], 0) + 1
def client(i):
    c = None
    while time.time() < end:
        if c is None:
            try: c = pymysql.connect(host=host, user="root", password="test", database="shop", ssl=ctx, connect_timeout=5, read_timeout=20)
            except Exception as e: count("connect failed", e); time.sleep(0.2); continue
            count("connects")
        cur, started = c.cursor(), False
        try:
            cur.execute("BEGIN"); started = True
            cur.execute("UPDATE acc SET v = v + 1 WHERE id = %s", (i,)); time.sleep(random.random() * 0.03)
            cur.execute("SELECT v FROM acc WHERE id = %s", (i,)); cur.fetchall()
            cur.execute("COMMIT"); started = False; count("transactions")
            cur.execute("/* sqlcache: ttl=60s */ SELECT count(*) FROM item WHERE k < %s", (random.randrange(50),)); cur.fetchall(); count("reads")
        except Exception as e:
            count("closed between transactions" if not started else "BROKEN", e); c = None
        time.sleep(random.random() * 0.03)
t = [threading.Thread(target=client, args=(i,)) for i in range(n)]
[x.start() for x in t]; [x.join() for x in t]
json.dump([C, errs], open(out, "w"), indent=1)
