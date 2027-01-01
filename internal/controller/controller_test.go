// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"os"
	"strings"
	"testing"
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
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
)

// A real API server, without anything that runs pods. The tests call the controller themselves, so each step is known.
var (
	k8s client.Client
	rec *Reconciler
	ctx = context.Background()
)

func TestMain(m *testing.M) {
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../charts/funcache-operator/crds", "testdata"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if err != nil {
		panic(err)
	}
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = v1.AddToScheme(s)
	if k8s, err = client.New(cfg, client.Options{Scheme: s}); err != nil {
		panic(err)
	}
	rec = &Reconciler{Client: k8s, Live: k8s, Scheme: s, Events: events.NewFakeRecorder(1000)}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

type test struct {
	*testing.T
	ns string
}

func start(t *testing.T, name string) *test {
	t.Helper()
	if err := k8s.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}); err != nil {
		t.Fatal(err)
	}
	return &test{t, name}
}

// create gives the error of the API server.
func (t *test) create(y string) error {
	t.Helper()
	u := &unstructured.Unstructured{}
	if err := yaml.Unmarshal([]byte(y), &u.Object); err != nil {
		t.Fatal(err)
	}
	if u.GetAPIVersion() == "" {
		u.SetAPIVersion(v1.GroupVersion.String())
	}
	u.SetNamespace(t.ns)
	return k8s.Create(ctx, u)
}

func (t *test) must(err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (t *test) run() {
	t.Helper()
	_, err := rec.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: t.ns, Name: "cache"}})
	t.must(err)
}

func get[T client.Object](t *test, name string, o T) T {
	t.Helper()
	t.must(k8s.Get(ctx, types.NamespacedName{Namespace: t.ns, Name: name}, o))
	return o
}

func (t *test) missing(name string, o client.Object) {
	t.Helper()
	if err := k8s.Get(ctx, types.NamespacedName{Namespace: t.ns, Name: name}, o); !apierrors.IsNotFound(err) {
		t.Fatalf("%T %s: %v, should not exist", o, name, err)
	}
}

func (t *test) cluster() *v1.FunCacheCluster           { return get(t, "cache", &v1.FunCacheCluster{}) }
func (t *test) group(n string) *v1.FunCacheServerGroup { return get(t, n, &v1.FunCacheServerGroup{}) }
func (t *test) toml() string {
	return get(t, "cache-config", &corev1.ConfigMap{}).Data["proxy.toml"]
}
func (t *test) has(s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Fatalf("no %q in\n%s", p, s)
		}
	}
}

func (t *test) condition(l []metav1.Condition, kind string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	c := meta.FindStatusCondition(l, kind)
	if c == nil || c.Status != status || c.Reason != reason {
		t.Fatalf("condition %s is %+v, want %s %s", kind, c, status, reason)
	}
}

const (
	standalone = "{kind: FunCacheCluster, metadata: {name: cache}, spec: {image: 'x:1'}}"
	shop       = "{kind: FunCacheServerGroup, metadata: {name: shop}, spec: {clusterRef: {name: cache}, protocol: mysql, backend: {hosts: [db1]}}}"
)

func TestSeveralStandaloneProxies(tt *testing.T) {
	t := start(tt, "standalone")
	t.must(t.create(shop))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "ClusterNotFound")

	t.must(t.create(standalone))
	t.run()
	t.run()
	d := get(t, "cache-proxy", &appsv1.Deployment{})
	if *d.Spec.Replicas != 3 {
		t.Fatal("several proxies work without FoundationDB", *d.Spec.Replicas)
	}
	t.has(t.toml(), "db1:3306", "policy", "0.0.0.0:10000")
	if strings.Contains(t.toml(), "[fdb]") {
		t.Fatal(t.toml())
	}
	s := get(t, "shop-cache", &corev1.Service{})
	if s.Spec.Ports[0].Port != 3306 || s.Spec.Ports[0].TargetPort.IntValue() != 10000 {
		t.Fatal(s.Spec.Ports)
	}
	c := t.cluster()
	if c.Status.Mode != "Standalone" || c.Status.State != v1.StateInitializing || c.Spec.CRVersion != Version {
		t.Fatal(c.Status, c.Spec.CRVersion)
	}
	t.missing("cache-node", &appsv1.StatefulSet{})
	t.missing("cache-fdb", newFDB("", ""))
	get(t, "cache-proxy", &policyv1.PodDisruptionBudget{})

	// Nothing changes if nothing has changed.
	before := [2]string{d.ResourceVersion, get(t, "cache-config", &corev1.ConfigMap{}).ResourceVersion}
	tls := get(t, "cache-tls", &corev1.Secret{}).ResourceVersion
	t.run()
	after := [2]string{get(t, "cache-proxy", &appsv1.Deployment{}).ResourceVersion, get(t, "cache-config", &corev1.ConfigMap{}).ResourceVersion}
	if before != after || tls != get(t, "cache-tls", &corev1.Secret{}).ResourceVersion {
		t.Fatal(before, after)
	}
}

func TestTierWithFoundationDB(tt *testing.T) {
	t := start(tt, "tier")
	t.must(t.create("{kind: FunCacheCluster, metadata: {name: cache}, spec: {image: 'x:1', cacheNodes: {memory: 4Gi}, foundationdb: {managed: {}}}}"))
	t.must(t.create(shop))
	t.run()
	f := newFDB(t.ns, "cache-fdb")
	t.must(k8s.Get(ctx, client.ObjectKeyFromObject(f), f))
	if len(f.GetOwnerReferences()) != 0 {
		t.Fatal("with Retain, the data of FoundationDB stays when the cluster is deleted")
	}
	t.missing("cache-node", &appsv1.StatefulSet{})
	t.must(t.create("{apiVersion: v1, kind: ConfigMap, metadata: {name: cache-fdb-config}, data: {cluster-file: 'a:b@c:4501'}}"))
	t.run()
	s := get(t, "cache-node", &appsv1.StatefulSet{})
	if *s.Spec.Replicas != 3 || *s.Spec.Template.Spec.TerminationGracePeriodSeconds != 35+15 || s.Spec.MinReadySeconds != 35 {
		t.Fatal(s.Spec)
	}
	m := get(t, "cache-config", &corev1.ConfigMap{}).Data
	t.has(m["cache-node-2.toml"], "cache-node-2.cache-node.tier.svc:3390", "4294967296", "tier.cache")
	t.has(t.toml(), "state_dir", "tier.cache")
	get(t, "cache-node", &networkingv1.NetworkPolicy{})
	get(t, "cache-fdb", &networkingv1.NetworkPolicy{})
	t.condition(t.cluster().Status.Conditions, "FoundationDBReady", "False", "Starting")

	// Another number of nodes restarts none, another size does.
	hash := s.Spec.Template.Annotations[hashAnnotation]
	c := t.cluster()
	c.Spec.CacheNodes.Size = ptr(int32(4))
	t.must(k8s.Update(ctx, c))
	t.run()
	if s = get(t, "cache-node", &appsv1.StatefulSet{}); *s.Spec.Replicas != 4 || s.Spec.Template.Annotations[hashAnnotation] != hash {
		t.Fatal(s.Spec.Template.Annotations)
	}

	// A new image reaches the proxies after the cache nodes.
	c = t.cluster()
	c.Spec.Image = "x:2"
	t.must(k8s.Update(ctx, c))
	t.run()
	s, d := get(t, "cache-node", &appsv1.StatefulSet{}), get(t, "cache-proxy", &appsv1.Deployment{})
	if image(&s.Spec.Template) != "x:2" || image(&d.Spec.Template) != "x:1" {
		t.Fatal(image(&s.Spec.Template), image(&d.Spec.Template))
	}
	s.Status = appsv1.StatefulSetStatus{ObservedGeneration: s.Generation, Replicas: 4, ReadyReplicas: 4, AvailableReplicas: 4, UpdatedReplicas: 4}
	t.must(k8s.Status().Update(ctx, s))
	t.run()
	if d = get(t, "cache-proxy", &appsv1.Deployment{}); image(&d.Spec.Template) != "x:2" {
		t.Fatal(image(&d.Spec.Template))
	}
}

func TestOneBadGroupDoesNotTouchOthers(tt *testing.T) {
	t := start(tt, "groups")
	t.must(t.create(standalone))
	t.must(t.create(shop))
	t.must(t.create("{kind: FunCacheServerGroup, metadata: {name: blog}, spec: {clusterRef: {name: cache}, protocol: postgresql, backend: {hosts: [pg1, pg2]}, monitor: {credentialsSecretRef: {name: blog}}, reads: {}}}"))
	t.run()
	t.condition(t.group("blog").Status.Conditions, "Accepted", "False", "ConfigurationInvalid")
	t.has(t.group("blog").Status.Message, "there is no Secret blog")
	t.condition(t.group("shop").Status.Conditions, "Accepted", "True", "Accepted")
	if strings.Contains(t.toml(), "pg1") {
		t.Fatal(t.toml())
	}

	t.must(t.create("{apiVersion: v1, kind: Secret, metadata: {name: blog}, stringData: {username: mon, password: secret1}}"))
	t.run()
	t.has(t.toml(), "pg1:5432", "pg2:5432", "/etc/funcache/files/blog.monitor.user")
	if strings.Contains(t.toml(), "secret1") {
		t.Fatal("a password in the configuration")
	}
	get(t, "blog-cache-reads", &corev1.Service{})
	proxy := get(t, "cache-proxy", &appsv1.Deployment{})
	hash := proxy.Spec.Template.Annotations[hashAnnotation]

	// A new password reaches the files and restarts nobody.
	s := get(t, "blog", &corev1.Secret{})
	s.Data["password"] = []byte("secret2")
	t.must(k8s.Update(ctx, s))
	t.run()
	if string(get(t, "cache-files", &corev1.Secret{}).Data["blog.monitor.password"]) != "secret2" ||
		get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Template.Annotations[hashAnnotation] != hash {
		t.Fatal("password not followed, or a restart")
	}

	// Without its Secret, or with a mistake, a group goes on as it was.
	t.must(k8s.Delete(ctx, s))
	g := t.group("shop")
	g.Spec.Configuration = "listen = 1"
	t.must(k8s.Update(ctx, g))
	t.run()
	if get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Template.Annotations[hashAnnotation] != hash ||
		string(get(t, "cache-files", &corev1.Secret{}).Data["blog.monitor.password"]) != "secret2" {
		t.Fatal("a mistake reached the proxies")
	}
	t.has(t.group("shop").Status.Message, "listen is set by the operator", "from before")

	// The port of a group that is gone is not given to the next one.
	old := t.group("shop").Status.ProxyPort
	t.must(k8s.Delete(ctx, t.group("shop")))
	t.must(t.create(strings.Replace(shop, "name: shop", "name: shop2", 1)))
	t.run()
	if n := t.group("shop2").Status.ProxyPort; n <= old || n == t.group("blog").Status.ProxyPort || n == t.group("blog").Status.ProxyReadsPort {
		t.Fatal(old, n)
	}
}

func TestWhatOthersMadeStays(tt *testing.T) {
	t := start(tt, "others")
	t.must(t.create("{apiVersion: v1, kind: Service, metadata: {name: shop-cache}, spec: {ports: [{port: 1}]}}"))
	t.must(t.create(standalone))
	t.must(t.create(shop))
	t.run()
	if s := get(t, "shop-cache", &corev1.Service{}); s.Spec.Ports[0].Port != 1 {
		t.Fatal("changed a Service that somebody else made")
	}
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "ServiceConflict")
}

func TestPauseAndConfiguration(tt *testing.T) {
	t := start(tt, "pause")
	t.must(t.create(standalone))
	t.must(t.create(shop))
	t.run()
	c := t.cluster()
	c.Spec.Pause = true
	t.must(k8s.Update(ctx, c))
	t.run()
	if *get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Replicas != 0 || t.cluster().Status.State != v1.StatePaused {
		t.Fatal(t.cluster().Status)
	}
	c = t.cluster()
	c.Spec.Pause, c.Spec.Configuration = false, "[node]\nsize = \"1GB\""
	t.must(k8s.Update(ctx, c))
	t.run()
	t.condition(t.cluster().Status.Conditions, "Ready", "False", "ConfigurationInvalid")
	c = t.cluster()
	c.Spec.Configuration, c.Spec.CRVersion = "", "9.0.0"
	t.must(k8s.Update(ctx, c))
	t.run()
	t.condition(t.cluster().Status.Conditions, "Ready", "False", "OperatorTooOld")
	c = t.cluster()
	c.Spec.CRVersion = Version
	c.Spec.Proxy.PodTemplatePatch = &runtime.RawExtension{Raw: []byte(`{"spec":{"hostNetwork":true,"containers":[{"name":"funcache","env":[{"name":"A","value":"b"}]},{"name":"side","image":"y"}]}}`)}
	t.must(k8s.Update(ctx, c))
	t.run()
	p := get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Template.Spec
	if !p.HostNetwork || len(p.Containers) != 2 || image(&corev1.PodTemplateSpec{Spec: p}) != "x:1" {
		t.Fatal(p)
	}
}

func TestValidation(tt *testing.T) {
	t := start(tt, "validation")
	g := "{kind: FunCacheServerGroup, metadata: {name: %s}, spec: {clusterRef: {name: cache}, protocol: mysql, backend: {hosts: [a]}}}"
	for _, x := range [][2]string{
		{"{kind: FunCacheCluster, metadata: {name: a}, spec: {image: x, cacheNodes: {size: 2}}}", "cacheNodes need foundationdb"},
		{"{kind: FunCacheCluster, metadata: {name: b}, spec: {image: x, foundationdb: {}}}", "exactly one of managed"},
		{"{kind: FunCacheCluster, metadata: {name: c}, spec: {image: x, tls: {mode: Secret}}}", "needs secretName"},
		{"{kind: FunCacheCluster, metadata: {name: d}, spec: {image: x, admin: {mcp: 'off'}, tls: {mode: 'Off'}}}", ""},
		{"{kind: FunCacheCluster, metadata: {name: " + strings.Repeat("e", 41) + "}, spec: {image: x}}", "at most 40"},
		{strings.Replace(g, "%s", "1shop", 1), "start with a letter"},
		{strings.Replace(g, "%s", "ok", 1), ""},
		{strings.Replace(strings.Replace(g, "%s", "two", 1), "[a]", "[a, b]", 1), "several hosts need monitor"},
		{strings.Replace(strings.Replace(strings.Replace(g, "%s", "three", 1), "[a]", "[a, b]", 1), "mysql", "mongodb", 1), ""},
		{strings.Replace(strings.Replace(g, "%s", "four", 1), "[a]", "['mysql://a']", 1), "backend.hosts"},
		{strings.Replace(strings.Replace(g, "%s", "five", 1), "hosts: [a]", "hosts: [a], tls: {mode: verify}", 1), "needs caSecretRef"},
		{strings.Replace(strings.Replace(g, "%s", "six", 1), "hosts: [a]}", "hosts: [a]}, reads: {}", 1), "reads needs monitor"},
	} {
		err := t.create(x[0])
		if x[1] == "" && err != nil || x[1] != "" && (err == nil || !strings.Contains(err.Error(), x[1])) {
			t.Errorf("%s\n  %v, want %q", x[0], err, x[1])
		}
	}
	o := t.group("ok")
	o.Spec.ClusterRef.Name = "other"
	if err := k8s.Update(ctx, o); err == nil {
		t.Error("clusterRef can be changed")
	}
}

// A member of FoundationDB whose machine is gone is marked before its removal is asked for.
func TestReplacingAMember(tt *testing.T) {
	t := start(tt, "members")
	t.must(t.create("{kind: FunCacheCluster, metadata: {name: cache}, spec: {image: 'x:1', foundationdb: {managed: {}}}}"))
	t.run()
	t.must(t.create("{apiVersion: v1, kind: PersistentVolumeClaim, metadata: {name: data, annotations: {volume.kubernetes.io/selected-node: lost}}, spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}}"))
	t.must(t.create("{apiVersion: v1, kind: Pod, metadata: {name: m1, labels: {foundationdb.org/fdb-cluster-name: cache-fdb, foundationdb.org/fdb-process-group-id: storage-1}}, spec: {containers: [{name: a, image: b}], volumes: [{name: d, persistentVolumeClaim: {claimName: data}}]}}"))
	state := func(since time.Duration, ids ...string) {
		t.Helper()
		f := newFDB(t.ns, "cache-fdb")
		t.must(k8s.Get(ctx, client.ObjectKeyFromObject(f), f))
		var l []any
		for _, id := range ids {
			m := map[string]any{"processGroupID": id, "processGroupConditions": []any{}}
			if since < 0 && id == "storage-1" {
				m["processGroupConditions"] = []any{map[string]any{"type": "ResourcesTerminating", "timestamp": time.Now().Unix()}}
				m["removalTimestamp"] = time.Now().Format(time.RFC3339)
			} else if id == "storage-1" {
				m["processGroupConditions"] = []any{map[string]any{"type": "MissingProcesses", "timestamp": time.Now().Add(-since).Unix()}}
			}
			l = append(l, m)
		}
		f.Object["status"] = map[string]any{"health": map[string]any{"available": true, "fullReplication": true}, "generations": map[string]any{"reconciled": int64(1)}, "processGroups": l}
		t.must(k8s.Status().Update(ctx, f))
	}
	removing := func() []string {
		f := newFDB(t.ns, "cache-fdb")
		t.must(k8s.Get(ctx, client.ObjectKeyFromObject(f), f))
		return read(f).Spec.Remove
	}
	state(time.Minute, "storage-1", "storage-2", "storage-3")
	t.run()
	if len(removing()) != 0 {
		t.Fatal("too early")
	}
	t.condition(t.cluster().Status.Conditions, "FoundationDBReady", "True", "Degraded")
	state(6*time.Minute, "storage-1", "storage-2", "storage-3")
	t.run()
	if r := removing(); len(r) != 1 || r[0] != "storage-1" {
		t.Fatal(r)
	}
	if get(t, "m1", &corev1.Pod{}).Labels[leavingLabel] != "true" {
		t.Fatal("not marked as leaving")
	}
	// One at a time, and forgotten when done.
	t.run()
	t.condition(t.cluster().Status.Conditions, "FoundationDBReady", "True", "Degraded")
	state(-1, "storage-1", "storage-2", "storage-3", "storage-4")
	t.run()
	t.condition(t.cluster().Status.Conditions, "FoundationDBReady", "True", "Ready")
	state(0, "storage-2", "storage-3", "storage-4")
	t.run()
	if r := removing(); len(r) != 0 {
		t.Fatal(r)
	}
	t.condition(t.cluster().Status.Conditions, "FoundationDBReady", "True", "Ready")
}
