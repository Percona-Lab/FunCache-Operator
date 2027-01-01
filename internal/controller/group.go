// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

type group struct {
	g, old *v1.FunCacheServerGroup
	now    []metav1.Condition
	// Part of the configuration, now or from before.
	in bool
}

func (g *group) say(kind string, ok bool, reason, format string, a ...any) {
	p := pass{}
	p.say(kind, ok, reason, format, a...)
	g.now = append(g.now, p.now...)
}

func (g *group) unknown(kind, reason, text string) {
	g.now = append(g.now, metav1.Condition{Type: kind, Status: metav1.ConditionUnknown, Reason: reason, Message: text})
}

func (g *group) reads() bool { return g.g.Spec.Reads != nil && g.g.Spec.Reads.Enabled }

// finish sums up: ready if nothing is wrong.
func (g *group) finish(waiting v1.State) {
	s := &g.g.Status
	for _, c := range g.now {
		if c.Status == metav1.ConditionFalse {
			g.say(v1.ConditionReady, false, c.Reason, "%s", c.Message)
			s.State, s.Message = waiting, short(c.Message)
			return
		}
	}
	g.say(v1.ConditionReady, true, "Ready", "applications can connect")
	s.State, s.Message = v1.StateReady, ""
}

func (p *pass) publishGroup(ctx context.Context, g *group) error {
	s := &g.g.Status
	s.ObservedGeneration = g.g.Generation
	keep := []string{}
	if len(g.now) == 0 {
		// This pass did not come that far.
		keep = []string{v1.ConditionReady, v1.ConditionAccepted, v1.ConditionBackendReachable, v1.ConditionChangesFollowed}
	}
	s.Conditions = merge(s.Conditions, g.now, g.g.Generation, keep...)
	g.old.ResourceVersion = g.g.ResourceVersion
	return client.IgnoreNotFound(p.Status().Patch(ctx, g.g, client.MergeFrom(g.old)))
}

// assign gives ports of the proxies to new groups. A port that was free once is used again only after all others.
func (p *pass) assign(ctx context.Context) error {
	used := map[int32]bool{}
	for _, g := range p.groups {
		used[g.g.Status.ProxyPort], used[g.g.Status.ProxyReadsPort] = true, true
	}
	last := p.c.Status.LastPort
	next := func() (int32, error) {
		for range funcache.LastPort - funcache.FirstPort + 1 {
			last++
			if last < funcache.FirstPort || last > funcache.LastPort {
				last = funcache.FirstPort
			}
			if !used[last] {
				used[last] = true
				return last, nil
			}
		}
		return 0, fmt.Errorf("no port is free for another server group")
	}
	var err error
	for _, g := range p.groups {
		s := &g.g.Status
		if s.ProxyPort == 0 {
			if s.ProxyPort, err = next(); err != nil {
				return err
			}
		}
		if g.reads() && s.ProxyReadsPort == 0 {
			if s.ProxyReadsPort, err = next(); err != nil {
				return err
			}
		}
	}
	if last == p.c.Status.LastPort {
		return nil
	}
	// First what was given out, and only if nobody else did that at the same time.
	p.c.Status.LastPort = last
	now := p.c.Status.DeepCopy()
	if err := p.Status().Update(ctx, p.c); err != nil {
		return err
	}
	p.c.Status = *now
	for _, g := range p.groups {
		if g.g.Status.ProxyPort != g.old.Status.ProxyPort || g.g.Status.ProxyReadsPort != g.old.Status.ProxyReadsPort {
			if err := p.Status().Patch(ctx, g.g, client.MergeFrom(g.old)); err != nil {
				return err
			}
			g.old = g.g.DeepCopy()
		}
	}
	return nil
}

// config is what the pods get.
type config struct {
	proxy string
	// Changes when pods have to be replaced.
	proxyHash, nodeHash string
	groups              int
}

const lastGood = "groups.json"

// configure writes the configuration. A mistake in one group leaves that group as it was, and does not touch the others.
func (p *pass) configure(ctx context.Context) (*config, error) {
	if err := p.assign(ctx); err != nil {
		return nil, err
	}
	oldConfig, oldFiles := &corev1.ConfigMap{}, &corev1.Secret{}
	if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(p.c.Name+"-config"), oldConfig)); err != nil {
		return nil, err
	}
	if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(p.c.Name+"-files"), oldFiles)); err != nil {
		return nil, err
	}
	before := map[string]funcache.Table{}
	_ = json.Unmarshal([]byte(oldConfig.Data[lastGood]), &before)
	files, tables, good := map[string][]byte{}, []funcache.Table{}, map[string]funcache.Table{}
	restart := sha256.New()
	slices.SortFunc(p.groups, func(a, b *group) int { return strings.Compare(a.g.Name, b.g.Name) })
	for _, g := range p.groups {
		name := g.g.Name
		t, f, err := p.render(ctx, g)
		if err != nil {
			g.say(v1.ConditionAccepted, false, "ConfigurationInvalid", "%s", err)
			if t = before[name]; t == nil {
				continue
			}
			g.now[len(g.now)-1].Message += "; the proxies go on with the settings from before"
			f = map[string][]byte{}
			for k, v := range oldFiles.Data {
				if strings.HasPrefix(k, name+".") {
					f[k] = v
				}
			}
		} else {
			g.say(v1.ConditionAccepted, true, "Accepted", "part of the configuration")
		}
		g.in = true
		// Through JSON, so that what was kept from before looks the same as what is new.
		b, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		var same funcache.Table
		if err := json.Unmarshal(b, &same); err != nil {
			return nil, err
		}
		tables, good[name] = append(tables, whole(same).(funcache.Table)), same
		maps.Copy(files, f)
		// Passwords are read again by FunCache, this is not.
		restart.Write(f[funcache.FileKey(name, funcache.CA)])
	}
	out := &config{groups: len(tables)}
	var err error
	if out.proxy, err = funcache.Proxy(p.c, tables); err != nil {
		return nil, err
	}
	restart.Write([]byte(out.proxy))
	out.proxyHash = hex.EncodeToString(restart.Sum(nil))[:16]

	data := map[string]string{"proxy.toml": out.proxy}
	if b, err := json.Marshal(good); err == nil {
		data[lastGood] = string(b)
	}
	if n := p.c.Spec.CacheNodes; n != nil && p.c.Spec.FoundationDB != nil {
		if n.Memory.Value() < 64<<20 {
			return nil, fmt.Errorf("cacheNodes.memory: at least 64Mi")
		}
		for i := range p.nodes() {
			pod := fmt.Sprintf("%s-%d", p.nodeName(), i)
			if data[pod+".toml"], err = funcache.Node(p.c, pod+"."+p.nodeName()+"."+p.c.Namespace+".svc", p.leaveTime()); err != nil {
				return nil, err
			}
		}
		// Of all nodes: another number of them is no reason to restart any.
		common, err := funcache.Node(p.c, "", p.leaveTime())
		if err != nil {
			return nil, err
		}
		h := sha256.Sum256([]byte(common))
		out.nodeHash = hex.EncodeToString(h[:])[:16]
	}
	if err := p.apply(ctx, &corev1.Secret{ObjectMeta: p.meta(p.c.Name+"-files", ""), Data: files}, p.c); err != nil {
		return nil, err
	}
	return out, p.apply(ctx, &corev1.ConfigMap{ObjectMeta: p.meta(p.c.Name+"-config", ""), Data: data}, p.c)
}

// whole undoes that JSON has only one kind of number: FunCache wants 5, and not 5.0.
func whole(v any) any {
	switch x := v.(type) {
	case float64:
		if x == float64(int64(x)) {
			return int64(x)
		}
	case map[string]any:
		for k, y := range x {
			x[k] = whole(y)
		}
	case []any:
		for i, y := range x {
			x[i] = whole(y)
		}
	}
	return v
}

// render makes the section of a group, and the files that it names.
func (p *pass) render(ctx context.Context, g *group) (funcache.Table, map[string][]byte, error) {
	s, files := &g.g.Spec, map[string][]byte{}
	hosts := s.Backend.Hosts
	if f := s.Backend.HostsFrom; f != nil {
		text, err := p.published(ctx, f)
		if err != nil {
			return nil, nil, err
		}
		hosts = strings.Split(text, ",")
	}
	hosts, err := funcache.Hosts(s.Protocol, hosts)
	if err != nil {
		return nil, nil, fmt.Errorf("backend: %w", err)
	}
	if len(hosts) > 1 && s.Monitor == nil && s.Protocol != v1.MongoDB {
		return nil, nil, fmt.Errorf("several hosts need monitor, to find out which one is the primary")
	}
	account := func(ref *v1.CredentialsRef, user, password string) error {
		for name, key := range map[string]string{user: ref.UsernameKey, password: ref.PasswordKey} {
			b, err := p.secretKey(ctx, ref.Name, key)
			if err != nil {
				return err
			}
			files[funcache.FileKey(g.g.Name, name)] = b
		}
		return nil
	}
	if s.Monitor != nil {
		if err := account(&s.Monitor.CredentialsSecretRef, funcache.MonitorUser, funcache.MonitorPassword); err != nil {
			return nil, nil, err
		}
	}
	if i := s.Invalidation; i != nil && i.Enabled && i.CredentialsSecretRef != nil {
		if err := account(i.CredentialsSecretRef, funcache.LogUser, funcache.LogPassword); err != nil {
			return nil, nil, err
		}
	}
	if ca := s.Backend.TLS.CASecretRef; ca != nil {
		b, err := p.secretKey(ctx, ca.Name, ca.Key)
		if err != nil {
			return nil, nil, err
		}
		files[funcache.FileKey(g.g.Name, funcache.CA)] = b
	}
	t, err := funcache.Group(g.g, hosts, g.g.Status.ProxyPort, g.g.Status.ProxyReadsPort, p.c.Spec.FoundationDB == nil)
	return t, files, err
}

func (p *pass) secretKey(ctx context.Context, name, key string) ([]byte, error) {
	s := &corev1.Secret{}
	if err := p.Live.Get(ctx, p.key(name), s); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("there is no Secret %s", name)
		}
		return nil, err
	}
	b := s.Data[key]
	if len(b) == 0 {
		return nil, fmt.Errorf("Secret %s has no key %s", name, key)
	}
	return b, nil
}

// published reads an address that something else keeps up to date.
func (p *pass) published(ctx context.Context, f *v1.HostsSource) (string, error) {
	get := func(key string) (string, error) {
		if s := f.SecretKeyRef; s != nil {
			b, err := p.secretKey(ctx, s.Name, key)
			return strings.TrimSpace(string(b)), err
		}
		c := &corev1.ConfigMap{}
		if err := p.Live.Get(ctx, p.key(f.ConfigMapKeyRef.Name), c); err != nil {
			if apierrors.IsNotFound(err) {
				return "", fmt.Errorf("there is no ConfigMap %s", f.ConfigMapKeyRef.Name)
			}
			return "", err
		}
		if c.Data[key] == "" {
			return "", fmt.Errorf("ConfigMap %s has no key %s", c.Name, key)
		}
		return strings.TrimSpace(c.Data[key]), nil
	}
	key := ""
	if f.SecretKeyRef != nil {
		key = f.SecretKeyRef.Key
	} else {
		key = f.ConfigMapKeyRef.Key
	}
	hosts, err := get(key)
	if err != nil || f.PortKey == "" {
		return hosts, err
	}
	port, err := get(f.PortKey)
	if err != nil {
		return "", err
	}
	var out []string
	for _, h := range strings.Split(hosts, ",") {
		out = append(out, strings.TrimSpace(h)+":"+port)
	}
	return strings.Join(out, ","), nil
}

// services gives each group its own.
func (p *pass) services(ctx context.Context) error {
	for _, g := range p.groups {
		if !g.in {
			continue
		}
		name := g.g.Name + "-" + p.c.Name
		e, s := &g.g.Spec.Expose, &g.g.Status
		port := e.Port
		if port == 0 {
			port = g.g.Spec.Protocol.DefaultPort()
		}
		make := func(name string, target int32) *corev1.Service {
			o := &corev1.Service{ObjectMeta: p.meta(name, "proxy")}
			o.Annotations = e.Annotations
			for k, v := range e.Labels {
				if _, ok := o.Labels[k]; !ok {
					o.Labels[k] = v
				}
			}
			o.Labels["funcache.fundataworks.com/server-group"] = g.g.Name
			o.Spec = corev1.ServiceSpec{Type: e.Type, Selector: p.selector("proxy").MatchLabels, LoadBalancerSourceRanges: e.LoadBalancerSourceRanges,
				Ports: []corev1.ServicePort{{Name: string(g.g.Spec.Protocol), Port: port, TargetPort: intstr(int(target)), Protocol: corev1.ProtocolTCP}}}
			return o
		}
		if err := p.apply(ctx, make(name, s.ProxyPort), g.g); err != nil {
			g.say(v1.ConditionAccepted, false, "ServiceConflict", "%s", err)
			continue
		}
		s.Host, s.Port = name+"."+p.c.Namespace+".svc", port
		reads := make(name+"-reads", s.ProxyReadsPort)
		if !g.reads() {
			s.ReadsHost = ""
			if err := p.remove(ctx, reads); err != nil {
				return err
			}
			continue
		}
		if err := p.apply(ctx, reads, g.g); err != nil {
			g.say(v1.ConditionAccepted, false, "ServiceConflict", "%s", err)
			continue
		}
		s.ReadsHost = name + "-reads." + p.c.Namespace + ".svc"
	}
	return nil
}

// judge tells each group what the proxies say about it.
func (p *pass) judge(all map[string][]funcache.Status, serving bool) {
	for _, g := range p.groups {
		if c := meta.FindStatusCondition(g.now, v1.ConditionAccepted); c == nil || c.Status == metav1.ConditionFalse && !g.in {
			g.finish(v1.StateError)
			continue
		}
		if !serving {
			g.say("Served", false, "WaitingForProxies", "no proxy has the group yet")
			g.finish(v1.StateInitializing)
			g.now = slices.DeleteFunc(g.now, func(c metav1.Condition) bool { return c.Type == "Served" })
			continue
		}
		asked, seen, problem, changes := 0, false, "", ""
		for pod, groups := range all {
			for _, s := range groups {
				if s.ServerGroup != g.g.Name {
					continue
				}
				asked++
				if s.Backend.Problem != nil && *s.Backend.Problem != "" {
					problem = pod + ": " + *s.Backend.Problem
				}
				if s.Backend.Address != nil {
					g.g.Status.Primary = *s.Backend.Address
				}
				for _, x := range s.Servers {
					seen = seen || x.Monitored
					if x.Error != nil && len(s.Servers) == 1 && x.Monitored {
						problem = fmt.Sprintf("%s: %s: %s", pod, x.Address, *x.Error)
					}
				}
				if s.Invalidation.Enabled && !s.Invalidation.Working {
					changes = or(changes, notYet)
					if s.Invalidation.Problem != nil {
						changes = pod + ": " + *s.Invalidation.Problem
					}
				}
			}
		}
		switch {
		case asked == 0:
			g.unknown(v1.ConditionBackendReachable, "ProxyDoesNotAnswer", "no proxy could be asked")
		case problem != "":
			g.say(v1.ConditionBackendReachable, false, "BackendProblem", "%s", problem)
		case !seen:
			g.unknown(v1.ConditionBackendReachable, "NotMonitored", "without monitor, FunCache finds out when an application connects")
		default:
			g.say(v1.ConditionBackendReachable, true, "Reachable", "the proxies have a primary server")
		}
		if i := g.g.Spec.Invalidation; i != nil && i.Enabled && asked > 0 {
			if changes == notYet {
				g.say(v1.ConditionChangesFollowed, false, "Starting", "%s", changes)
				g.finish(v1.StateInitializing)
				continue
			} else if changes != "" {
				g.say(v1.ConditionChangesFollowed, false, "ChangesNotFollowed", "%s", changes)
			} else {
				g.say(v1.ConditionChangesFollowed, true, "Followed", "results end when their data changes")
			}
		}
		g.finish(v1.StateError)
	}
}

const notYet = "not followed yet"

const soon, usual = 5 * time.Second, 30 * time.Second
