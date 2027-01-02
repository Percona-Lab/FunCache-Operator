# FunCache by itself: B3, R1, R2 and what else may go wrong. Nothing behind the groups; that is no mistake
which jq >/dev/null || (apt-get update -qq; apt-get install -y -qq jq) >/dev/null 2>&1
mkdir -p /root/rl && cd /root/rl && rm -rf * && chmod 777 .
new=ghcr.io/percona-lab/funcache:main-3cec7b55c01c; old=ghcr.io/percona-lab/funcache:27.1.2
for i in $new $old; do k3s ctr image pull $i >/dev/null 2>&1; done
run() { stop; k3s ctr run --rm --net-host --mount type=bind,src=/root/rl,dst=/c,options=rbind:ro "$1" rl funcache serve -c /c/f.toml >log 2>&1 & sleep 2.5; }
stop() { k3s ctr task kill -s KILL rl >/dev/null 2>&1; sleep 1; k3s ctr container rm rl >/dev/null 2>&1; }
g() { printf '[[group]]\nname = "%s"\nlisten = "127.0.0.1:%s"\nbackend.address = "127.0.0.1:1"\n%s\n' "$1" "$2" "$3"; }
use() { cat > f.new; mv f.new f.toml; }
st() { curl -s -m 3 127.0.0.1:3380/v1/state | jq -c '{error_group:.config.error_group, errors:[(.config.errors//[])[]|[.server_group,(.message|gsub("\n";" ")|.[0:170])]], same:(.config.applied==.config.seen), groups:[.server_groups[]|.name], gi:[.problems[]|select(.code|test("Invalid"))|[.code,.severity,.server_group]], restart:.config.restart_needed}' || echo "NOT RUNNING: $(tail -3 log | cut -c1-300)"; }
H=$'reload_interval = "1s"\n'; S=$H$'skip_invalid_groups = true\n'
echo "## strict"; (echo "$H"; g a 4001; g b 4002) | use; run $new; st
(echo "$H"; g a 4001; g b 4002 'colour = 1'; g c 4003 $'[group.monitor]\nuser = "m"\npassword_file = "/c/pw"') | use; sleep 2.5; echo "b misspelt, c waits for a file: $(st)"
(echo "$H"; g a 4001; g b 4002; g c 4003 $'[group.monitor]\nuser = "m"\npassword_file = "/c/pw"') | use; sleep 2.5; echo "b repaired: $(st)"; echo x > pw; sleep 2.5; echo "file came: $(st)"
echo "## skip"; (echo "$S"; g a 4001; g b 4002; g c 4003 $'[group.monitor]\nuser = "m"\npassword_file = "/c/pw"') | use; sleep 2.5; echo "switched on by reload: $(st)"
(echo "$S"; g a 4001; g b 4002 'colour = 1'; g c 4003 $'[group.monitor]\nuser = "m"\npassword_file = "/c/pw"'; g d 4004 'colour = 1') | use; sleep 2.5; echo "b wrong, d new and wrong: $(st)"
rm pw; (echo "$S"; echo 'compression_level = 3'; g a 4001; g b 4002; g c 4003 $'[group.monitor]\nuser = "m"\npassword_file = "/c/pw"') | use; sleep 2.5; echo "c's file is gone AND a common setting changes: $(st)"
echo x > pw; sleep 2.5; echo "file is back: $(st)"
(echo "$S"; g a 4001; g b 4002 'colour = 1') | use; run $new; echo "start, b wrong: $(st)"
(echo "$S"; g a 4001; g b 4001) | use; sleep 2.5; echo "b takes a's port: $(st)"
(echo "$S"; g b 4002 'colour = 1') | use; sleep 2.5; echo "only b, wrong, a removed: $(st)"
run $new; echo "start with only b, wrong: $(st)"
echo "## an older version with the new setting in the same file"; (echo "$H"; g a 4001) | use; run $old; (echo "$S"; g a 4001) | use; sleep 2.5; curl -s 127.0.0.1:3380/v1/state | jq -c .config; run $old; echo "start: $(st)"
echo "## log lines in 20 s with a mistake that stays"; (echo "$S"; g a 4001; g b 4002 'colour = 1') | use; run $new; n=$(wc -l <log); m=$(awk '/VmRSS/{print $2}' /proc/$(pgrep -f 'serve -c /c/f.toml' | tail -1)/status); sleep 20; echo "$(( $(wc -l <log)-n )) lines, memory $m -> $(awk '/VmRSS/{print $2}' /proc/$(pgrep -f 'serve -c /c/f.toml' | tail -1)/status) kB"; stop
