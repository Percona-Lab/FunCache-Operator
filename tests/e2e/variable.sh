# The variable by itself: both versions, both ways to say it, and right lines
which jq >/dev/null || (apt-get update -qq; apt-get install -y -qq jq mysql-client) >/dev/null 2>&1
mkdir -p /root/rl && cd /root/rl && rm -rf * && chmod 777 .
new=ghcr.io/percona-lab/funcache:27.1.3; old=ghcr.io/percona-lab/funcache:27.1.2
for i in $new $old; do k3s ctr image pull $i >/dev/null 2>&1 || echo "no $i"; done
stop() { k3s ctr task kill -s KILL rl >/dev/null 2>&1; sleep 1; k3s ctr container rm rl >/dev/null 2>&1; }
run() { stop; i=$1; e=$2; shift 2; k3s ctr run --rm --net-host ${e:+--env "$e"} --mount type=bind,src=/root/rl,dst=/c,options=rbind:ro $i rl funcache serve -c /c/f.toml "$@" >log 2>&1 & sleep 2.5; }
g() { printf '[[group]]\nname = "%s"\nlisten = "127.0.0.1:%s"\nbackend.address = "127.0.0.1:1"\n%s\n' "$1" "$2" "$3"; }
use() { cat > f.new; mv f.new f.toml; }
st() { s=$(curl -s -m 3 127.0.0.1:3380/v1/state); [ -n "$s" ] || { echo "NOT RUNNING: $(grep -v '^$' log | tail -4 | tr '\n' ' ' | cut -c1-260)"; return; }; jq -c '{v:.version, e:.config.error, errors:[(.config.errors//[])[]|[.server_group,(.message|gsub("\n";" ")|.[0:110])]], same:(.config.applied==.config.seen), groups:[.server_groups[]|.name], gi:[.problems[]|select(.code|test("Invalid"))|[.code,.severity,.server_group]]}' <<<"$s" | cut -c1-600; }
V=FUNCACHE_SKIP_INVALID_GROUPS; H='reload_interval = "1s"'
bad() { echo "$H"; g a 4001; g b 4002 'colour = 1'; }; good() { echo "$H"; g a 4001; g b 4002; }
good | use; run $old $V=true; echo "27.1.2 with the variable: $(st)"; bad | use; sleep 2; echo "  then a mistake: $(st)"
for e in true 1 yes false 0 "" maybe; do run $new "$V=$e"; echo "new, '$e': $(st)"; done
run $new ""; echo "new, nothing: $(st)"; run $new "" --skip-invalid-groups; echo "new, option: $(st)"; run $new $V=false --skip-invalid-groups; echo "option, variable false: $(st)"
(echo 'skip_invalid_groups = false'; bad) | use; run $new $V=true; echo "file false, variable true: $(st)"
good | use; sleep 2.5; echo "repaired: $(st)"; bad | use; sleep 2.5; echo "b wrong by reload: $(st)"
(echo 'surprise = 1'; printf '[cache]\nlocal_size = "40%%"\n'; g a 4001; g b 4002 'colour = 1') | use; stop
chk() { k3s ctr run --rm --env $V=true --mount type=bind,src=/root/rl,dst=/c,options=rbind:ro $new chk funcache check -c /c/f.toml 2>&1 | grep -v 'expected\|^ *|$\|^$'; }
echo "check, lines 1 and 12:"; chk; grep -n 'surprise\|colour' f.toml
printf 'reload_interval = "1s"\ncache.local_size = "40%%"\nsurprise = 1\n' | use; echo "dotted, line 3:"; chk
