import sys
# gen.py LIBVERSION ADDRESS(dns|ip) LEAVE
lib, addr, leave = sys.argv[1:4]
a = "$(hostname).nodes.fc.svc.cluster.local" if addr == "dns" else "$POD_IP"
SEC = "{allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}"
PODSEC = "{runAsNonRoot: true, runAsUser: 12345, runAsGroup: 12345, fsGroup: 12345, seccompProfile: {type: RuntimeDefault}}"
ANTI = lambda app: f"{{podAntiAffinity: {{requiredDuringSchedulingIgnoredDuringExecution: [{{topologyKey: kubernetes.io/hostname, labelSelector: {{matchLabels: {{app: {app}}}}}}}]}}}}"
IMG = f"localhost/funcache:27.1.1-fdb{lib}"
def pod(app, cmd, port, conf, grace, anti=True, res="{requests: {cpu: 200m, memory: 256Mi}, limits: {memory: 768Mi}}"):
    return f"""
    metadata: {{labels: {{app: {app}}}}}
    spec:
      automountServiceAccountToken: false
      terminationGracePeriodSeconds: {grace}
      securityContext: {PODSEC}
      {"affinity: " + ANTI(app) if anti else ""}
      initContainers:
      - name: conf
        image: docker.io/library/busybox:1.37
        securityContext: {SEC}
        env: [{{name: POD_IP, valueFrom: {{fieldRef: {{fieldPath: status.podIP}}}}}}]
        command: [sh, -c, 'cp /fdb/cluster-file /run/fc/fdb.cluster && sed "s/@ADDR@/{a}/" /in/{conf} > /run/fc/fc.toml']
        volumeMounts: [{{name: run, mountPath: /run/fc}}, {{name: in, mountPath: /in}}, {{name: fdb, mountPath: /fdb}}]
      containers:
      - name: funcache
        image: {IMG}
        imagePullPolicy: Never
        args: [{cmd}, -c, /run/fc/fc.toml]
        securityContext: {SEC}
        resources: {res}
        readinessProbe: {{tcpSocket: {{port: {port}}}, periodSeconds: 2}}
        volumeMounts: [{{name: run, mountPath: /run/fc}}]
      volumes:
      - {{name: run, emptyDir: {{}}}}
      - {{name: in, configMap: {{name: fc}}}}
      - {{name: fdb, configMap: {{name: fdb-config}}}}
"""
proxy = """
      cluster = "shop"
      listen = "0.0.0.0:3307"
      [backend]
      address = "db.fc.svc.cluster.local:3306"
      [cache]
      local_size = "64MB"
      [fdb]
      cluster_file = "/run/fc/fdb.cluster"
      [shared]
      share = "always"
      [admin]
      listen = "0.0.0.0:3380"
      token = "test"
"""
node = f"""
      [fdb]
      cluster_file = "/run/fc/fdb.cluster"
      [node]
      listen = "0.0.0.0:3390"
      address = "@ADDR@:3390"
      size = "256MB"
      leave_time = "{leave}s"
"""
print(f"""
apiVersion: v1
kind: ConfigMap
metadata: {{name: fc}}
data:
  proxy.toml: |{proxy}
  node.toml: |{node}
  both.toml: |{proxy}{node[node.index("      [node]"):]}
---
apiVersion: v1
kind: Service
metadata: {{name: nodes}}
spec: {{clusterIP: None, publishNotReadyAddresses: true, selector: {{app: node}}, ports: [{{port: 3390}}]}}
---
apiVersion: v1
kind: Service
metadata: {{name: shop-cache}}
spec: {{selector: {{app: proxy}}, ports: [{{name: sql, port: 3306, targetPort: 3307}}]}}
---
apiVersion: v1
kind: Service
metadata: {{name: shop-local}}
spec: {{trafficDistribution: PreferSameNode, selector: {{app: local}}, ports: [{{name: sql, port: 3306, targetPort: 3307}}]}}
---
apiVersion: v1
kind: Service
metadata: {{name: db}}
spec: {{selector: {{app: db}}, ports: [{{port: 3306}}]}}
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {{name: node}}
spec:
  serviceName: nodes
  replicas: 3
  selector: {{matchLabels: {{app: node}}}}
  template: {pod("node", "node", 3390, "node.toml", int(leave) + 15)}
---
apiVersion: apps/v1
kind: Deployment
metadata: {{name: proxy}}
spec:
  replicas: 3
  strategy: {{rollingUpdate: {{maxSurge: 1, maxUnavailable: 0}}}}
  selector: {{matchLabels: {{app: proxy}}}}
  template: {pod("proxy", "serve", 3307, "proxy.toml", 30, anti=False)}
---
apiVersion: apps/v1
kind: DaemonSet
metadata: {{name: local}}
spec:
  selector: {{matchLabels: {{app: local}}}}
  template: {pod("local", "serve", 3307, "proxy.toml", 30, anti=False)}
""")
