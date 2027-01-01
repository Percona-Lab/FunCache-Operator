// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

const (
	fdbClusterLabel = "foundationdb.org/fdb-cluster-name"
	fdbMemberLabel  = "foundationdb.org/fdb-process-group-id"
	// Members with this label do not count for the rule that there is one for each machine.
	leavingLabel = "funcache.fundataworks.com/leaving"
	// A member that is down this long and whose machine has left the cluster does not come back.
	goneAfter = 5 * time.Minute
)

func (p *pass) fdbName() string { return p.c.Name + "-fdb" }

func newFDB(ns, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion("apps.foundationdb.org/v1beta2")
	u.SetKind("FoundationDBCluster")
	u.SetNamespace(ns)
	u.SetName(name)
	return u
}

// fdbVolume has the cluster file, when there is one. Pods do not wait for it: FunCache does.
func (p *pass) fdbVolume() *corev1.Volume {
	f := p.c.Spec.FoundationDB
	if f == nil {
		return nil
	}
	v := &corev1.Volume{Name: "fdb"}
	fromMap := func(name, key string) {
		v.ConfigMap = &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name},
			Items: []corev1.KeyToPath{{Key: key, Path: funcache.ClusterFile}}, Optional: ptr(true)}
	}
	switch {
	case f.Managed != nil:
		fromMap(p.fdbName()+"-config", "cluster-file")
	case f.ClusterRef != nil:
		fromMap(f.ClusterRef.Name+"-config", "cluster-file")
	case f.ClusterFileFrom.ConfigMapKeyRef != nil:
		fromMap(f.ClusterFileFrom.ConfigMapKeyRef.Name, f.ClusterFileFrom.ConfigMapKeyRef.Key)
	default:
		k := f.ClusterFileFrom.SecretKeyRef
		v.Secret = &corev1.SecretVolumeSource{SecretName: k.Name, Items: []corev1.KeyToPath{{Key: k.Key, Path: funcache.ClusterFile}}, Optional: ptr(true)}
	}
	return v
}

// clusterFileMissing: the FoundationDB operator makes the cluster file empty at first, and FunCache ends when it is. So the
// first pods wait until something is in it.
func (p *pass) clusterFileMissing(ctx context.Context) (bool, error) {
	v := p.fdbVolume()
	if v == nil || p.c.Spec.FoundationDB.ClusterFileFrom != nil {
		return false, nil
	}
	m := &corev1.ConfigMap{}
	err := p.Live.Get(ctx, p.key(v.ConfigMap.Name), m)
	return m.Data["cluster-file"] == "", client.IgnoreNotFound(err)
}

func (p *pass) foundationDB(ctx context.Context) error {
	f := p.c.Spec.FoundationDB
	const kind = v1.ConditionFoundationDBReady
	switch {
	case f == nil:
		return nil
	case f.ClusterFileFrom != nil:
		p.say(kind, true, "External", "not watched by the operator")
		return nil
	case f.ClusterRef != nil:
		u := newFDB(p.c.Namespace, f.ClusterRef.Name)
		err := p.Live.Get(ctx, client.ObjectKeyFromObject(u), u)
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			p.say(kind, false, "FoundationDBClusterNotFound", "there is no FoundationDBCluster %s in this namespace", u.GetName())
			return nil
		}
		if err == nil {
			p.fdbHealth(read(u), "")
		}
		return err
	}
	u := p.fdbCluster(f.Managed)
	var owner client.Object
	if f.Managed.DeletionPolicy == v1.DeletionPolicy("Delete") {
		owner = p.c
	}
	err := p.apply(ctx, u, owner)
	if meta.IsNoMatchError(err) {
		p.say(kind, false, "FoundationDBOperatorMissing", "foundationdb.managed needs the FoundationDB operator: kubectl apply --server-side -f deploy/foundationdb-operator.yaml")
		return nil
	}
	if err != nil {
		return err
	}
	if err := p.fdbRights(ctx, owner); err != nil {
		return err
	}
	live := newFDB(p.c.Namespace, p.fdbName())
	if err := p.Live.Get(ctx, client.ObjectKeyFromObject(live), live); err != nil {
		return client.IgnoreNotFound(err)
	}
	s := read(live)
	note, err := p.replaceMembers(ctx, live, s, f.Managed)
	p.fdbHealth(s, note)
	return err
}

// fdbState is what the operator needs of a FoundationDBCluster.
type fdbState struct {
	Metadata struct {
		Generation int64 `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		Remove []string `json:"processGroupsToRemove"`
	} `json:"spec"`
	Status struct {
		Health struct {
			Available       bool `json:"available"`
			FullReplication bool `json:"fullReplication"`
		} `json:"health"`
		Generations struct {
			Reconciled int64 `json:"reconciled"`
		} `json:"generations"`
		Members []member `json:"processGroups"`
	} `json:"status"`
}

type member struct {
	ID         string            `json:"processGroupID"`
	RemovedAt  any               `json:"removalTimestamp"`
	Conditions []memberCondition `json:"processGroupConditions"`
}

type memberCondition struct {
	Type string `json:"type"`
	Time int64  `json:"timestamp"`
}

// gone: its pod and data are removed, and the others have all copies. The FoundationDB operator forgets it some minutes later.
func (m *member) gone() bool {
	return slices.ContainsFunc(m.Conditions, func(c memberCondition) bool { return c.Type == "ResourcesTerminating" })
}

// failing since when, or never.
func (m *member) failing() (since time.Time) {
	for _, c := range m.Conditions {
		if slices.Contains([]string{"MissingProcesses", "PodFailing", "MissingPod", "PodPending", "ProcessHasIOError"}, c.Type) {
			if t := time.Unix(c.Time, 0); since.IsZero() || t.Before(since) {
				since = t
			}
		}
	}
	return since
}

func read(u *unstructured.Unstructured) *fdbState {
	s := &fdbState{}
	b, _ := json.Marshal(u.Object)
	_ = json.Unmarshal(b, s)
	return s
}

func (p *pass) fdbHealth(s *fdbState, note string) {
	const kind = v1.ConditionFoundationDBReady
	h, down := s.Status.Health, 0
	for _, m := range s.Status.Members {
		if m.RemovedAt == nil && !m.failing().IsZero() {
			down++
		}
	}
	switch {
	case s.Status.Generations.Reconciled == 0:
		p.say(kind, false, "Starting", "FoundationDB is being set up, which takes some minutes")
	case !h.Available:
		p.say(kind, false, "Unavailable", "FoundationDB is not available. Proxies go on with the rules and results they have")
	case note != "":
		p.say(kind, true, "Degraded", "%s", note)
	case down > 0 || !h.FullReplication:
		p.say(kind, true, "Degraded", "FoundationDB works, with %d members missing", down)
	default:
		p.say(kind, true, "Ready", "available, with all copies")
	}
}

// replaceMembers does what the FoundationDB operator would do by itself, but marks members as leaving first. Without the mark,
// with three machines, the new member can come to a machine that has one already, and neither could go on.
func (p *pass) replaceMembers(ctx context.Context, u *unstructured.Unstructured, s *fdbState, m *v1.ManagedFoundationDB) (string, error) {
	known := map[string]*member{}
	for i := range s.Status.Members {
		known[s.Status.Members[i].ID] = &s.Status.Members[i]
	}
	// Those that are gone need not be named any more.
	leaving := []string{}
	for _, id := range s.Spec.Remove {
		if known[id] != nil {
			leaving = append(leaving, id)
		}
	}
	note := ""
	if len(leaving) == 0 && s.Status.Generations.Reconciled != 0 && s.Status.Health.Available {
		for _, x := range s.Status.Members {
			since := x.failing()
			if x.RemovedAt != nil || since.IsZero() {
				continue
			}
			down := time.Since(since)
			gone := false
			if down > goneAfter && down <= m.ReplaceAfter.Duration {
				var err error
				if gone, err = p.machineGone(ctx, x.ID); err != nil {
					return "", err
				}
			}
			if gone || down > m.ReplaceAfter.Duration {
				leaving = append(leaving, x.ID)
				p.Events.Eventf(p.c, nil, corev1.EventTypeWarning, "ReplacingFoundationDBMember", "Replace", "%s has been down for %s", x.ID, down.Round(time.Second))
				break
			}
			note = fmt.Sprintf("FoundationDB works, but member %s has been down for %s", x.ID, down.Round(time.Minute))
		}
	}
	// Each time: a pod may have been made again without the label.
	for _, id := range leaving {
		if x := known[id]; x != nil && x.gone() && s.Status.Health.FullReplication {
			continue
		}
		note = fmt.Sprintf("FoundationDB works. Member %s is being replaced; with a machine lost, this waits for a new one", id)
		if err := p.labelMember(ctx, id); err != nil {
			return note, err
		}
	}
	if slices.Equal(leaving, s.Spec.Remove) || len(leaving) == 0 && len(s.Spec.Remove) == 0 {
		return note, nil
	}
	b, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": u.GetResourceVersion()}, "spec": map[string]any{"processGroupsToRemove": leaving}})
	if err != nil {
		return note, err
	}
	return note, p.Patch(ctx, u, client.RawPatch("application/merge-patch+json", b), client.FieldOwner(manager+"-replace"))
}

func (p *pass) memberPods(ctx context.Context, id string) ([]corev1.Pod, error) {
	var l corev1.PodList
	err := p.Live.List(ctx, &l, client.InNamespace(p.c.Namespace), client.MatchingLabels{fdbClusterLabel: p.fdbName(), fdbMemberLabel: id})
	return l.Items, err
}

func (p *pass) labelMember(ctx context.Context, id string) error {
	pods, err := p.memberPods(ctx, id)
	if err != nil {
		return err
	}
	for i := range pods {
		x := &pods[i]
		if x.Labels[leavingLabel] == "true" {
			continue
		}
		b := client.MergeFrom(x.DeepCopy())
		x.Labels[leavingLabel] = "true"
		if err := client.IgnoreNotFound(p.Patch(ctx, x, b)); err != nil {
			return err
		}
	}
	return nil
}

// machineGone: the pod is not running, and the machine on which it has its data, or ran, is not in the cluster any more.
func (p *pass) machineGone(ctx context.Context, id string) (bool, error) {
	pods, err := p.memberPods(ctx, id)
	if err != nil {
		return false, err
	}
	for _, x := range pods {
		var names []string
		if x.Spec.NodeName != "" {
			names = append(names, x.Spec.NodeName)
		} else {
			for _, v := range x.Spec.Volumes {
				if v.PersistentVolumeClaim == nil {
					continue
				}
				c := &corev1.PersistentVolumeClaim{}
				if err := p.Live.Get(ctx, p.key(v.PersistentVolumeClaim.ClaimName), c); client.IgnoreNotFound(err) != nil {
					return false, err
				}
				if n := c.Annotations["volume.kubernetes.io/selected-node"]; n != "" {
					names = append(names, n)
				}
			}
		}
		for _, n := range names {
			err := p.Live.Get(ctx, client.ObjectKey{Name: n}, &corev1.Node{})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
		}
	}
	return false, nil
}

// fdbRights: the pods of FoundationDB look at themselves.
func (p *pass) fdbRights(ctx context.Context, owner client.Object) error {
	m := p.meta(p.fdbName(), "foundationdb")
	return join(
		p.apply(ctx, &corev1.ServiceAccount{ObjectMeta: *m.DeepCopy()}, owner),
		p.apply(ctx, &rbacv1.Role{ObjectMeta: *m.DeepCopy(), Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch", "update", "patch"}}}}, owner),
		p.apply(ctx, &rbacv1.RoleBinding{ObjectMeta: *m.DeepCopy(), RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: m.Name},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: m.Name, Namespace: m.Namespace}}}, owner))
}

// fdbCluster: each member is both storage and log, as little data and little load need.
func (p *pass) fdbCluster(m *v1.ManagedFoundationDB) *unstructured.Unstructured {
	name := p.fdbName()
	n := map[v1.Redundancy]int64{"single": 1, "double": 3, "triple": 5}[m.Redundancy]
	res := m.Resources
	if res.Requests == nil && res.Limits == nil {
		res = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
			Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2500Mi")}}
	}
	claim := map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": m.Storage.Size.String()}}}
	if c := m.Storage.StorageClassName; c != nil {
		claim["storageClassName"] = *c
	}
	same := map[string]any{"matchLabels": map[string]any{fdbClusterLabel: name},
		"matchExpressions": []any{map[string]any{"key": leavingLabel, "operator": "DoesNotExist"}}}
	strict := map[string]any{"allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"ALL"}}}
	pod := map[string]any{
		"serviceAccountName": name,
		// The user of FoundationDB in its images, so that this fits the "restricted" profile, too.
		"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": int64(4059), "runAsGroup": int64(4059), "fsGroup": int64(4059),
			"seccompProfile": map[string]any{"type": "RuntimeDefault"}},
		"topologySpreadConstraints": []any{map[string]any{"topologyKey": "kubernetes.io/hostname", "maxSkew": int64(1), "minDomains": n,
			"whenUnsatisfiable": "DoNotSchedule", "nodeTaintsPolicy": "Honor", "labelSelector": same}},
		"containers": []any{
			map[string]any{"name": "foundationdb", "resources": object(res), "securityContext": strict},
			map[string]any{"name": "foundationdb-kubernetes-sidecar", "securityContext": strict, "resources": map[string]any{
				"requests": map[string]any{"cpu": "50m", "memory": "128Mi"}, "limits": map[string]any{"memory": "256Mi"}}},
		},
	}
	if len(m.NodeSelector) > 0 {
		s := map[string]any{}
		for k, v := range m.NodeSelector {
			s[k] = v
		}
		pod["nodeSelector"] = s
	}
	if len(m.Tolerations) > 0 {
		var l []any
		for i := range m.Tolerations {
			l = append(l, object(m.Tolerations[i]))
		}
		pod["tolerations"] = l
	}
	u := newFDB(p.c.Namespace, name)
	u.SetLabels(p.labels("foundationdb"))
	u.Object["spec"] = map[string]any{
		"version":               m.Version,
		"databaseConfiguration": map[string]any{"redundancy_mode": string(m.Redundancy), "storage_engine": "ssd-2"},
		"processCounts":         map[string]any{"storage": n, "log": int64(-1), "stateless": int64(-1), "cluster_controller": int64(-1)},
		"faultDomain":           map[string]any{"key": "kubernetes.io/hostname"},
		// Changes restart members where they are, so they need no fourth machine. Replacements are ours.
		"automationOptions": map[string]any{"podUpdateStrategy": "Delete", "replacements": map[string]any{"enabled": false}},
		"labels":            map[string]any{"filterOnOwnerReference": false, "matchLabels": map[string]any{fdbClusterLabel: name}},
		"routing":           map[string]any{"defineDNSLocalityFields": true},
		"processes": map[string]any{"general": map[string]any{
			"customParameters":    []any{"memory=2GiB", "cache_memory=256MiB", "knob_disable_posix_kernel_aio=1"},
			"volumeClaimTemplate": map[string]any{"spec": claim},
			"podTemplate":         map[string]any{"spec": pod},
		}},
	}
	return u
}

func object[T any](v T) map[string]any {
	m, _ := runtime.DefaultUnstructuredConverter.ToUnstructured(&v)
	return m
}
