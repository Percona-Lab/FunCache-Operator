// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

// On groups whose data in FoundationDB goes with them.
const dataFinalizer = "funcache.fundataworks.com/data"

// finalizer puts one on a resource, or takes it off.
func (r *Reconciler) finalizer(ctx context.Context, o client.Object, name string, wanted bool) error {
	if controllerutil.ContainsFinalizer(o, name) == wanted {
		return nil
	}
	old := o.DeepCopyObject().(client.Object)
	if wanted {
		controllerutil.AddFinalizer(o, name)
	} else {
		controllerutil.RemoveFinalizer(o, name)
	}
	// Somebody else may change the list at the same time.
	return client.IgnoreNotFound(r.Patch(ctx, o, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{})))
}

func (p *pass) keepData(ctx context.Context) error {
	for _, g := range p.groups {
		wanted := p.c.Spec.FoundationDB != nil && g.g.Spec.DeletionPolicy != v1.DeletionPolicy("Retain")
		if err := p.finalizer(ctx, g.g, dataFinalizer, wanted); err != nil {
			return err
		}
		g.old = g.g.DeepCopy()
	}
	return nil
}

// purge removes what FoundationDB has of groups that are being deleted, so that the next one with such a name starts empty. It
// is a Job, since there may be no proxy any more: this was the last group, or the cluster is paused.
func (p *pass) purge(ctx context.Context) error {
	var errs []error
	for _, g := range p.leaving {
		name := g.g.Name + "-" + p.c.Name
		for _, n := range []string{name, name + "-reads"} {
			errs = append(errs, p.remove(ctx, &corev1.Service{ObjectMeta: p.meta(n, "proxy")}))
		}
		done, err := p.purged(ctx, g)
		if err == nil && done {
			err = p.finalizer(ctx, g.g, dataFinalizer, false)
			p.gone = append(p.gone, g)
		}
		errs = append(errs, err)
	}
	return join(errs...)
}

func (p *pass) purged(ctx context.Context, g *group) (bool, error) {
	if !controllerutil.ContainsFinalizer(g.g, dataFinalizer) || p.c.Spec.FoundationDB == nil || g.g.Spec.DeletionPolicy == v1.DeletionPolicy("Retain") {
		return true, nil
	}
	wait := func(reason, text string) (bool, error) {
		g.say(v1.ConditionReady, false, reason, "%s", text)
		g.g.Status.State, g.g.Status.Message = v1.StateStopping, text
		return false, nil
	}
	for _, a := range p.proxyStates() {
		for _, s := range a.state.ServerGroups {
			if s.Name == g.g.Name {
				return wait("Draining", "proxies finish what its clients do")
			}
		}
	}
	job := &batchv1.Job{ObjectMeta: p.meta(p.c.Name+"-purge-"+g.g.Name, "purge")}
	err := p.Live.Get(ctx, client.ObjectKeyFromObject(job), job)
	if apierrors.IsNotFound(err) {
		if err := p.Create(ctx, p.purgeJob(job, g.g.Name)); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	} else if err := p.mine(job); err != nil {
		return false, err
	}
	remove := func() error {
		return client.IgnoreNotFound(p.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)))
	}
	for _, c := range job.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			return true, remove()
		case batchv1.JobFailed:
			// Once more.
			if err := remove(); err != nil {
				return false, err
			}
		}
	}
	text := "its rules, limits and usage are removed from FoundationDB"
	for i := range p.pods {
		x := &p.pods[i]
		if x.Labels["batch.kubernetes.io/job-name"] != job.Name {
			continue
		}
		for _, s := range x.Status.ContainerStatuses {
			if t := s.LastTerminationState.Terminated; t != nil && t.ExitCode != 0 {
				text += "; the last attempt: " + lastLine(t.Message)
			}
		}
	}
	return wait("RemovingData", text)
}

func (p *pass) purgeJob(job *batchv1.Job, group string) *batchv1.Job {
	s := &p.c.Spec.Proxy
	t, _ := p.template("purge", &v1.PodSettings{NodeSelector: s.NodeSelector, Tolerations: s.Tolerations, ServiceAccountName: s.ServiceAccountName}, podParts{
		args: []string{"-g", group, "purge", "--cluster-file", funcache.FDBDir + "/" + funcache.ClusterFile, "--prefix", funcache.Prefix(p.c)},
		// The library of FoundationDB takes some.
		memory: 128 << 20,
	})
	t.Spec.RestartPolicy = corev1.RestartPolicyOnFailure
	c := &t.Spec.Containers[0]
	c.LivenessProbe, c.ReadinessProbe, c.StartupProbe = nil, nil, nil
	// It is refused for half a minute after a proxy had the group last.
	job.Spec = batchv1.JobSpec{Template: *t, BackoffLimit: ptr(int32(8))}
	job.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(p.c, v1.GroupVersion.WithKind("FunCacheCluster"))}
	return job
}
