from lib import *
ip = svc("shop-local"); by = {x[1]: x for x in pods("local")}
# from fco-1 itself: which pod answers?
before = {i: sum(answers(i).values()) for i in by}
for _ in range(60): c = con(ip, 3306); one(c, "SELECT 1"); c.close()
print("LOCAL | queries from fco-1 by node of the proxy:", {by[i][2]: sum(answers(i).values()) - before[i] for i in by})
mine = [x for x in by.values() if x[2] == "fco-1"][0]
q = "/* sqlcache: ttl=600s */ SELECT COUNT(*) FROM information_schema_x"
d = con(svc("db"), 3306); one(d, "CREATE TABLE IF NOT EXISTS small (id int primary key, v varchar(200))"); one(d, "REPLACE INTO small VALUES (1, REPEAT('x',100))")
def lat(h, port, q, n=3000):
    c = con(h, port); one(c, q); v = []
    for _ in range(n): t = time.perf_counter(); one(c, q); v.append(time.perf_counter() - t)
    v.sort(); return round(v[n // 2] * 1000, 3), round(v[int(n * .99)] * 1000, 3)
h = "/* sqlcache: ttl=600s */ SELECT v FROM small WHERE id = 1"
other = [x for x in by.values() if x[2] != "fco-1"][0]
print("LOCAL | ms median, 99%: proxy on this node", lat(ip, 3306, h), "other node", lat(other[1], 3307, h), "database", lat(svc("db"), 3306, h))
