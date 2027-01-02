"""KILL QUERY and PostgreSQL's cancel from each proxy for a session on each other one; through pod addresses."""
import pymysql, subprocess, threading, time, json, os
o = json.loads(subprocess.check_output("kubectl -n shop get pod -l app.kubernetes.io/component=proxy -o json", shell=True))
ips = [p["status"]["podIP"] for p in o["items"]]
port = {g: int(subprocess.check_output(f"kubectl -n shop get fcg {g} -o jsonpath={{.status.proxyPort}}", shell=True)) for g in ("orders", "reports")}
con = lambda ip: pymysql.connect(host=ip, port=port["orders"], user="root", password="test", database="shop", autocommit=True)
for a in ips:
    for b in ips:
        c = con(a); cid = c.thread_id(); r = {}
        def run():
            t = time.time()
            try: cur = c.cursor(); cur.execute("select sleep(6)"); r["x"] = f"result {cur.fetchall()}"
            except Exception as e: r["x"] = f"{e.args[0]}"
            r["t"] = time.time() - t
        t = threading.Thread(target=run); t.start(); time.sleep(0.4)
        k = con(b)
        try: k.cursor().execute(f"KILL QUERY {cid}"); how = "ok"
        except Exception as e: how = str(e.args)
        t.join(); print("same" if a == b else "other", "proxy: KILL", how, "->", r["x"], f"after {r['t']:.2f} s")
