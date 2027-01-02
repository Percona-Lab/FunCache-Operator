// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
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
	"github.com/percona-lab/funcache-operator/internal/funcache"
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
	rec = &Reconciler{Client: k8s, Live: k8s, Scheme: s, Events: events.NewFakeRecorder(1000), states: fakes}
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
	s := get(t, "cache-node", &appsv1.StatefulSet{})
	if *s.Spec.Replicas != 3 || *s.Spec.Template.Spec.TerminationGracePeriodSeconds != 35+15 {
		t.Fatal(s.Spec)
	}
	m := get(t, "cache-config", &corev1.ConfigMap{}).Data
	t.has(m["node.toml"], "4294967296", "tier.cache", "ready_wait = '70000ms'")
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

	// Nobody is replaced for a new group either, as long as FunCache does not ask for it.
	t.must(t.create(strings.Replace(shop, "name: shop", "name: more", 1)))
	t.run()
	t.has(t.toml(), "'more'")
	if get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Template.Annotations[hashAnnotation] != hash {
		t.Fatal("a new group replaces the proxies")
	}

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

// What the proxies would say. Without an entry they use what they were given.
var said = map[string]*funcache.State{}
var given = map[string]funcache.Table{}

var fakes = Asker{
	Proxy: func(_ context.Context, _ *funcache.Admin, ip string) (*funcache.State, error) {
		if s := said[ip]; s != nil {
			return s, nil
		}
		return nil, errors.New("no answer")
	},
	Node: func(context.Context, *funcache.Admin, string) (*funcache.State, error) {
		return nil, errors.New("no answer")
	},
	SetRules: func(_ context.Context, _ *funcache.Admin, ip, group, owner string, rules funcache.Table, takeOver bool) ([]string, error) {
		if t, _ := rules["tables"].(funcache.Table); t["taken"] != nil && !takeOver {
			return nil, &funcache.Conflict{Rules: []string{"tables/taken"}, Why: "no"}
		}
		given[ip+" "+group+" "+owner] = rules
		return []string{"id"}, nil
	},
}

// proxy makes a pod that is ready.
func (t *test) proxy(name, ip string) {
	t.Helper()
	t.must(t.create("{apiVersion: v1, kind: Pod, metadata: {name: " + name + ", labels: {app.kubernetes.io/name: funcache, app.kubernetes.io/instance: cache, app.kubernetes.io/component: proxy}}, spec: {containers: [{name: a, image: b}]}}"))
	p := get(t, name, &corev1.Pod{})
	p.Status.PodIP = ip
	p.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	t.must(k8s.Status().Update(ctx, p))
}

// reports sets what a proxy says: that it uses the present file, or why not.
func (t *test) reports(ip, problem string, groups ...string) *funcache.State {
	s := &funcache.State{Version: "27.1.2"}
	s.Config.Seen = "sha256:" + hashOf([]byte(t.toml()))
	if problem == "" {
		s.Config.Applied = s.Config.Seen
	} else {
		s.Config.Error = &problem
	}
	for _, g := range groups {
		s.ServerGroups = append(s.ServerGroups, funcache.GroupState{Name: g, Primary: ptr("db1:3306")})
	}
	said[ip] = s
	return s
}

// scaled says that all proxies of the Deployment are there.
func (t *test) scaled() {
	t.Helper()
	d := get(t, "cache-proxy", &appsv1.Deployment{})
	n := *d.Spec.Replicas
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: n, ReadyReplicas: n, AvailableReplicas: n, UpdatedReplicas: n}
	t.must(k8s.Status().Update(ctx, d))
}

func (t *test) marker() string {
	return get(t, "cache-proxy", &appsv1.Deployment{}).Spec.Template.Annotations[hashAnnotation]
}

func TestSettingsAreAppliedWhileProxiesRun(tt *testing.T) {
	t := start(tt, "applied")
	t.must(t.create(standalone))
	t.must(t.create(shop))
	t.must(t.create(strings.Replace(shop, "name: shop", "name: blog", 1)))
	t.run()
	t.scaled()
	t.proxy("p1", "10.9.0.1")
	t.reports("10.9.0.1", "", "shop", "blog")
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Applied", "True", "Applied")
	if s := t.cluster().Status; s.State != v1.StateReady || s.Version != "27.1.2" || t.group("shop").Status.Primary != "db1:3306" {
		t.Fatal(s)
	}
	files := get(t, "p1", &corev1.Pod{}).Annotations[filesAnnotation]
	marker := t.marker()

	// A change: only its group waits for the proxies, and the kubelet hears of it.
	g := t.group("shop")
	g.Spec.Backend.Hosts = []string{"db2"}
	t.must(k8s.Update(ctx, g))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Applied", "False", "Applying")
	t.condition(t.group("blog").Status.Conditions, "Applied", "True", "Applied")
	if t.group("shop").Status.State != v1.StateUpdating || t.cluster().Status.State != v1.StateReady || get(t, "p1", &corev1.Pod{}).Annotations[filesAnnotation] == files {
		t.Fatal(t.group("shop").Status, t.cluster().Status)
	}
	t.reports("10.9.0.1", "", "shop", "blog")
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Applied", "True", "Applied")
	if t.marker() != marker {
		t.Fatal("the proxies were replaced")
	}

	// FunCache refuses what one group wants: that group goes back, and another one can still change.
	g = t.group("shop")
	g.Spec.Configuration = "colour = 5"
	t.must(k8s.Update(ctx, g))
	t.run()
	t.has(t.toml(), "colour")
	t.reports("10.9.0.1", "unknown field `colour`", "shop", "blog")
	g = t.group("blog")
	g.Spec.Backend.Hosts = []string{"db3"}
	t.must(k8s.Update(ctx, g))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "Refused")
	t.has(t.toml(), "db2:3306", "db3:3306")
	if strings.Contains(t.toml(), "colour") {
		t.Fatal(t.toml())
	}
	t.reports("10.9.0.1", "", "shop", "blog")
	for range 2 {
		t.run()
		if strings.Contains(t.toml(), "colour") {
			t.Fatal("tried again")
		}
	}
	t.has(t.group("shop").Status.Message, "colour", "from before")
	t.condition(t.group("blog").Status.Conditions, "Ready", "True", "Ready")
	g = t.group("shop")
	g.Spec.Configuration = ""
	t.must(k8s.Update(ctx, g))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "True", "Accepted")

	// The same for the settings of the cluster.
	t.reports("10.9.0.1", "", "shop", "blog")
	t.run()
	c := t.cluster()
	c.Spec.Configuration = "colour = 6"
	t.must(k8s.Update(ctx, c))
	t.run()
	t.reports("10.9.0.1", "unknown field", "shop", "blog")
	t.run()
	t.condition(t.cluster().Status.Conditions, "Ready", "False", "ConfigurationRefused")
	if strings.Contains(t.toml(), "colour") {
		t.Fatal(t.toml())
	}

	// Some settings need new proxies, once.
	c = t.cluster()
	c.Spec.Configuration = "threads = 2"
	t.must(k8s.Update(ctx, c))
	t.run()
	t.reports("10.9.0.1", "", "shop", "blog").Config.RestartNeeded = []string{"threads"}
	t.run()
	if t.marker() == marker {
		t.Fatal("the proxies were not replaced")
	}
	marker = t.marker()
	t.run()
	if t.marker() != marker {
		t.Fatal("replaced twice")
	}

	// Problems keep their code.
	t.scaled()
	s := t.reports("10.9.0.1", "", "shop", "blog")
	s.Problems = []funcache.Problem{{Code: "MemoryShort", Severity: "warning", Message: "close"}, {Code: "NoPrimary", Severity: "error", ServerGroup: ptr("shop"), Message: "none"}}
	t.must(t.create("{apiVersion: v1, kind: Secret, metadata: {name: mon}, stringData: {username: m, password: p}}"))
	g = t.group("shop")
	g.Spec.Monitor = &v1.AccountSpec{CredentialsSecretRef: v1.CredentialsRef{Name: "mon"}}
	t.must(k8s.Update(ctx, g))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "BackendReachable", "False", "NoPrimary")
	t.condition(t.cluster().Status.Conditions, "Healthy", "False", "MemoryShort")
	t.condition(t.cluster().Status.Conditions, "Ready", "True", "Ready")
}

// From 27.1.3 on, proxies work without the groups that are wrong, and name them.
func TestMistakesAreNamed(tt *testing.T) {
	t := start(tt, "named")
	t.must(t.create(standalone))
	for _, n := range []string{"shop", "blog", "news"} {
		x := strings.Replace(shop, "name: shop", "name: "+n, 1)
		if n == "news" {
			x = strings.Replace(x, "spec: {", "spec: {configuration: 'colour = 1', ", 1)
		}
		t.must(t.create(x))
	}
	t.run()
	t.has(t.toml(), "colour")
	t.scaled()
	t.proxy("p1", "10.9.5.1")
	wrong := func(s *funcache.State, groups ...string) {
		for _, g := range groups {
			s.Config.Errors = append(s.Config.Errors, funcache.ConfigError{ServerGroup: &g, Message: "group " + g + ": wrong"})
		}
	}
	// A new tier: the wrong one leaves, and the others are there.
	wrong(t.reports("10.9.5.1", "", "shop", "blog"), "news")
	t.run()
	t.condition(t.group("news").Status.Conditions, "Accepted", "False", "Refused")
	t.has(t.group("news").Status.Message, "group news: wrong")
	t.reports("10.9.5.1", "", "shop", "blog")
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Applied", "True", "Applied")
	if strings.Contains(t.toml(), "colour") || t.group("news").Status.State != v1.StateError {
		t.Fatal(t.toml())
	}

	// In a running one: back to what it had, for proxies that start later. What another one changes is used.
	change := func(name, host, more string) {
		g := t.group(name)
		g.Spec.Backend.Hosts, g.Spec.Configuration = []string{host}, more
		t.must(k8s.Update(ctx, g))
	}
	change("shop", "db2", "colour = 2")
	change("blog", "db3", "")
	t.run()
	wrong(t.reports("10.9.5.1", "", "shop", "blog"), "shop")
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "Refused")
	t.has(t.toml(), "db3:3306")
	if x := t.toml(); strings.Contains(x, "colour") || strings.Contains(x, "db2") {
		t.Fatal(x)
	}
	t.reports("10.9.5.1", "", "shop", "blog")
	t.run()
	t.condition(t.group("blog").Status.Conditions, "Applied", "True", "Applied")
	if x := t.toml(); strings.Contains(x, "colour") {
		t.Fatal(x)
	}
	change("shop", "db2", "")
	change("news", "db4", "")
	t.run()
	t.reports("10.9.5.1", "", "shop", "blog", "news")
	t.run()
	t.has(t.toml(), "db2:3306", "db3:3306", "db4:3306")
	t.condition(t.group("news").Status.Conditions, "Applied", "True", "Applied")

	// Refused as a whole: two at once, and the third one is innocent.
	change("shop", "db5", "colour = 3")
	change("blog", "db6", "")
	change("news", "db7", "colour = 3")
	t.run()
	wrong(t.reports("10.9.5.1", "group shop: wrong", "shop", "blog", "news"), "shop", "news")
	t.run()
	t.has(t.toml(), "db2:3306", "db6:3306", "db4:3306")
	t.condition(t.group("blog").Status.Conditions, "Accepted", "True", "Accepted")
	t.condition(t.group("news").Status.Conditions, "Accepted", "False", "Refused")
}

// A Secret that is overwritten with something else changes nothing.
func TestAuthorityThatIsNone(tt *testing.T) {
	t := start(tt, "authority")
	t.must(t.create(standalone))
	t.must(t.create("{apiVersion: v1, kind: Secret, metadata: {name: ca}, stringData: {ca.crt: nonsense}}"))
	t.must(t.create(strings.Replace(shop, "backend: {", "backend: {tls: {mode: verify, caSecretRef: {name: ca, key: ca.crt}}, ", 1)))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "ConfigurationInvalid")
	s := get(t, "ca", &corev1.Secret{})
	good := certificate(tt)
	s.Data["ca.crt"] = good
	t.must(k8s.Update(ctx, s))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "True", "Accepted")
	s.Data["ca.crt"] = append(bytes.Clone(good), "-----BEGIN CERTIFICATE-----\nMIIBdamaged!!\n-----END CERTIFICATE-----\n"...)
	t.must(k8s.Update(ctx, s))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Accepted", "False", "ConfigurationInvalid")
	if !bytes.Equal(get(t, "cache-files", &corev1.Secret{}).Data[funcache.FileKey("shop", funcache.CA)], good) {
		t.Fatal("the former one is gone")
	}
}

func certificate(t *testing.T) []byte {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	b, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b})
}

func TestDataOfAGroupGoesWithIt(tt *testing.T) {
	t := start(tt, "purge")
	t.must(t.create("{kind: FunCacheCluster, metadata: {name: cache}, spec: {image: 'x:1', foundationdb: {clusterFileFrom: {secretKeyRef: {name: f, key: f}}}}}"))
	t.must(t.create(shop))
	t.must(t.create(strings.Replace(shop, "metadata: {name: shop}, spec: {", "metadata: {name: kept}, spec: {deletionPolicy: Retain, ", 1)))
	t.run()
	t.proxy("p1", "10.9.1.1")
	t.reports("10.9.1.1", "", "shop", "kept")
	t.must(k8s.Delete(ctx, t.group("kept")))
	t.missing("kept", &v1.FunCacheServerGroup{})
	t.must(k8s.Delete(ctx, t.group("shop")))
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Ready", "False", "Draining")
	t.missing("shop-cache", &corev1.Service{})
	if strings.Contains(t.toml(), "'shop'") {
		t.Fatal(t.toml())
	}
	t.missing("cache-purge-shop", &batchv1.Job{})
	t.reports("10.9.1.1", "")
	t.run()
	j := get(t, "cache-purge-shop", &batchv1.Job{})
	t.has(strings.Join(j.Spec.Template.Spec.Containers[0].Args, " "), "-g shop purge", "--prefix purge.cache")
	t.run()
	t.condition(t.group("shop").Status.Conditions, "Ready", "False", "RemovingData")
	now := metav1.Now()
	j.Status = batchv1.JobStatus{StartTime: &now, CompletionTime: &now, Succeeded: 1, Conditions: []batchv1.JobCondition{
		{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue}, {Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}
	t.must(k8s.Status().Update(ctx, j))
	t.run()
	t.missing("shop", &v1.FunCacheServerGroup{})

	// Without its cluster, a group just goes.
	t.must(t.create(shop))
	t.run()
	t.must(k8s.Delete(ctx, t.cluster()))
	t.must(k8s.Delete(ctx, t.group("shop")))
	t.run()
	t.missing("shop", &v1.FunCacheServerGroup{})
}

func TestRules(tt *testing.T) {
	t := start(tt, "rules")
	r := &RulesReconciler{rec}
	sync := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: t.ns, Name: "r"}})
		t.must(err)
	}
	rules := func() *v1.FunCacheRules { return get(t, "r", &v1.FunCacheRules{}) }
	t.must(t.create(`{kind: FunCacheRules, metadata: {name: r}, spec: {serverGroupRef: {name: shop}, tables: [{name: taken, ttl: 30s}],
		queries: [{sql: 'select ?', database: d, ttl: 1m, databaseRunning: 2}], users: [{name: u, inTransaction: UntilWrite}], userLimits: [{name: '*', maxConnections: 5, databaseTimeout: 2s}]}}`))
	sync()
	t.condition(rules().Status.Conditions, "Ready", "False", "ServerGroupNotFound")
	t.must(t.create(standalone))
	t.must(t.create(shop))
	t.run()
	sync()
	t.condition(rules().Status.Conditions, "Ready", "False", "WaitingForProxies")
	for _, p := range []string{"1", "2"} {
		t.proxy("p"+p, "10.9.2."+p)
		t.reports("10.9.2."+p, "", "shop")
	}
	sync()
	t.condition(rules().Status.Conditions, "Ready", "False", "Conflict")
	x := rules()
	x.Spec.TakeOver = true
	t.must(k8s.Update(ctx, x))
	sync()
	t.condition(rules().Status.Conditions, "Ready", "True", "Synced")
	if x := rules().Status.QueryIDs; len(x) != 1 || x[0] != "id" {
		t.Fatal(x)
	}
	// Each proxy on its own needs them.
	for _, p := range []string{"1", "2"} {
		b, _ := json.Marshal(given["10.9.2."+p+" shop k8s:rules/r"])
		want := `{"queries":[{"database":"d","database_running":2,"sql":"select ?","ttl":"60000ms"}],"tables":{"taken":{"ttl":"30000ms"}},` +
			`"user_quotas":{"*":{"database_timeout":"2000ms","max_connections":5}},"users":{"u":{"in_transaction":"until_write"}}}`
		if string(b) != want {
			t.Fatalf("%s\n%s", b, want)
		}
	}
	t.must(k8s.Delete(ctx, rules()))
	rules()
	sync()
	t.missing("r", &v1.FunCacheRules{})
	if len(given["10.9.2.1 shop k8s:rules/r"]) != 0 {
		t.Fatal("the rules stay in FunCache")
	}
	for y, want := range map[string]string{
		"queries: [{ttl: 1s}]":                                  "one of sql and id",
		"queries: [{sql: a, message: m}]":                       "for blocked queries",
		"queries: [{sql: a, databaseWait: 1s}]":                 "needs databaseRunning",
		"tables: [{name: a, ttl: 1s}, {name: a, ttl: 2s}]":      "Duplicate",
		"queries: [{sql: a, blocked: true, message: 'use v2'}]": "",
	} {
		err := t.create("{kind: FunCacheRules, metadata: {name: v}, spec: {serverGroupRef: {name: shop}, " + y + "}}")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Error(y, err)
		}
	}
}
