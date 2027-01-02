"""nodes.py fill|check: 15,000 results of 30 KB through the tier, and how many of them came from the database."""
import pymysql, ssl, sys, threading, time
N = 15000; ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
d = pymysql.connect(host="mysql.db.svc", user="root", password="test", autocommit=True).cursor()
def sel(): d.execute("show global status like 'Com_select'"); return int(d.fetchone()[1])
a, t0, errs = sel(), time.time(), []
def f(i):
    try:
        c = pymysql.connect(host="orders-cache.shop.svc", user="root", password="test", database="shop", ssl=ctx, autocommit=True).cursor()
        for n in range(i, N, 32): c.execute(f"/* sqlcache: ttl=3000s */ SELECT id, b FROM rnd WHERE id = {n%200+1} AND {n} >= 0"); c.fetchall()
    except Exception as e: errs.append(str(e)[:100])
t = [threading.Thread(target=f, args=(i,)) for i in range(32)]; [x.start() for x in t]; [x.join() for x in t]
print(f"{sys.argv[1]}: {N} queries, {sel()-a} on the database, {time.time()-t0:.0f} s", errs[:3])
