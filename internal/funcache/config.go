// SPDX-License-Identifier: Apache-2.0

// Package funcache knows FunCache itself: its configuration, and what it says about its state.
package funcache

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"k8s.io/apimachinery/pkg/api/resource"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
)

// Ports and paths inside the pods.
const (
	AdminPort  = 3380
	HealthPort = 3381
	NodePort   = 3390
	// Server groups get ports from here on.
	FirstPort = 10000
	LastPort  = 19999

	ConfigDir = "/etc/funcache/config"
	FilesDir  = "/etc/funcache/files"
	AdminDir  = "/etc/funcache/admin"
	TLSDir    = "/etc/funcache/tls"
	FDBDir    = "/etc/funcache/fdb"
	StateDir  = "/var/lib/funcache"

	ClusterFile = "fdb.cluster"
)

// Table is a part of a TOML document.
type Table = map[string]any

// Settings that the operator makes, and so refuses elsewhere. A name without a dot stands for all below it.
var (
	ownedByOperator = []string{"cluster", "protocol", "listen", "socket_mode", "max_connections", "group", "users", "backend", "reads", "name",
		"reload_interval", "connection_max_age", "memory", "admin.tls",
		"mirror", "policy", "quota", "user_quota", "user_quotas", "node", "health", "shutdown", "tls", "cache.local_size",
		"fdb.cluster_file", "fdb.state_dir", "fdb.prefix", "admin.listen", "admin.mcp"}
	ownedInGroup = []string{"name", "protocol", "listen", "users", "policy", "backend.address", "backend.tls", "backend.ca",
		"monitor.user", "monitor.servers", "invalidation.enabled", "invalidation.user", "reads.listen", "reads.max_lag",
		"reads.fallback"}
)

// Parse reads additional settings, and refuses those that are not for people to set here.
func Parse(text string, group bool) (Table, error) {
	t := Table{}
	if err := toml.Unmarshal([]byte(text), &t); err != nil {
		return nil, fmt.Errorf("configuration is not valid TOML: %w", err)
	}
	owned := ownedByOperator
	if group {
		owned = ownedInGroup
	}
	return t, check(t, "", owned)
}

func check(t Table, path string, owned []string) error {
	for _, k := range slices.Sorted(maps.Keys(t)) {
		p := strings.TrimPrefix(path+"."+k, ".")
		if slices.Contains(owned, p) {
			return fmt.Errorf("configuration: %s is set by the operator", p)
		}
		// A file could be a Secret of another tenant.
		if strings.HasSuffix(k, "_file") || k == "ca" {
			return fmt.Errorf("configuration: %s is not possible here, files come from Secrets", p)
		}
		if k == "password" || k == "token" || k == "read_token" {
			return fmt.Errorf("configuration: %s does not belong here, everybody who sees this resource could read it", p)
		}
		if s, ok := t[k].(Table); ok {
			if err := check(s, p, owned); err != nil {
				return err
			}
		}
		if l, ok := t[k].([]any); ok {
			for _, x := range l {
				if s, ok := x.(Table); ok {
					if err := check(s, p, owned); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// put sets a value deep inside, with dots between the names.
func put(t Table, path string, v any) {
	names := strings.Split(path, ".")
	for _, n := range names[:len(names)-1] {
		next, ok := t[n].(Table)
		if !ok {
			next = Table{}
			t[n] = next
		}
		t = next
	}
	t[names[len(names)-1]] = v
}

func size(q resource.Quantity) string { return fmt.Sprint(q.Value()) }
func duration(d time.Duration) string { return fmt.Sprintf("%dms", d.Milliseconds()) }
func listen(port int32) string        { return fmt.Sprintf("0.0.0.0:%d", port) }
func file(group, name string) string  { return FilesDir + "/" + FileKey(group, name) }

// FileKey is the name of a file of a group in the Secret with the files of all groups.
func FileKey(group, name string) string { return group + "." + name }

// Files of a server group.
const (
	MonitorUser     = "monitor.user"
	MonitorPassword = "monitor.password"
	LogUser         = "log.user"
	LogPassword     = "log.password"
	CA              = "ca.crt"
)

// Hosts adds the usual port where there is none.
func Hosts(p v1.Protocol, hosts []string) ([]string, error) {
	var out []string
	for _, h := range hosts {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if strings.ContainsAny(h, " /@\"\n") {
			return nil, fmt.Errorf("%q is not host:port", h)
		}
		if i := strings.LastIndex(h, ":"); i < 0 || strings.HasSuffix(h, "]") {
			h = fmt.Sprintf("%s:%d", h, p.DefaultPort())
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no address of a server")
	}
	return out, nil
}

// Group makes the section of one server group.
func Group(g *v1.FunCacheServerGroup, hosts []string, port, readsPort int32, standalone bool) (Table, error) {
	s := &g.Spec
	t, err := Parse(s.Configuration, true)
	if err != nil {
		return nil, err
	}
	t["name"] = g.Name
	t["protocol"] = string(s.Protocol)
	t["listen"] = listen(port)
	put(t, "backend.address", hosts)
	put(t, "backend.tls", s.Backend.TLS.Mode)
	if s.Backend.TLS.CASecretRef != nil {
		put(t, "backend.ca", file(g.Name, CA))
	}
	if standalone {
		// Rules that are set live last as long as the pod.
		put(t, "policy.file", StateDir+"/rules-"+g.Name+".toml")
	}
	if s.Monitor != nil {
		put(t, "monitor.user_file", file(g.Name, MonitorUser))
		put(t, "monitor.password_file", file(g.Name, MonitorPassword))
	}
	if i := s.Invalidation; i != nil && i.Enabled {
		put(t, "invalidation.enabled", true)
		if i.CredentialsSecretRef != nil {
			put(t, "invalidation.user_file", file(g.Name, LogUser))
			put(t, "invalidation.password_file", file(g.Name, LogPassword))
		}
	}
	if r := s.Reads; r != nil && r.Enabled {
		put(t, "reads.listen", listen(readsPort))
		put(t, "reads.max_lag", duration(r.MaxLag.Duration))
		put(t, "reads.fallback", r.Fallback)
	}
	if l := s.Limits; l != nil {
		limits(t, "quota", l.Group)
		limits(t, "user_quota", l.EveryUser)
	}
	return t, nil
}

func limits(t Table, name string, l *v1.Limits) {
	if l == nil {
		return
	}
	set := func(k string, v any) { put(t, name+"."+k, v) }
	if l.LocalSize != nil {
		set("local_size", size(*l.LocalSize))
	}
	if l.SharedSize != nil {
		set("shared_size", size(*l.SharedSize))
	}
	for k, n := range map[string]*int64{"max_connections": l.MaxConnections, "database_running": l.DatabaseRunning, "database_queries": l.DatabaseQueries,
		"request_units": l.RequestUnits} {
		if n != nil {
			set(k, *n)
		}
	}
	if l.DatabaseTimeout != nil {
		set("database_timeout", duration(l.DatabaseTimeout.Duration))
	}
	if l.DatabaseWait != nil {
		set("database_wait", duration(l.DatabaseWait.Duration))
	}
	if l.DatabaseTrial != nil {
		set("database_trial", *l.DatabaseTrial)
	}
}

func fdb(t Table, c *v1.FunCacheCluster) {
	put(t, "fdb.cluster_file", FDBDir+"/"+ClusterFile)
	put(t, "fdb.state_dir", StateDir)
	put(t, "fdb.prefix", Prefix(c))
}

// Prefix of everything that the tier has in FoundationDB.
func Prefix(c *v1.FunCacheCluster) string { return c.Namespace + "." + c.Name }

// Proxy makes the configuration of all proxies, without the groups.
func Proxy(c *v1.FunCacheCluster) (Table, error) {
	t, err := Parse(c.Spec.Configuration, false)
	if err != nil {
		return nil, err
	}
	// Changes of the file, without a restart.
	t["reload_interval"] = "2s"
	// Do less before the container is full, instead of being killed.
	put(t, "memory.limit", "auto")
	if a := c.Spec.Proxy.ConnectionMaxAge; a != nil {
		t["connection_max_age"] = duration(a.Duration)
	}
	p := &c.Spec.Proxy
	t["max_connections"] = int64(p.MaxConnections)
	put(t, "cache.local_size", size(p.LocalCache))
	put(t, "admin.listen", listen(AdminPort))
	put(t, "admin.token_file", AdminDir+"/token")
	put(t, "admin.read_token_file", AdminDir+"/read-token")
	put(t, "admin.mcp", c.Spec.Admin.MCP)
	put(t, "health.listen", listen(HealthPort))
	put(t, "shutdown.delay", duration(p.Drain.Delay.Duration))
	put(t, "shutdown.drain", duration(p.Drain.Timeout.Duration))
	if c.Spec.TLS.Mode == v1.TLSOff {
		put(t, "tls.mode", "off")
	} else {
		put(t, "tls.mode", "on")
		put(t, "tls.cert", TLSDir+"/tls.crt")
		put(t, "tls.key", TLSDir+"/tls.key")
		if c.Spec.Admin.TLS {
			put(t, "admin.tls.cert", TLSDir+"/tls.crt")
			put(t, "admin.tls.key", TLSDir+"/tls.key")
		}
	}
	if c.Spec.FoundationDB != nil {
		fdb(t, c)
	}
	return t, nil
}

// Text makes the file of the proxies.
func Text(common Table, groups []Table) (string, error) {
	t := maps.Clone(common)
	t["group"] = groups
	return marshal(t)
}

// Node makes the configuration of all cache nodes. Name and address come from the command line.
func Node(c *v1.FunCacheCluster, leave time.Duration) (string, error) {
	all, err := Parse(c.Spec.Configuration, false)
	if err != nil {
		return "", err
	}
	// Only what a cache node looks at.
	t := Table{}
	for _, k := range []string{"fdb", "cache"} {
		if v, ok := all[k]; ok {
			t[k] = v
		}
	}
	fdb(t, c)
	put(t, "node.listen", listen(NodePort))
	put(t, "node.size", size(c.Spec.CacheNodes.Memory))
	put(t, "node.leave_time", duration(leave))
	// The others give back what belongs to this one before it counts as ready.
	put(t, "node.ready_wait", duration(max(time.Minute, 2*leave)))
	put(t, "memory.limit", "auto")
	put(t, "health.listen", listen(HealthPort))
	put(t, "health.metrics", true)
	return marshal(t)
}

func marshal(t Table) (string, error) {
	b, err := toml.Marshal(t)
	return "# Made by the FunCache operator. Changes here are lost.\n" + string(b), err
}
