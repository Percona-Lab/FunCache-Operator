set -e; mkdir -p /root/img && cd /root/img
for v in 7.4.8 7.4.11; do curl -fsSL -o fdb-$v.deb https://github.com/apple/foundationdb/releases/download/$v/foundationdb-clients_$v-1_amd64.deb; done
curl -fsSL https://github.com/Percona-Lab/FunCache/releases/download/v27.1.1/funcache-27.1.1-linux-x86_64-foundationdb.tar.gz | tar xz --strip-components 1
cat > Dockerfile <<'D'
FROM docker.io/library/debian:12-slim
ARG V
COPY fdb-$V.deb /tmp/fdb.deb
RUN dpkg -i --force-depends /tmp/fdb.deb >/dev/null && rm /tmp/fdb.deb
COPY funcache /usr/local/bin/funcache
USER 1001:1001
ENTRYPOINT ["funcache"]
D
for v in 7.4.8 7.4.11; do podman build -q --build-arg V=$v -t localhost/funcache:27.1.1-fdb$v . ; done
podman save -m -o /root/img/fc.tar localhost/funcache:27.1.1-fdb7.4.8 localhost/funcache:27.1.1-fdb7.4.11
podman run --rm --read-only --user 12345 --cap-drop ALL localhost/funcache:27.1.1-fdb7.4.11 --version
ls -lh fc.tar
