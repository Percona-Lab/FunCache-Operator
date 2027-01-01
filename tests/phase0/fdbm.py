from lib import *
import yaml
cf = sh("kubectl -n fdb get cm fdb-config -o json | jq -r '.data[\"cluster-file\"]'")
head, hosts = cf.split("@"); hs = hosts.split(",")
files = {"good": cf, "dead": head + "@" + ",".join(h.replace("fdb-storage-", "gone-") for h in hs), "stale": head + "@" + ",".join([hs[0].replace("fdb-storage-", "gone-")] + hs[1:])}
docs = [dict(apiVersion="v1", kind="ConfigMap", metadata=dict(name="cf-" + k, namespace="fc"), data={"cluster-file": v}) for k, v in files.items()]
base = [x for x in yaml.safe_load_all(open("fc.yaml")) if x and x["kind"] == "Deployment"][0]["spec"]["template"]
import copy
def pod(name, f, cmd, conf, lib):
    t = copy.deepcopy(base); s = t["spec"]; s["restartPolicy"] = "Always"; s["terminationGracePeriodSeconds"] = 1
    s["volumes"][2]["configMap"]["name"] = "cf-" + f
    i = s["initContainers"][0]; i["command"][2] = i["command"][2].replace("proxy.toml", conf).replace("> /run/fc/fc.toml", "| sed 's/^      prefix.*//; s/\\[fdb\\]/[fdb]\\n      prefix = \"" + name + "\"/' > /run/fc/fc.toml")
    c = s["containers"][0]; c["args"][0] = cmd; c["image"] = "localhost/funcache:27.1.1-fdb" + lib; c.pop("readinessProbe")
    docs.append(dict(apiVersion="v1", kind="Pod", metadata=dict(name=name, namespace="fc", labels=dict(app="x")), spec=s))
for l in ("7.4.8", "7.4.11"):
    for f in ("good", "stale"):
        pod(f"{f}-{l.replace('.', '')}", f, "serve", "proxy.toml", l); p = docs[-1]["spec"]
        p["initContainers"].append(dict(name="ext", image=p["containers"][0]["image"], imagePullPolicy="Never", securityContext=p["containers"][0]["securityContext"],
            command=["sh", "-c", "mkdir -p /run/fc/ext && cp /usr/lib/libfdb_c.so /run/fc/ext/libfdb_c_ext.so && ls /run/fc/ext"], volumeMounts=p["containers"][0]["volumeMounts"]))
        p["containers"][0]["env"] = [dict(name="FDB_NETWORK_OPTION_EXTERNAL_CLIENT_DIRECTORY", value="/run/fc/ext"), dict(name="FDB_NETWORK_OPTION_DISABLE_LOCAL_CLIENT", value="")]
open("x.yaml", "w").write(yaml.safe_dump_all(docs))
print(sh("kubectl -n fc delete pod -l app=x --now 2>&1; kubectl apply -f x.yaml 2>&1 | grep -v configmap")); t0 = time.time(); seen = {}
while time.time() - t0 < 30:
    for n, ip, _ in pods("x"):
        if n.startswith(("good", "stale")) and ip and n not in seen:
            try:
                v = [l for l in metrics(ip) if l.startswith("funcache_foundationdb_available")]
                if v and v[0].endswith(" 1"): seen[n] = round(time.time() - t0)
            except Exception: pass
    time.sleep(1)
print("FDB | seconds until FoundationDB available:", seen)
print(sh("kubectl -n fc get pod -l app=x"))
for n in ("good-748", "stale-748", "stale-7411"): print("FDB |", n, "|", sh(f"(kubectl -n fc logs {n} -c funcache -p || kubectl -n fc logs {n} -c funcache) 2>/dev/null | sed 's/\\x1b\\[[0-9;]*m//g' | tail -3 | cut -c1-260"))
