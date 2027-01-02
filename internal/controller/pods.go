// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/funcache"
)

const (
	// On templates: another value replaces the pods.
	hashAnnotation = "funcache.fundataworks.com/configuration"
	// On pods: another value makes the kubelet look at Secrets at once, instead of within a minute or two.
	filesAnnotation = "funcache.fundataworks.com/files"
)

func (p *pass) proxyName() string { return p.c.Name + "-proxy" }
func (p *pass) nodeName() string  { return p.c.Name + "-node" }

func (p *pass) nodes() int32 {
	if n := p.c.Spec.CacheNodes; n != nil && p.c.Spec.FoundationDB != nil {
		return *n.Size
	}
	return 0
}

// leaveTime is enough for all results of a node over 1 Gbit/s, unless set.
func (p *pass) leaveTime() time.Duration {
	n := p.c.Spec.CacheNodes
	if n.LeaveTime != nil {
		return n.LeaveTime.Duration
	}
	s := math.Ceil(float64(n.Memory.Value()) / 125e6)
	return time.Duration(min(max(s, 10), 600)) * time.Second
}

func seconds(d time.Duration) int32 { return int32(math.Ceil(d.Seconds())) }

func (p *pass) workloads(ctx context.Context, cfg *config) error {
	if err := p.cacheNodes(ctx, cfg); err != nil {
		return err
	}
	return p.proxies(ctx, cfg)
}

func (p *pass) cacheNodes(ctx context.Context, cfg *config) error {
	name := p.nodeName()
	set := &appsv1.StatefulSet{ObjectMeta: p.meta(name, "cache-node")}
	svc := &corev1.Service{ObjectMeta: p.meta(name, "cache-node")}
	n := p.c.Spec.CacheNodes
	if n == nil || p.c.Spec.FoundationDB == nil {
		return join(p.remove(ctx, set), p.remove(ctx, svc))
	}
	// Nodes find each other by name before they are ready.
	svc.Spec = corev1.ServiceSpec{ClusterIP: corev1.ClusterIPNone, PublishNotReadyAddresses: true, Selector: p.selector("cache-node").MatchLabels,
		Ports: []corev1.ServicePort{{Name: "node", Port: funcache.NodePort, TargetPort: intstr(funcache.NodePort), Protocol: corev1.ProtocolTCP}}}
	if err := p.apply(ctx, svc, p.c); err != nil {
		return err
	}
	size := p.nodes()
	if p.c.Spec.Pause {
		size = 0
	}
	leave := p.leaveTime()
	memory := n.Memory.Value()
	tpl, err := p.template("cache-node", &n.PodSettings, podParts{
		args: []string{"node", "-c", funcache.ConfigDir + "/node.toml", "--node-name", "$(POD_NAME)",
			"--node-address", fmt.Sprintf("$(POD_IP):%d", funcache.NodePort)},
		ports: []corev1.ContainerPort{{Name: "node", ContainerPort: funcache.NodePort}, {Name: "node-metrics", ContainerPort: funcache.HealthPort}},
		// The process takes somewhat more than its results.
		memory: memory + memory/4 + 128<<20,
		grace:  seconds(leave) + 15,
		hash:   cfg.nodeHash,
		volumes: []corev1.Volume{{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: p.c.Name + "-config"}, Items: []corev1.KeyToPath{{Key: "node.toml", Path: "node.toml"}}}}}},
		mounts: []corev1.VolumeMount{{Name: "config", MountPath: funcache.ConfigDir, ReadOnly: true}},
	})
	if err != nil {
		return err
	}
	set.Spec = appsv1.StatefulSetSpec{
		ServiceName: name, Replicas: &size, Selector: p.selector("cache-node"), Template: *tpl,
		// Together at the start, one at a time for changes.
		PodManagementPolicy: appsv1.ParallelPodManagement,
		// A node is ready when it has its results back. The proxies need a moment to find it.
		MinReadySeconds: 5,
	}
	return p.apply(ctx, set, p.c)
}

func (p *pass) proxies(ctx context.Context, cfg *config) error {
	d := &appsv1.Deployment{ObjectMeta: p.meta(p.proxyName(), "proxy")}
	old := &appsv1.Deployment{}
	if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(d.Name), old)); err != nil {
		return err
	}
	secret, err := p.certificate(ctx)
	if err != nil {
		return err
	}
	if p.c.Spec.TLS.Mode != v1.TLSOff && secret == "" {
		// Those that run go on with what they have.
		return nil
	}
	size := *p.c.Spec.Proxy.Size
	if p.c.Spec.Pause || cfg.groups == 0 {
		size = 0
	}
	if old.UID != "" && size > 0 && len(old.Spec.Template.Spec.Containers) > 0 && image(&old.Spec.Template) != p.c.Spec.Image {
		// A new release goes to the cache nodes first.
		done, err := p.nodesUpdated(ctx)
		if err != nil || !done {
			return err
		}
	}
	s := &p.c.Spec.Proxy
	memory := s.LocalCache.Value()
	parts := podParts{
		args:  []string{"serve", "-c", funcache.FilesDir + "/" + proxyFile},
		ports: []corev1.ContainerPort{{Name: "admin", ContainerPort: funcache.AdminPort}, {Name: "health", ContainerPort: funcache.HealthPort}},
		// As FunCache says: caches keep their size with all connections open and TLS on both sides.
		memory: memory + memory/4 + 64<<20 + int64(s.MaxConnections)*(60<<10),
		grace:  seconds(s.Drain.Delay.Duration+s.Drain.Timeout.Duration) + 15,
		hash:   p.restart(old, cfg),
		volumes: []corev1.Volume{
			{Name: "files", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: p.c.Name + "-files"}}},
			{Name: "admin", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: p.c.Name + "-admin"}}},
		},
		mounts: []corev1.VolumeMount{{Name: "files", MountPath: funcache.FilesDir, ReadOnly: true}, {Name: "admin", MountPath: funcache.AdminDir, ReadOnly: true}},
	}
	if secret != "" {
		parts.volumes = append(parts.volumes, corev1.Volume{Name: "tls", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret}}})
		parts.mounts = append(parts.mounts, corev1.VolumeMount{Name: "tls", MountPath: funcache.TLSDir, ReadOnly: true})
	}
	tpl, err := p.template("proxy", &s.PodSettings, parts)
	if err != nil {
		return err
	}
	none, one := intstr(0), intstr(1)
	d.Spec = appsv1.DeploymentSpec{Replicas: &size, Selector: p.selector("proxy"), Template: *tpl, RevisionHistoryLimit: ptr(int32(3)),
		Strategy: appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType,
			RollingUpdate: &appsv1.RollingUpdateDeployment{MaxSurge: &one, MaxUnavailable: &none}}}
	return p.apply(ctx, d, p.c)
}

// restart gives what the template of the proxies says about its configuration. Most settings change while proxies run, and
// FunCache says which do not. Only then there is a new value.
func (p *pass) restart(d *appsv1.Deployment, cfg *config) string {
	now := d.Spec.Template.Annotations[hashAnnotation]
	if now == "" {
		return cfg.proxyHash[:16]
	}
	if !deployed(d) {
		return now
	}
	for _, a := range p.proxyStates() {
		if c := &a.state.Config; c.Applied == "sha256:"+cfg.proxyHash && len(c.RestartNeeded) > 0 {
			p.Events.Eventf(p.c, nil, corev1.EventTypeNormal, "Restart", "Reconcile", "proxies are replaced one after another, because of %s", strings.Join(c.RestartNeeded, ", "))
			return cfg.proxyHash[:16]
		}
	}
	return now
}

// hurry tells the kubelets that Secrets have changed.
func (p *pass) hurry(ctx context.Context) error {
	var v []string
	for _, n := range []string{p.c.Name + "-files", p.c.Name + "-admin", p.tlsSecret()} {
		s := &corev1.Secret{}
		if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(n), s)); err != nil {
			return err
		}
		v = append(v, or(s.ResourceVersion, "0"))
	}
	want := strings.Join(v, "-")
	for i := range p.pods {
		x := &p.pods[i]
		if x.Labels["app.kubernetes.io/component"] != "proxy" || !x.DeletionTimestamp.IsZero() || x.Annotations[filesAnnotation] == want {
			continue
		}
		old := x.DeepCopy()
		if x.Annotations == nil {
			x.Annotations = map[string]string{}
		}
		x.Annotations[filesAnnotation] = want
		if err := client.IgnoreNotFound(p.Patch(ctx, x, client.MergeFrom(old))); err != nil {
			return err
		}
	}
	return nil
}

func image(t *corev1.PodTemplateSpec) string {
	for _, c := range t.Spec.Containers {
		if c.Name == "funcache" {
			return c.Image
		}
	}
	return ""
}

// nodesUpdated: all cache nodes run what they should.
func (p *pass) nodesUpdated(ctx context.Context) (bool, error) {
	if p.nodes() == 0 {
		return true, nil
	}
	s := &appsv1.StatefulSet{}
	if err := p.Live.Get(ctx, p.key(p.nodeName()), s); err != nil {
		return false, err
	}
	return setDone(s), nil
}

// deployed: all pods run what they should, and no others are there.
func deployed(d *appsv1.Deployment) bool {
	if d.Spec.Replicas == nil {
		return false
	}
	n, s := *d.Spec.Replicas, &d.Status
	return s.ObservedGeneration >= d.Generation && s.UpdatedReplicas == n && s.ReadyReplicas == n && s.Replicas == n
}

func setDone(s *appsv1.StatefulSet) bool {
	n := *s.Spec.Replicas
	return s.Status.ObservedGeneration >= s.Generation && s.Status.Replicas == n && s.Status.AvailableReplicas == n && s.Status.UpdatedReplicas == n
}

type podParts struct {
	args    []string
	ports   []corev1.ContainerPort
	memory  int64
	grace   int32
	hash    string
	volumes []corev1.Volume
	mounts  []corev1.VolumeMount
}

// template makes pods that fit the "restricted" profile.
func (p *pass) template(component string, s *v1.PodSettings, x podParts) (*corev1.PodTemplateSpec, error) {
	labels := maps.Clone(s.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, p.labels(component))
	notes := maps.Clone(s.Annotations)
	if notes == nil {
		notes = map[string]string{}
	}
	notes[hashAnnotation] = x.hash
	res := *s.Resources.DeepCopy()
	if res.Requests == nil && res.Limits == nil {
		// Full megabytes are easier to read.
		m := *resource.NewQuantity((x.memory+(1<<20)-1)>>20<<20, resource.BinarySI)
		res.Requests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: m}
		res.Limits = corev1.ResourceList{corev1.ResourceMemory: m}
	}
	volumes := append([]corev1.Volume{
		{Name: "state", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr(resource.MustParse("64Mi"))}}},
	}, x.volumes...)
	mounts := append([]corev1.VolumeMount{{Name: "state", MountPath: funcache.StateDir}}, x.mounts...)
	if v := p.fdbVolume(); v != nil {
		volumes = append(volumes, *v)
		mounts = append(mounts, corev1.VolumeMount{Name: "fdb", MountPath: funcache.FDBDir, ReadOnly: true})
	}
	// The server would fill these in; with them here, every look gives the same.
	for i := range volumes {
		if c := volumes[i].ConfigMap; c != nil {
			c.DefaultMode = ptr(int32(0o444))
		}
		if c := volumes[i].Secret; c != nil {
			c.DefaultMode = ptr(int32(0o440))
		}
	}
	probe := func(path string, every, failures int32) *corev1.Probe {
		return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr(funcache.HealthPort)}},
			PeriodSeconds: every, FailureThreshold: failures, TimeoutSeconds: 3}
	}
	field := func(name, path string) corev1.EnvVar {
		return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: path}}}
	}
	env := []corev1.EnvVar{field("POD_NAME", "metadata.name"), field("POD_IP", "status.podIP")}
	if p.c.Spec.LogFormat == "JSON" {
		env = append(env, corev1.EnvVar{Name: "FUNCACHE_LOG_FORMAT", Value: "json"})
	}
	if component == "proxy" {
		// One tenant's mistake does not keep the others from starting. Not in the file, which 27.1.2 would refuse then.
		env = append(env, corev1.EnvVar{Name: "FUNCACHE_SKIP_INVALID_GROUPS", Value: "true"})
	}
	t := &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: notes},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken:  ptr(false),
			EnableServiceLinks:            ptr(false),
			TerminationGracePeriodSeconds: ptr(int64(x.grace)),
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: ptr(true), RunAsUser: ptr(int64(1001)), RunAsGroup: ptr(int64(1001)),
				FSGroup: ptr(int64(1001)), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			ImagePullSecrets:          p.c.Spec.ImagePullSecrets,
			ServiceAccountName:        s.ServiceAccountName,
			PriorityClassName:         s.PriorityClassName,
			NodeSelector:              s.NodeSelector,
			Tolerations:               s.Tolerations,
			Affinity:                  s.Affinity,
			TopologySpreadConstraints: s.TopologySpreadConstraints,
			Volumes:                   volumes,
			Containers: []corev1.Container{{
				Name: "funcache", Image: p.c.Spec.Image, ImagePullPolicy: p.c.Spec.ImagePullPolicy, Args: x.args, Ports: x.ports,
				Env: env,
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr(false), ReadOnlyRootFilesystem: ptr(true),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
				Resources: res, VolumeMounts: mounts,
				LivenessProbe: probe("/livez", 10, 3), ReadinessProbe: probe("/readyz", 2, 1), StartupProbe: probe("/livez", 1, 60),
				// The last lines of the log say why it ended.
				TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
			}},
		},
	}
	if key := s.AntiAffinityTopologyKey; s.Affinity == nil && len(s.TopologySpreadConstraints) == 0 && key != "none" && key != "" {
		t.Spec.TopologySpreadConstraints = []corev1.TopologySpreadConstraint{{MaxSkew: 1, TopologyKey: key,
			WhenUnsatisfiable: corev1.ScheduleAnyway, LabelSelector: p.selector(component), MatchLabelKeys: matchKeys(component)}}
	}
	if s.PodTemplatePatch == nil || len(s.PodTemplatePatch.Raw) == 0 {
		return t, nil
	}
	b, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if b, err = strategicpatch.StrategicMergePatch(b, s.PodTemplatePatch.Raw, corev1.PodTemplateSpec{}); err != nil {
		return nil, fmt.Errorf("podTemplatePatch of %s: %w", component, err)
	}
	out := &corev1.PodTemplateSpec{}
	return out, json.Unmarshal(b, out)
}

// During an update, count only the new pods, so that they end up spread.
func matchKeys(component string) []string {
	if component == "proxy" {
		return []string{"pod-template-hash"}
	}
	return []string{"controller-revision-hash"}
}

// observe looks at what runs and sums up.
func (p *pass) observe(ctx context.Context, cfg *config) (time.Duration, error) {
	c, s := p.c, &p.c.Status
	d, set := &appsv1.Deployment{}, &appsv1.StatefulSet{}
	if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(p.proxyName()), d)); err != nil {
		return 0, err
	}
	if err := client.IgnoreNotFound(p.Live.Get(ctx, p.key(p.nodeName()), set)); err != nil {
		return 0, err
	}
	s.Mode = "Standalone"
	if c.Spec.FoundationDB != nil {
		s.Mode = "Coordinated"
	}
	sel, _ := metav1.LabelSelectorAsSelector(p.selector("proxy"))
	s.Proxy = v1.ComponentStatus{Size: d.Status.Replicas, Ready: d.Status.ReadyReplicas, Updated: d.Status.UpdatedReplicas, Selector: sel.String(), Image: image(&d.Spec.Template)}
	s.CacheNodes = v1.ComponentStatus{Size: set.Status.Replicas, Ready: set.Status.ReadyReplicas, Updated: set.Status.UpdatedReplicas, Image: image(&set.Spec.Template)}

	trouble := ""
	for i := range p.pods {
		if x := &p.pods[i]; x.Labels["app.kubernetes.io/component"] != "purge" {
			trouble = or(podTrouble(x), trouble)
		}
	}
	for _, a := range p.proxyStates() {
		s.Version = a.state.Version
	}

	wanted := *c.Spec.Proxy.Size
	proxiesDone := image(&d.Spec.Template) == c.Spec.Image && deployed(d)
	nodesDone := set.UID == "" || setDone(set)
	serving := d.Status.ReadyReplicas > 0
	p.judge(cfg, serving)
	problem := p.health(nodesDone)

	if serving {
		p.say(v1.ConditionAvailable, true, "Available", "%d proxies are ready", d.Status.ReadyReplicas)
	} else {
		p.say(v1.ConditionAvailable, false, "NoProxyReady", "no proxy is ready")
	}
	if proxiesDone && nodesDone {
		p.say(v1.ConditionProgressing, false, "Done", "all pods are as they should be")
	} else {
		reason := "Updating"
		if trouble != "" {
			reason = "Stalled"
		}
		p.say(v1.ConditionProgressing, true, reason, "%s", or(trouble, fmt.Sprintf("proxies: %d of %d ready, %d updated; cache nodes: %d of %d ready, %d updated",
			s.Proxy.Ready, wanted, s.Proxy.Updated, s.CacheNodes.Ready, p.nodes(), s.CacheNodes.Updated)))
	}

	bad := func(kind string) *metav1.Condition {
		if x := p.said(kind); x != nil && x.Status == metav1.ConditionFalse {
			return x
		}
		return nil
	}
	first := s.State == "" || s.State == v1.StateInitializing
	switch {
	case c.Spec.Pause && (d.Status.Replicas > 0 || set.Status.Replicas > 0):
		p.stop(v1.StateStopping, "Stopping", "proxies finish what their clients do")
	case c.Spec.Pause:
		p.stop(v1.StatePaused, "Paused", "no proxies and cache nodes, because of pause")
	case bad(v1.ConditionTLSReady) != nil:
		p.stop(v1.StateError, bad(v1.ConditionTLSReady).Reason, "%s", bad(v1.ConditionTLSReady).Message)
	case trouble != "":
		p.stop(v1.StateError, "PodsFail", "%s", trouble)
	case bad(v1.ConditionFoundationDBReady) != nil:
		x := bad(v1.ConditionFoundationDBReady)
		state := v1.StateError
		if x.Reason == "Starting" {
			state = v1.StateInitializing
		}
		p.stop(state, x.Reason, "%s", x.Message)
	case p.refused != "":
		p.stop(v1.StateError, "ConfigurationRefused", "FunCache does not take it, and the proxies go on with the settings from before: %s", p.refused)
	case cfg.groups == 0:
		p.stop(v1.StateInitializing, "NoServerGroups", "proxies start with the first FunCacheServerGroup that names this cluster")
	case !proxiesDone || !nodesDone:
		state := v1.StateUpdating
		if first {
			state = v1.StateInitializing
		}
		p.stop(state, p.said(v1.ConditionProgressing).Reason, "%s", p.said(v1.ConditionProgressing).Message)
	default:
		p.say(v1.ConditionReady, true, "Ready", "everything is as it should be")
		s.State, s.Message = v1.StateReady, short(problem)
		for _, g := range p.groups {
			if x := g.g.Status.State; x == v1.StateUpdating || x == v1.StateInitializing {
				return soon, nil
			}
		}
		return usual, nil
	}
	return soon, nil
}

// health sums up what the pods say about themselves, and gives the worst of it.
func (p *pass) health(nodesDone bool) string {
	var worst *funcache.Problem
	text := ""
	for _, a := range p.answers {
		if a.state == nil {
			continue
		}
		for i := range a.state.Problems {
			x := &a.state.Problems[i]
			// Those of a group are there. The others are on their way to be solved.
			if x.ServerGroup != nil || x.Code == "RestartNeeded" || !nodesDone && (x.Code == "CacheNodeUnavailable" || x.Code == "NoCacheNodes") ||
				x.Code == "NoCacheNodes" && p.nodes() == 0 {
				continue
			}
			if worst == nil || x.Error() && !worst.Error() {
				worst, text = x, a.pod.Name+": "+x.Message
			}
		}
	}
	if worst == nil {
		p.say(v1.ConditionHealthy, true, "Healthy", "proxies and cache nodes report no problem")
		return ""
	}
	p.say(v1.ConditionHealthy, false, worst.Code, "%s", text)
	return text
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// A token file may have several lines.
func firstLine(b []byte) string {
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(s)
}

func podReady(x *corev1.Pod) bool {
	for _, c := range x.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// podTrouble says why a pod does not get any further, if waiting does not look promising.
func podTrouble(x *corev1.Pod) string {
	if !x.DeletionTimestamp.IsZero() {
		return ""
	}
	for _, c := range x.Status.ContainerStatuses {
		w := c.State.Waiting
		if w == nil {
			continue
		}
		switch w.Reason {
		case "CrashLoopBackOff":
			why := w.Message
			if t := c.LastTerminationState.Terminated; t != nil {
				why = fmt.Sprintf("%s (exit code %d)", or(lastLine(t.Message), t.Reason), t.ExitCode)
			}
			return fmt.Sprintf("%s ends again and again: %s", x.Name, why)
		case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "CreateContainerConfigError":
			return fmt.Sprintf("%s: %s: %s", x.Name, w.Reason, w.Message)
		}
	}
	for _, c := range x.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && time.Since(c.LastTransitionTime.Time) > time.Minute {
			return fmt.Sprintf("%s finds no Kubernetes node: %s", x.Name, c.Message)
		}
	}
	return ""
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	last := strings.TrimSpace(l[len(l)-1])
	var x struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(last), &x) == nil && x.Message != "" {
		return x.Message
	}
	return last
}
