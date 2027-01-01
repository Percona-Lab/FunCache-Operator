"""Fill all caches with different results of 1 KB to 400 KB, about 1.5 GB, for 50 s."""
import pymysql, random, ssl, threading, time
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
end, total, errs = time.time() + 50, [0], {}
def f(i):
    r = random.Random(i)
    while time.time() < end:
        try:
            c = pymysql.connect(host="orders-cache.shop.svc", user="root", password="test", database="shop", ssl=ctx, autocommit=True).cursor()
            for _ in range(300):
                n = r.choice([1000, 20000, 400000])
                c.execute(f"/* sqlcache: ttl=600s */ SELECT id, REPEAT(CHAR(65+k%20), {n}) FROM item WHERE id = {r.randrange(1, 900)} AND {r.randrange(10**9)} > 0"); total[0] += len(c.fetchall()[0][1])
                if time.time() > end: return
        except Exception as e: errs[str(e)[:80]] = errs.get(str(e)[:80], 0) + 1
t = [threading.Thread(target=f, args=(i,)) for i in range(24)]; [x.start() for x in t]; [x.join() for x in t]
print(total[0] >> 20, "MB read", errs)
