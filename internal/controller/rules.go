// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

// On resources whose rules are in FunCache.
const rulesFinalizer = "funcache.fundataworks.com/rules"

// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacherules,verbs=get;list;watch;patch;update
// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacherules/status,verbs=get;patch;update
// +kubebuilder:rbac:groups=funcache.fundataworks.com,resources=funcacherules/finalizers,verbs=update

// RulesReconciler gives FunCache the rules of each resource, again and again: what is right already changes nothing.
type RulesReconciler struct{ *Reconciler }

func (r *RulesReconciler) SetupWithManager(m ctrl.Manager) error {
	// Of a group, or all in the namespace.
	rules := func(ctx context.Context, ns, group string) []reconcile.Request {
		var l v1.FunCacheRulesList
		if r.List(ctx, &l, client.InNamespace(ns)) != nil {
			return nil
		}
		var out []reconcile.Request
		for _, x := range l.Items {
			if group == "" || x.Spec.ServerGroupRef.Name == group {
				out = append(out, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: x.Name}})
			}
		}
		return out
	}
	changed := builder.WithPredicates(predicate.GenerationChangedPredicate{})
	return ctrl.NewControllerManagedBy(m).For(&v1.FunCacheRules{}, changed).
		Watches(&v1.FunCacheServerGroup{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []reconcile.Request {
			return rules(ctx, o.GetNamespace(), o.GetName())
		})).
		// A proxy that has just become ready may not have them yet.
		Watches(&appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []reconcile.Request {
			if o.GetLabels()["app.kubernetes.io/managed-by"] != manager {
				return nil
			}
			return rules(ctx, o.GetNamespace(), "")
		})).Complete(r)
}

// verdict on the rules.
type verdict struct {
	state        v1.State
	reason, text string
	again        time.Duration
	// Nothing of them is in FunCache, or what is there goes with something else.
	nothing bool
	ids     []string
}

func (r *RulesReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	x := &v1.FunCacheRules{}
	if err := r.Live.Get(ctx, req.NamespacedName, x); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	going := !x.DeletionTimestamp.IsZero()
	v, err := r.sync(ctx, x, going)
	if err != nil {
		v = &verdict{state: v1.StateError, reason: "SyncFailed", text: err.Error(), again: soon}
	}
	if going && v.nothing {
		return ctrl.Result{}, r.finalizer(ctx, x, rulesFinalizer, false)
	}
	old := x.DeepCopy()
	s := &x.Status
	s.ObservedGeneration, s.State, s.Message = x.Generation, v.state, ""
	if v.ids != nil {
		s.QueryIDs = v.ids
	}
	c := metav1.Condition{Type: v1.ConditionReady, Status: metav1.ConditionTrue, Reason: v.reason, Message: short(v.text)}
	if v.state != v1.StateReady {
		c.Status, s.Message = metav1.ConditionFalse, short(v.text)
	}
	s.Conditions = merge(s.Conditions, []metav1.Condition{c}, x.Generation)
	return ctrl.Result{RequeueAfter: v.again}, client.IgnoreNotFound(r.Status().Patch(ctx, x, client.MergeFrom(old)))
}

func (r *RulesReconciler) sync(ctx context.Context, x *v1.FunCacheRules, going bool) (*verdict, error) {
	ns, name := x.Namespace, x.Spec.ServerGroupRef.Name
	g := &v1.FunCacheServerGroup{}
	err := r.Live.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, g)
	if apierrors.IsNotFound(err) || err == nil && !g.DeletionTimestamp.IsZero() {
		return &verdict{v1.StateInitializing, "ServerGroupNotFound", "there is no FunCacheServerGroup " + name + " in this namespace", usual, true, nil}, nil
	}
	if err != nil {
		return nil, err
	}
	p := &pass{Reconciler: r.Reconciler, c: &v1.FunCacheCluster{}}
	err = r.Live.Get(ctx, types.NamespacedName{Namespace: ns, Name: g.Spec.ClusterRef.Name}, p.c)
	if apierrors.IsNotFound(err) || err == nil && !p.c.DeletionTimestamp.IsZero() {
		return &verdict{v1.StateInitializing, "ClusterNotFound", "there is no FunCacheCluster " + g.Spec.ClusterRef.Name + " in this namespace", usual, true, nil}, nil
	}
	if err != nil {
		return nil, err
	}
	admin := &corev1.Secret{}
	if err := r.Live.Get(ctx, p.key(p.c.Name+"-admin"), admin); client.IgnoreNotFound(err) != nil {
		return nil, err
	}
	if err := p.ask(ctx, admin); err != nil {
		return nil, err
	}
	var to []*answer
	for _, a := range p.proxyStates() {
		for _, s := range a.state.ServerGroups {
			if s.Name == name {
				to = append(to, a)
			}
		}
	}
	alone := p.c.Spec.FoundationDB == nil
	if len(to) == 0 {
		return &verdict{v1.StateInitializing, "WaitingForProxies", "no proxy has the group yet", soon, alone, nil}, nil
	}
	rules := funcache.Table{}
	if !going {
		if err := r.finalizer(ctx, x, rulesFinalizer, true); err != nil {
			return nil, err
		}
		rules = funcache.Rules(&x.Spec)
	}
	// With FoundationDB, one proxy is enough for all. Without, each has its own.
	var failed error
	var ids []string
	for _, a := range to {
		var err error
		ids, err = r.states.SetRules(ctx, p.admin, a.pod.Status.PodIP, name, funcache.Owner(x), rules, x.Spec.TakeOver)
		var conflict *funcache.Conflict
		var refused funcache.Refused
		switch {
		case errors.As(err, &conflict):
			return &verdict{v1.StateError, "Conflict", "set by somebody else: " + strings.Join(conflict.Rules, ", ") +
				". Nothing was changed. takeOver: true takes those that were set live", usual, false, nil}, nil
		case errors.As(err, &refused):
			return &verdict{v1.StateError, "Invalid", refused.Error(), usual, false, nil}, nil
		case err != nil:
			failed = fmt.Errorf("%s: %w", a.pod.Name, err)
			continue
		}
		if !alone {
			failed = nil
			break
		}
	}
	if failed != nil {
		return nil, failed
	}
	s := &x.Spec
	n := len(s.Tables) + len(s.Users) + len(s.Queries) + len(s.UserLimits)
	if s.Limits != nil {
		n++
	}
	return &verdict{v1.StateReady, "Synced", fmt.Sprintf("%d rules are in use", n), usual, true, ids}, nil
}
