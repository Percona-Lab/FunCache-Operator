import json, os, subprocess, threading, time, urllib.request, collections
import pymysql
os.environ["KUBECONFIG"] = "/etc/rancher/k3s/k3s.yaml"
def sh(c, **k): return subprocess.run(c, shell=True, text=True, capture_output=True, **k).stdout.strip()
def pods(app):
    r = json.loads(sh(f"kubectl -n fc get pods -l app={app} -o json"))["items"]
    return [(p["metadata"]["name"], p["status"].get("podIP"), p["spec"].get("nodeName")) for p in r if not p["metadata"].get("deletionTimestamp")]
def svc(n): return sh(f"kubectl -n fc get svc {n} -o jsonpath='{{.spec.clusterIP}}'")
def con(h, port=3307, user="root", **k): return pymysql.connect(host=h, port=port, user=user, password="test", database="shop", autocommit=True, connect_timeout=10, **k)
def metrics(ip):
    r = urllib.request.Request(f"http://{ip}:3380/metrics", headers={"Authorization": "Bearer test"})
    return urllib.request.urlopen(r, timeout=10).read().decode().splitlines()
def answers(ip):
    return {l.split('source="')[1].split('"')[0]: int(float(l.split()[-1])) for l in metrics(ip) if l.startswith("funcache_answers_total{")}
def one(c, q, *a):
    with c.cursor() as x:
        x.execute(q, *a); return x.fetchall()
