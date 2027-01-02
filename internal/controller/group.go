// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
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
	// The proxies have had these settings before.
	applied bool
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
		keep = []string{v1.ConditionReady, v1.ConditionAccepted, v1.ConditionApplied, v1.ConditionBackendReachable, v1.ConditionChangesFollowed}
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
	// SHA-256 of the file of the proxies.
	proxyHash string
	// Changes when cache nodes have to be replaced.
	nodeHash string
	groups   int
}

const (
	proxyFile = "proxy.toml"
	keptFile  = "groups.json"
)

// kept is what the operator remembers of the configuration. Settings by the name of their group; "" has what is common to all.
type kept struct {
	// What is in the file now, and what the proxies have used.
	Now     map[string]funcache.Table `json:"now"`
	Applied map[string]funcache.Table `json:"applied"`
	// What FunCache did not take.
	Refused map[string]refused `json:"refused,omitempty"`
}
type refused struct {
	Hash string `json:"hash"`
	Why  string `json:"why"`
}

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func tableHash(t funcache.Table) string {
	if t == nil {
		return ""
	}
	b, _ := json.Marshal(t)
	return hashOf(b)
}

// learn from the proxies what became of the file with this hash. What is wrong has to go: until 27.1.2, no other group could change
// any more, and later versions start without that group, although it has settings from before.
func (k *kept) learn(hash string, proxies []*answer) {
	why, applied, wrong := "", false, map[string]string{}
	for _, a := range proxies {
		c := &a.state.Config
		switch {
		case c.Applied == "sha256:"+hash:
			applied = true
		case c.Seen == "sha256:"+hash && c.Error != nil:
			why = *c.Error
		default:
			continue
		}
		for _, e := range c.Errors {
			if e.ServerGroup != nil {
				wrong[*e.ServerGroup] = e.Message
			} else {
				wrong[""] = e.Message
			}
		}
	}
	changed := func(n string) bool { return tableHash(k.Now[n]) != tableHash(k.Applied[n]) }
	if applied {
		used := maps.Clone(k.Now)
		for n, why := range wrong {
			if n == "" || k.Now[n] == nil {
				continue
			}
			if changed(n) {
				k.Refused[n] = refused{tableHash(k.Now[n]), why}
			}
			if delete(used, n); k.Applied[n] != nil {
				used[n] = k.Applied[n]
			}
		}
		k.Applied = used
		return
	}
	if why == "" || len(k.Applied) == 0 {
		return
	}
	if len(wrong) == 0 {
		// 27.1.2 does not always say which one it is. Then it is one of those that have changed.
		all := map[string]string{}
		for n := range k.Now {
			if changed(n) {
				all[n] = why
			}
			if n != "" && changed(n) && (strings.Contains(why, "group "+n+":") || strings.Contains(why, "group "+n+".")) {
				wrong[n] = why
			}
		}
		if len(wrong) == 0 {
			wrong = all
		}
	}
	for n, why := range wrong {
		if changed(n) {
			k.Refused[n] = refused{tableHash(k.Now[n]), why}
		}
	}
}

// pick gives the new settings, or those from before if FunCache has refused exactly these.
func (k *kept) pick(name string, t funcache.Table) (funcache.Table, string) {
	r, ok := k.Refused[name]
	if ok && r.Hash == tableHash(t) {
		return k.Applied[name], r.Why
	}
	delete(k.Refused, name)
	return t, ""
}

// same through JSON, so that what was kept from before looks the same as what is new.
func same(t funcache.Table) (funcache.Table, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	var out funcache.Table
	return out, json.Unmarshal(b, &out)
}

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
	k := kept{}
	_ = json.Unmarshal([]byte(oldConfig.Data[keptFile]), &k)
	if k.Refused == nil {
		k.Refused = map[string]refused{}
	}
	if b := oldFiles.Data[proxyFile]; b != nil {
		k.learn(hashOf(b), p.proxyStates())
	}
	common, err := funcache.Proxy(p.c)
	if err != nil {
		return nil, err
	}
	if common, err = same(common); err != nil {
		return nil, err
	}
	common, p.refused = k.pick("", common)
	files, tables, now := map[string][]byte{}, []funcache.Table{}, map[string]funcache.Table{"": common}
	slices.SortFunc(p.groups, func(a, b *group) int { return strings.Compare(a.g.Name, b.g.Name) })
	for _, g := range p.groups {
		name := g.g.Name
		const before = "; the proxies go on with the settings from before"
		t, f, err := p.render(ctx, g)
		if err == nil {
			t, err = same(t)
		}
		old := false
		if err != nil {
			g.say(v1.ConditionAccepted, false, "ConfigurationInvalid", "%s", err)
			t, old = k.Now[name], true
		} else if x, why := k.pick(name, t); why != "" {
			g.say(v1.ConditionAccepted, false, "Refused", "FunCache does not take it: %s", why)
			t, old = x, true
		} else {
			g.say(v1.ConditionAccepted, true, "Accepted", "part of the configuration")
		}
		if t == nil {
			continue
		}
		if old {
			g.now[len(g.now)-1].Message += before
			f = map[string][]byte{}
			for k, v := range oldFiles.Data {
				if strings.HasPrefix(k, name+".") {
					f[k] = v
				}
			}
		}
		g.in, g.applied = true, tableHash(k.Applied[name]) == tableHash(t)
		now[name] = t
		maps.Copy(files, f)
		x, err := same(t)
		if err != nil {
			return nil, err
		}
		tables = append(tables, whole(x).(funcache.Table))
	}
	for n := range k.Refused {
		if n != "" && !slices.ContainsFunc(p.groups, func(g *group) bool { return g.g.Name == n }) {
			delete(k.Refused, n)
		}
	}
	k.Now = now
	x, err := same(common)
	if err != nil {
		return nil, err
	}
	text, err := funcache.Text(whole(x).(funcache.Table), tables)
	if err != nil {
		return nil, err
	}
	out := &config{groups: len(tables), proxyHash: hashOf([]byte(text))}
	// Together with the files that it names, so that they change in the same moment. The copy in the ConfigMap is for people.
	files[proxyFile] = []byte(text)
	data := map[string]string{proxyFile: text}
	if b, err := json.Marshal(k); err == nil {
		data[keptFile] = string(b)
	}
	if n := p.c.Spec.CacheNodes; n != nil && p.c.Spec.FoundationDB != nil {
		if n.Memory.Value() < 64<<20 {
			return nil, fmt.Errorf("cacheNodes.memory: at least 64Mi")
		}
		if data["node.toml"], err = funcache.Node(p.c, p.leaveTime()); err != nil {
			return nil, err
		}
		out.nodeHash = hashOf([]byte(data["node.toml"]))[:16]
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
		// FunCache would refuse it, and what it had before is gone by then.
		if err := authorities(b); err != nil {
			return nil, nil, fmt.Errorf("Secret %s, key %s: %w", ca.Name, ca.Key, err)
		}
		files[funcache.FileKey(g.g.Name, funcache.CA)] = b
	}
	t, err := funcache.Group(g.g, hosts, g.g.Status.ProxyPort, g.g.Status.ProxyReadsPort, p.c.Spec.FoundationDB == nil)
	return t, files, err
}

// authorities: are these certificates, all of them? One that is damaged is enough for a proxy not to start.
func authorities(b []byte) error {
	n := 0
	for rest := b; ; n++ {
		var x *pem.Block
		if x, rest = pem.Decode(rest); x == nil {
			break
		}
		if _, err := x509.ParseCertificate(x.Bytes); x.Type != "CERTIFICATE" || err != nil {
			return fmt.Errorf("something in it is not a certificate")
		}
	}
	if n == 0 || n != bytes.Count(b, []byte("-----BEGIN ")) {
		return fmt.Errorf("no certificate, or a damaged one")
	}
	return nil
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
func (p *pass) judge(cfg *config, serving bool) {
	proxies := p.proxyStates()
	for _, g := range p.groups {
		if c := meta.FindStatusCondition(g.now, v1.ConditionAccepted); c == nil || c.Status == metav1.ConditionFalse && !g.in {
			g.finish(v1.StateError)
			continue
		}
		if !serving {
			g.say(v1.ConditionApplied, false, "WaitingForProxies", "no proxy is ready")
			g.finish(v1.StateInitializing)
			continue
		}
		if len(proxies) == 0 {
			g.unknown(v1.ConditionApplied, "ProxyDoesNotAnswer", "no proxy could be asked")
			g.unknown(v1.ConditionBackendReachable, "ProxyDoesNotAnswer", "no proxy could be asked")
			g.finish(v1.StateError)
			continue
		}
		have, starting := 0, false
		var problems []string
		first := map[string]*funcache.Problem{}
		for _, a := range proxies {
			if g.applied || a.state.Config.Applied == "sha256:"+cfg.proxyHash {
				have++
			}
			for _, s := range a.state.ServerGroups {
				if s.Name != g.g.Name {
					continue
				}
				if s.Primary != nil {
					g.g.Status.Primary = *s.Primary
				}
				starting = starting || s.Changes.Enabled && !s.Changes.Followed
			}
			for i := range a.state.Problems {
				x := &a.state.Problems[i]
				if x.ServerGroup == nil || *x.ServerGroup != g.g.Name {
					continue
				}
				// Proxies mostly see the same: say it once, the worst of each kind.
				if old := first[x.Code]; old == nil || x.Error() && !old.Error() {
					if old == nil {
						problems = append(problems, x.Code)
					}
					first[x.Code] = x
				}
			}
		}
		if have == len(proxies) {
			g.say(v1.ConditionApplied, true, "Applied", "all proxies use these settings")
		} else {
			g.say(v1.ConditionApplied, false, "Applying", "%d of %d proxies use the new settings", have, len(proxies))
		}
		note := ""
		changes := func(c string) bool { return strings.HasPrefix(c, "Changes") }
		backend, followed := (*funcache.Problem)(nil), (*funcache.Problem)(nil)
		for _, code := range problems {
			x := first[code]
			switch {
			case code == "GroupInvalid":
				g.say(v1.ConditionAccepted, false, "Refused", "FunCache does not take it: %s", x.Message)
			case changes(code):
				followed = x
			case x.Error() || code == "MonitorLoginFailed":
				if backend == nil || code == "MonitorLoginFailed" {
					backend = x
				}
			default:
				note = x.Message
			}
		}
		switch {
		case backend != nil:
			g.say(v1.ConditionBackendReachable, false, backend.Code, "%s", backend.Message)
		case g.g.Spec.Monitor == nil && g.g.Spec.Protocol != v1.MongoDB:
			g.unknown(v1.ConditionBackendReachable, "NotMonitored", "without monitor, FunCache finds out when an application connects")
		case note != "":
			g.say(v1.ConditionBackendReachable, true, "Degraded", "%s", note)
		default:
			g.say(v1.ConditionBackendReachable, true, "Reachable", "the proxies have a primary server")
		}
		waiting := v1.StateError
		if i := g.g.Spec.Invalidation; i != nil && i.Enabled {
			switch {
			case followed != nil:
				g.say(v1.ConditionChangesFollowed, false, followed.Code, "%s", followed.Message)
			case starting:
				g.say(v1.ConditionChangesFollowed, false, "Starting", "not followed yet")
				if backend == nil {
					waiting = v1.StateInitializing
				}
			default:
				g.say(v1.ConditionChangesFollowed, true, "Followed", "results end when their data changes")
			}
		}
		if have < len(proxies) && waiting == v1.StateError {
			waiting = v1.StateUpdating
		}
		g.finish(waiting)
		if note != "" && g.g.Status.Message == "" {
			g.g.Status.Message = short(note)
		}
	}
}

const soon, usual = 5 * time.Second, 30 * time.Second
