// SPDX-License-Identifier: Apache-2.0

// Package controller turns FunCacheClusters and FunCacheServerGroups into objects of Kubernetes.
package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/version"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

// Version of the operator, set when it is built.
var Version = "0.1.0"

const manager = "funcache-operator"

// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacheclusters;funcacheservergroups,verbs=get;list;watch;patch;update
// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacheclusters/status;funcacheservergroups/status,verbs=get;patch;update
// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacheclusters/finalizers;funcacheservergroups/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments;statefulsets,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;create;delete
// +kubebuilder:rbac:groups="",resources=services;configmaps;secrets;serviceaccounts,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;patch;update
// +kubebuilder:rbac:groups="",resources=nodes;persistentvolumeclaims,verbs=get
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups=apps.foundationdb.org,resources=foundationdbclusters,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups=cert-manager.io,resources=certificates,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups=monitoring.coreos.com,resources=podmonitors,verbs=get;create;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;create;update;patch

// Reconciler looks after clusters together with their server groups: both end in the same configuration.
type Reconciler struct {
	client.Client
	// Reads without a cache.
	Live   client.Reader
	Scheme *runtime.Scheme
	Events events.EventRecorder
	// Where the FoundationDB operator runs, for network policies. Empty: in any namespace.
	FDBOperatorNamespace string
	// Where this operator runs.
	Namespace string
	states    Asker
}

// New makes one that reaches the pods over the network.
func New(r Reconciler) *Reconciler {
	r.states = Pods
	return &r
}

func (r *Reconciler) SetupWithManager(m ctrl.Manager) error {
	toCluster := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		g := o.(*v1.FunCacheServerGroup)
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: g.Namespace, Name: g.Spec.ClusterRef.Name}}}
	})
	changed := builder.WithPredicates(predicate.GenerationChangedPredicate{})
	return ctrl.NewControllerManagedBy(m).For(&v1.FunCacheCluster{}, changed).
		Watches(&v1.FunCacheServerGroup{}, toCluster, changed).
		Owns(&appsv1.Deployment{}).Owns(&appsv1.StatefulSet{}).Complete(r)
}

// pass is one look at a cluster.
type pass struct {
	*Reconciler
	c      *v1.FunCacheCluster
	groups []*group
	// Groups that are being deleted, and those of them that can go now.
	leaving, gone []*group
	admin         *funcache.Admin
	pods          []corev1.Pod
	answers       []*answer
	// Why FunCache does not want what the spec of the cluster says.
	refused string
	// For conditions of the cluster.
	now []metav1.Condition
}

func (p *pass) say(kind string, ok bool, reason, format string, a ...any) {
	s := metav1.ConditionFalse
	if ok {
		s = metav1.ConditionTrue
	}
	p.now = append(p.now, metav1.Condition{Type: kind, Status: s, Reason: reason, Message: fmt.Sprintf(format, a...)})
}

func (p *pass) said(kind string) *metav1.Condition { return meta.FindStatusCondition(p.now, kind) }

func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// Read live: what is given out below, such as ports, must not be given out twice.
	var list v1.FunCacheServerGroupList
	if err := r.Live.List(ctx, &list, client.InNamespace(req.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	p := &pass{Reconciler: r, c: &v1.FunCacheCluster{}}
	for i := range list.Items {
		g := &list.Items[i]
		if g.Spec.ClusterRef.Name != req.Name {
			continue
		}
		to := &p.groups
		if !g.DeletionTimestamp.IsZero() {
			to = &p.leaving
		}
		*to = append(*to, &group{g: g, old: g.DeepCopy()})
	}
	err := r.Live.Get(ctx, req.NamespacedName, p.c)
	if apierrors.IsNotFound(err) || err == nil && !p.c.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, p.orphans(ctx)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	old := p.c.DeepCopy()
	again, err := p.run(ctx)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	if err != nil {
		p.now = append(p.now, metav1.Condition{Type: v1.ConditionReady, Status: metav1.ConditionFalse, Reason: "ReconcileFailed", Message: short(err.Error())})
		p.c.Status.State, p.c.Status.Message = v1.StateError, short(err.Error())
	}
	return ctrl.Result{RequeueAfter: again}, join(err, p.publish(ctx, old))
}

// Groups without a cluster wait for it. Those that are being deleted leave their data: it belongs to the cluster.
func (p *pass) orphans(ctx context.Context) error {
	for _, g := range p.leaving {
		if err := p.finalizer(ctx, g.g, dataFinalizer, false); err != nil {
			return err
		}
	}
	for _, g := range p.groups {
		g.say(v1.ConditionAccepted, false, "ClusterNotFound", "there is no FunCacheCluster %s in this namespace", g.g.Spec.ClusterRef.Name)
		g.finish(v1.StateInitializing)
		if err := p.publishGroup(ctx, g); err != nil {
			return err
		}
	}
	return nil
}

func (p *pass) run(ctx context.Context) (time.Duration, error) {
	c := p.c
	if c.Spec.CRVersion == "" {
		b := client.MergeFrom(c.DeepCopy())
		c.Spec.CRVersion = Version
		if err := p.Patch(ctx, c, b); err != nil {
			return 0, err
		}
	}
	if newer(c.Spec.CRVersion, Version) {
		p.stop(v1.StateError, "OperatorTooOld", "crVersion is %s, and the operator %s: update the operator first", c.Spec.CRVersion, Version)
		return time.Minute, nil
	}
	admin, err := p.adminSecret(ctx)
	if err != nil {
		return 0, err
	}
	if err := p.ask(ctx, admin); err != nil {
		return 0, err
	}
	if err := p.keepData(ctx); err != nil {
		return 0, err
	}
	cfg, err := p.configure(ctx)
	if err != nil {
		p.stop(v1.StateError, "ConfigurationInvalid", "%s", err)
		return time.Minute, nil
	}
	if err := p.services(ctx); err != nil {
		return 0, err
	}
	if err := p.policies(ctx); err != nil {
		return 0, err
	}
	if err := p.podMonitor(ctx); err != nil {
		return 0, err
	}
	if err := p.foundationDB(ctx); err != nil {
		return 0, err
	}
	if err := p.workloads(ctx, cfg); err != nil {
		return 0, err
	}
	if err := p.hurry(ctx); err != nil {
		return 0, err
	}
	if err := p.purge(ctx); err != nil {
		return 0, err
	}
	again, err := p.observe(ctx, cfg)
	if len(p.leaving) > len(p.gone) {
		again = soon
	}
	return again, err
}

// stop ends this pass: what runs goes on as it is.
func (p *pass) stop(s v1.State, reason, format string, a ...any) {
	p.say(v1.ConditionReady, false, reason, format, a...)
	p.c.Status.State, p.c.Status.Message = s, p.said(v1.ConditionReady).Message
}

// publish writes the status, if it is different.
func (p *pass) publish(ctx context.Context, old *v1.FunCacheCluster) error {
	var errs []error
	for _, g := range append(p.groups, p.leaving...) {
		if !slices.Contains(p.gone, g) {
			errs = append(errs, p.publishGroup(ctx, g))
		}
	}
	s := &p.c.Status
	s.ObservedGeneration = p.c.Generation
	s.ServerGroups = int32(len(p.groups))
	s.Conditions = merge(s.Conditions, p.now, p.c.Generation, v1.ConditionAvailable, v1.ConditionProgressing)
	if old.Status.State != s.State && old.Status.State != "" {
		kind := corev1.EventTypeNormal
		if s.State == v1.StateError {
			kind = corev1.EventTypeWarning
		}
		p.Events.Eventf(p.c, nil, kind, "StateChanged", "Reconcile", "%s, was %s. %s", s.State, old.Status.State, s.Message)
	}
	// The status as it was read, with the changes of this pass: ports were written before.
	o := old.DeepCopy()
	o.ResourceVersion, o.Spec = p.c.ResourceVersion, p.c.Spec
	return join(append(errs, client.IgnoreNotFound(p.Status().Patch(ctx, p.c, client.MergeFrom(o))))...)
}

// merge keeps the time of the last change, drops what nobody says any more, and keeps those of `keep` that were not said now.
func merge(old, now []metav1.Condition, generation int64, keep ...string) []metav1.Condition {
	var out []metav1.Condition
	for _, c := range old {
		said := meta.FindStatusCondition(now, c.Type) != nil
		for _, k := range keep {
			said = said || k == c.Type
		}
		if said {
			out = append(out, c)
		}
	}
	for _, c := range now {
		c.ObservedGeneration = generation
		c.Message = short(c.Message)
		meta.SetStatusCondition(&out, c)
	}
	return out
}

// adminSecret makes the tokens once. They can be changed there.
func (p *pass) adminSecret(ctx context.Context) (*corev1.Secret, error) {
	s := &corev1.Secret{}
	name := p.c.Name + "-admin"
	err := p.Live.Get(ctx, p.key(name), s)
	if !apierrors.IsNotFound(err) {
		if err == nil {
			err = p.mine(s)
		}
		return s, err
	}
	token := func() []byte {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		return []byte(hex.EncodeToString(b))
	}
	s = &corev1.Secret{ObjectMeta: p.meta(name, ""), Data: map[string][]byte{"token": token(), "read-token": token()}}
	if err := ctrl.SetControllerReference(p.c, s, p.Scheme); err != nil {
		return nil, err
	}
	return s, p.Create(ctx, s)
}

func (p *pass) key(name string) types.NamespacedName {
	return types.NamespacedName{Namespace: p.c.Namespace, Name: name}
}

// labels of everything that belongs to the cluster. Those of selectors are the first three and never change.
func (p *pass) labels(component string) map[string]string {
	l := map[string]string{"app.kubernetes.io/name": "funcache", "app.kubernetes.io/instance": p.c.Name, "app.kubernetes.io/managed-by": manager}
	if component != "" {
		l["app.kubernetes.io/component"] = component
	}
	return l
}

func (p *pass) selector(component string) *metav1.LabelSelector {
	l := p.labels(component)
	delete(l, "app.kubernetes.io/managed-by")
	return &metav1.LabelSelector{MatchLabels: l}
}

func (p *pass) meta(name, component string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: p.c.Namespace, Name: name, Labels: p.labels(component)}
}

// mine refuses to change what somebody else made under the same name.
func (p *pass) mine(o client.Object) error {
	l, who := o.GetLabels(), metav1.GetControllerOf(o)
	if who != nil && who.UID == p.c.UID || l["app.kubernetes.io/managed-by"] == manager && l["app.kubernetes.io/instance"] == p.c.Name &&
		(who == nil || who.Kind == "FunCacheServerGroup") {
		return nil
	}
	return fmt.Errorf("%T %s exists already and does not belong to this cluster", o, o.GetName())
}

// apply makes an object as described, with server-side apply: fields that others set stay as they are. `owner` is deleted
// together with it; nil: it stays.
func (p *pass) apply(ctx context.Context, o, owner client.Object) error {
	if owner != nil {
		if err := ctrl.SetControllerReference(owner, o, p.Scheme); err != nil {
			return err
		}
	}
	u, ok := o.(*unstructured.Unstructured)
	if !ok {
		gvk, err := apiutil.GVKForObject(o, p.Scheme)
		if err != nil {
			return err
		}
		m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
		if err != nil {
			return err
		}
		u = &unstructured.Unstructured{Object: m}
		u.SetGroupVersionKind(gvk)
		delete(m, "status")
	}
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	there := &unstructured.Unstructured{}
	there.SetGroupVersionKind(u.GroupVersionKind())
	if err := p.Live.Get(ctx, client.ObjectKeyFromObject(u), there); err == nil {
		if err := p.mine(there); err != nil {
			return err
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return p.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.ForceOwnership, client.FieldOwner(manager))
}

// remove deletes what is not wanted any more, if it is ours.
func (p *pass) remove(ctx context.Context, o client.Object) error {
	err := p.Live.Get(ctx, client.ObjectKeyFromObject(o), o)
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.mine(o) != nil {
		return nil
	}
	return client.IgnoreNotFound(p.Delete(ctx, o))
}

// policies are disruption budgets and network policies.
func (p *pass) policies(ctx context.Context) error {
	var errs []error
	one := intstr(1)
	always := policyv1.AlwaysAllow
	budget := func(name, component string, pods int32) {
		b := &policyv1.PodDisruptionBudget{ObjectMeta: p.meta(name, component)}
		if pods < 2 {
			errs = append(errs, p.remove(ctx, b))
			return
		}
		b.Spec = policyv1.PodDisruptionBudgetSpec{MaxUnavailable: &one, Selector: p.selector(component), UnhealthyPodEvictionPolicy: &always}
		errs = append(errs, p.apply(ctx, b, p.c))
	}
	budget(p.proxyName(), "proxy", *p.c.Spec.Proxy.Size)
	budget(p.nodeName(), "cache-node", p.nodes())

	on := p.c.Spec.NetworkPolicy.Enabled == nil || *p.c.Spec.NetworkPolicy.Enabled
	net := func(name, component string, wanted bool, pods *metav1.LabelSelector, in []networkingv1.NetworkPolicyIngressRule) {
		n := &networkingv1.NetworkPolicy{ObjectMeta: p.meta(name, component)}
		if !on || !wanted {
			errs = append(errs, p.remove(ctx, n))
			return
		}
		n.Spec = networkingv1.NetworkPolicySpec{PodSelector: *pods, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: in}
		errs = append(errs, p.apply(ctx, n, p.c))
	}
	ours := networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "funcache", "app.kubernetes.io/instance": p.c.Name}}}
	health := networkingv1.NetworkPolicyIngressRule{Ports: ports(funcache.HealthPort)}
	net(p.nodeName(), "cache-node", p.c.Spec.CacheNodes != nil, p.selector("cache-node"), []networkingv1.NetworkPolicyIngressRule{
		health, {Ports: ports(funcache.NodePort), From: []networkingv1.NetworkPolicyPeer{ours}}})
	if f := p.c.Spec.FoundationDB; f != nil && f.Managed != nil {
		fdb := &metav1.LabelSelector{MatchLabels: map[string]string{fdbClusterLabel: p.fdbName()}}
		op := networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": "fdb-kubernetes-operator-controller-manager"}}}
		if p.FDBOperatorNamespace != "" {
			op.NamespaceSelector.MatchLabels = map[string]string{"kubernetes.io/metadata.name": p.FDBOperatorNamespace}
		}
		net(p.fdbName(), "foundationdb", true, fdb, []networkingv1.NetworkPolicyIngressRule{
			{From: []networkingv1.NetworkPolicyPeer{ours, op, {PodSelector: fdb}}}})
	} else {
		net(p.fdbName(), "foundationdb", false, nil, nil)
	}
	return join(errs...)
}

func (p *pass) podMonitor(ctx context.Context) error {
	m := &unstructured.Unstructured{}
	m.SetAPIVersion("monitoring.coreos.com/v1")
	m.SetKind("PodMonitor")
	m.SetNamespace(p.c.Namespace)
	m.SetName(p.c.Name)
	if p.c.Spec.Monitoring.PodMonitor == "Off" {
		return p.remove(ctx, m)
	}
	l := p.labels("")
	for k, v := range p.c.Spec.Monitoring.PodMonitorLabels {
		if _, ok := l[k]; !ok {
			l[k] = v
		}
	}
	m.SetLabels(l)
	proxies := map[string]any{"port": "admin", "path": "/metrics", "authorization": map[string]any{
		"credentials": map[string]any{"name": p.c.Name + "-admin", "key": "read-token"}}}
	if p.c.Spec.Admin.TLS {
		// Pods are asked by their address, which is in no certificate.
		t := map[string]any{"insecureSkipVerify": true}
		if n := p.names(); p.c.Spec.TLS.Mode == v1.TLSAuto && p.c.Spec.TLS.IssuerRef == nil && len(n) > 0 {
			t = map[string]any{"serverName": n[0], "ca": map[string]any{"secret": map[string]any{"name": p.tlsSecret(), "key": "ca.crt"}}}
		}
		proxies["scheme"], proxies["tlsConfig"] = "https", t
	}
	m.Object["spec"] = map[string]any{
		"selector": map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "funcache", "app.kubernetes.io/instance": p.c.Name}},
		"podMetricsEndpoints": []any{
			// Texts of queries and names of users are there, so with the token.
			proxies,
			map[string]any{"port": "node-metrics", "path": "/metrics"},
		},
	}
	err := p.apply(ctx, m, p.c)
	if meta.IsNoMatchError(err) {
		return nil
	}
	return err
}

func newer(a, b string) bool {
	x, err1 := version.ParseGeneric(a)
	y, err2 := version.ParseGeneric(b)
	return err1 == nil && err2 == nil && y.LessThan(x)
}

func short(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 800 {
		return string(r[:800]) + " …"
	}
	return s
}
