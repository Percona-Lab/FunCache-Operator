// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

// answer of a proxy or cache node. Without a state, it did not answer.
type answer struct {
	pod   *corev1.Pod
	proxy bool
	state *funcache.State
}

// ask all pods that are ready for their state.
func (p *pass) ask(ctx context.Context, admin *corev1.Secret) error {
	c := p.c
	var crt, ca []byte
	if c.Spec.Admin.TLS {
		s := &corev1.Secret{}
		if err := p.Live.Get(ctx, p.key(p.tlsSecret()), s); client.IgnoreNotFound(err) != nil {
			return err
		}
		if crt, ca = s.Data["tls.crt"], s.Data["ca.crt"]; crt == nil {
			crt = []byte{}
		}
	}
	p.admin = funcache.NewAdmin(firstLine(admin.Data["read-token"]), firstLine(admin.Data["token"]), crt, ca)
	var pods corev1.PodList
	if err := p.Live.List(ctx, &pods, client.InNamespace(c.Namespace), client.MatchingLabels{"app.kubernetes.io/name": "funcache", "app.kubernetes.io/instance": c.Name}); err != nil {
		return err
	}
	p.pods = pods.Items
	for i := range p.pods {
		x := &p.pods[i]
		kind := x.Labels["app.kubernetes.io/component"]
		if (kind == "proxy" || kind == "cache-node") && podReady(x) && x.DeletionTimestamp.IsZero() {
			p.answers = append(p.answers, &answer{pod: x, proxy: kind == "proxy"})
		}
	}
	var wait sync.WaitGroup
	at := make(chan struct{}, 20)
	for _, a := range p.answers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			at <- struct{}{}
			defer func() { <-at }()
			get := p.states.Proxy
			if !a.proxy {
				get = p.states.Node
			}
			a.state, _ = get(ctx, p.admin, a.pod.Status.PodIP)
		}()
	}
	wait.Wait()
	return nil
}

// proxyStates are those of the proxies that have answered.
func (p *pass) proxyStates() []*answer {
	var out []*answer
	for _, a := range p.answers {
		if a.proxy && a.state != nil {
			out = append(out, a)
		}
	}
	return out
}

// Asker reaches the pods; another one in tests.
type Asker struct {
	Proxy, Node func(ctx context.Context, a *funcache.Admin, ip string) (*funcache.State, error)
	SetRules    func(ctx context.Context, a *funcache.Admin, ip, group, owner string, rules funcache.Table, takeOver bool) ([]string, error)
}

// Pods asks over the network.
var Pods = Asker{
	Proxy: func(ctx context.Context, a *funcache.Admin, ip string) (*funcache.State, error) {
		return a.Proxy(ctx, ip)
	},
	Node: func(ctx context.Context, _ *funcache.Admin, ip string) (*funcache.State, error) {
		return funcache.NodeState(ctx, ip)
	},
	SetRules: func(ctx context.Context, a *funcache.Admin, ip, group, owner string, rules funcache.Table, takeOver bool) ([]string, error) {
		return a.SetRules(ctx, ip, group, owner, rules, takeOver)
	},
}

// tlsSecret has the certificate of the proxies.
func (p *pass) tlsSecret() string {
	switch t := &p.c.Spec.TLS; {
	case t.Mode == v1.TLSSecret:
		return t.SecretName
	case t.IssuerRef != nil:
		return p.c.Name + "-cert"
	}
	return p.c.Name + "-tls"
}
