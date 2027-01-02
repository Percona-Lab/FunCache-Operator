// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Conditions of a FunCacheCluster.
const (
	// Everything is as it was asked for, and works.
	ConditionReady = "Ready"
	// Applications can connect.
	ConditionAvailable = "Available"
	// Pods are being started, replaced or removed.
	ConditionProgressing       = "Progressing"
	ConditionFoundationDBReady = "FoundationDBReady"
	ConditionTLSReady          = "TLSReady"
	// Proxies and cache nodes report no problem of their own. Those of a database are at its group.
	ConditionHealthy = "Healthy"
)

// State is the short form for people and for tools that know other operators.
// +kubebuilder:validation:Enum=initializing;ready;updating;paused;stopping;error
type State string

const (
	StateInitializing State = "initializing"
	StateReady        State = "ready"
	StateUpdating     State = "updating"
	StatePaused       State = "paused"
	StateStopping     State = "stopping"
	StateError        State = "error"
)

// FunCacheClusterSpec describes the tier: proxies, cache nodes, and how they find each other.
// +kubebuilder:validation:XValidation:rule="!has(self.admin) || !has(self.admin.tls) || !self.admin.tls || !has(self.tls) || !has(self.tls.mode) || self.tls.mode != 'Off'",message="admin.tls needs a certificate: tls.mode is Off"
// +kubebuilder:validation:XValidation:rule="!has(self.cacheNodes) || self.cacheNodes.size == 0 || has(self.foundationdb)",message="cacheNodes need foundationdb: the proxies find the nodes there. Without both, each proxy has a cache of its own"
type FunCacheClusterSpec struct {
	// The release of the operator that this resource was written for. Filled in by the operator if empty. A newer operator
	// keeps to what that release did until you raise it, so that updating the operator restarts nothing.
	// +optional
	CRVersion string `json:"crVersion,omitempty"`

	// The image of FunCache, for proxies and cache nodes.
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`
	// +optional
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`
	// +optional
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// Stop all proxies and cache nodes, and keep everything that is declared. Applications cannot reach their databases
	// through the tier meanwhile.
	// +optional
	Pause bool `json:"pause,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Proxy ProxySpec `json:"proxy,omitempty"`

	// Servers that keep results for all proxies. Needs foundationdb.
	// +optional
	CacheNodes *CacheNodesSpec `json:"cacheNodes,omitempty"`

	// Coordinates proxies and cache nodes: one set of rules and limits, and one shared cache. Without it, every proxy is on
	// its own: several work side by side, each with its own cache, rules and limits.
	// +optional
	FoundationDB *FoundationDBSpec `json:"foundationdb,omitempty"`

	// TLS between applications and proxies.
	// +kubebuilder:default={}
	// +optional
	TLS TLSSpec `json:"tls,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Admin AdminSpec `json:"admin,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Monitoring MonitoringSpec `json:"monitoring,omitempty"`

	// +kubebuilder:default={}
	// +optional
	NetworkPolicy NetworkPolicySpec `json:"networkPolicy,omitempty"`

	// JSON: one object for each line of the log.
	// +kubebuilder:validation:Enum=Text;JSON
	// +kubebuilder:default=Text
	// +optional
	LogFormat string `json:"logFormat,omitempty"`

	// More settings of FunCache, in TOML, for proxies and cache nodes. Settings that belong to the operator are refused.
	// +optional
	Configuration string `json:"configuration,omitempty"`
}

// PodSettings are the same for all kinds of pods.
type PodSettings struct {
	// Calculated from the sizes of the caches and the number of connections if empty.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	// +optional
	Affinity *corev1.Affinity `json:"affinity,omitempty"`
	// Spread pods over this label of the Kubernetes nodes, as far as possible. "none" leaves it to the scheduler. Ignored with
	// affinity or topologySpreadConstraints.
	// +kubebuilder:default="kubernetes.io/hostname"
	// +optional
	AntiAffinityTopologyKey string `json:"antiAffinityTopologyKey,omitempty"`
	// +optional
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// +optional
	PriorityClassName string `json:"priorityClassName,omitempty"`
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
	// Additional labels of the pods.
	// +optional
	Labels map[string]string `json:"labels,omitempty"`
	// Additional annotations of the pods.
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
	// Applied last to the template of the pods, as a strategic merge patch: for everything that has no field here.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +optional
	PodTemplatePatch *runtime.RawExtension `json:"podTemplatePatch,omitempty"`
}

type ProxySpec struct {
	PodSettings `json:",inline"`

	// +kubebuilder:default=3
	// +kubebuilder:validation:Minimum=1
	// +optional
	Size *int32 `json:"size,omitempty"`

	// Memory for results in each proxy.
	// +kubebuilder:default="256Mi"
	// +optional
	LocalCache resource.Quantity `json:"localCache,omitempty"`

	// For each proxy.
	// +kubebuilder:default=5000
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxConnections int32 `json:"maxConnections,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Drain DrainSpec `json:"drain,omitempty"`

	// Close connections that are older, between two transactions, so that connection pools also use proxies that were added. Never
	// if empty.
	// +optional
	ConnectionMaxAge *metav1.Duration `json:"connectionMaxAge,omitempty"`
}

// DrainSpec says how a proxy stops.
type DrainSpec struct {
	// Go on as before for this long, while load balancers learn that this proxy is going.
	// +kubebuilder:default="10s"
	// +optional
	Delay metav1.Duration `json:"delay,omitempty"`
	// Then close connections between transactions, and cut the rest after this time.
	// +kubebuilder:default="60s"
	// +optional
	Timeout metav1.Duration `json:"timeout,omitempty"`
}

type CacheNodesSpec struct {
	PodSettings `json:",inline"`

	// +kubebuilder:default=3
	// +kubebuilder:validation:Minimum=0
	// +optional
	Size *int32 `json:"size,omitempty"`

	// For results, in each node. The limit of the container is calculated from it.
	// +kubebuilder:default="1Gi"
	// +optional
	Memory resource.Quantity `json:"memory,omitempty"`

	// How long a node may hand its results to the others when it stops. Calculated from memory if empty.
	// +optional
	LeaveTime *metav1.Duration `json:"leaveTime,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="[has(self.managed), has(self.clusterRef), has(self.clusterFileFrom)].filter(x, x).size() == 1",message="set exactly one of managed, clusterRef and clusterFileFrom"
type FoundationDBSpec struct {
	// Run a small cluster for this tier, with the FoundationDB operator, which must be installed.
	// +optional
	Managed *ManagedFoundationDB `json:"managed,omitempty"`
	// A FoundationDBCluster in the same namespace that exists already.
	// +optional
	ClusterRef *corev1.LocalObjectReference `json:"clusterRef,omitempty"`
	// The cluster file of any FoundationDB cluster.
	// +optional
	ClusterFileFrom *ClusterFileSource `json:"clusterFileFrom,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.secretKeyRef) != has(self.configMapKeyRef)",message="set one of secretKeyRef and configMapKeyRef"
type ClusterFileSource struct {
	// +optional
	SecretKeyRef *KeyRef `json:"secretKeyRef,omitempty"`
	// +optional
	ConfigMapKeyRef *KeyRef `json:"configMapKeyRef,omitempty"`
}

// KeyRef is a key in a Secret or a ConfigMap of the same namespace.
type KeyRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
}

// +kubebuilder:validation:Enum=single;double;triple
type Redundancy string

// +kubebuilder:validation:Enum=Retain;Delete
type DeletionPolicy string

type ManagedFoundationDB struct {
	// double: two copies on three machines, goes on without one of them. triple: three copies on five machines, goes on without
	// two. single: one copy on one machine, for tests.
	// +kubebuilder:default=double
	// +optional
	Redundancy Redundancy `json:"redundancy,omitempty"`
	// The image of FunCache must have a client library of the same version, up to the second number.
	// +kubebuilder:default="8.0.1"
	// +optional
	Version string `json:"version,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Storage StorageSpec `json:"storage,omitempty"`
	// Of each member.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// Replace a member that has failed for this long. If its machine has left the Kubernetes cluster, 5 minutes are enough.
	// +kubebuilder:default="2h"
	// +optional
	ReplaceAfter metav1.Duration `json:"replaceAfter,omitempty"`
	// What happens to the FoundationDBCluster, and with it to rules, limits and usage, when the FunCacheCluster is deleted.
	// +kubebuilder:default=Retain
	// +optional
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
}

type StorageSpec struct {
	// +kubebuilder:default="10Gi"
	// +optional
	Size resource.Quantity `json:"size,omitempty"`
	// +optional
	StorageClassName *string `json:"storageClassName,omitempty"`
}

// +kubebuilder:validation:Enum=Auto;Secret;Off
type TLSMode string

const (
	TLSAuto   TLSMode = "Auto"
	TLSSecret TLSMode = "Secret"
	TLSOff    TLSMode = "Off"
)

// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'Secret' || has(self.secretName)",message="mode Secret needs secretName"
// +kubebuilder:validation:XValidation:rule="!has(self.issuerRef) || !has(self.mode) || self.mode == 'Auto'",message="issuerRef is for mode Auto"
type TLSSpec struct {
	// Auto: cert-manager makes the certificate if issuerRef is set, otherwise an authority that the operator creates. Secret: you
	// do. Off: clients connect without encryption.
	// +kubebuilder:default=Auto
	// +optional
	Mode TLSMode `json:"mode,omitempty"`
	// A Secret with tls.crt and tls.key, for mode Secret.
	// +optional
	SecretName string `json:"secretName,omitempty"`
	// An Issuer or ClusterIssuer of cert-manager.
	// +optional
	IssuerRef *IssuerRef `json:"issuerRef,omitempty"`
}

type IssuerRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:default=Issuer
	// +optional
	Kind string `json:"kind,omitempty"`
	// +kubebuilder:default="cert-manager.io"
	// +optional
	Group string `json:"group,omitempty"`
}

type AdminSpec struct {
	// Tools for AI assistants: read lets them look, full also lets those with the full token change rules.
	// +kubebuilder:validation:Enum=full;read;"off"
	// +kubebuilder:default=read
	// +optional
	MCP string `json:"mcp,omitempty"`
	// TLS for the admin interface and the metrics of the proxies, with the certificate from tls. Otherwise tokens cross the network
	// of the cluster as they are.
	// +optional
	TLS bool `json:"tls,omitempty"`
}

type MonitoringSpec struct {
	// Auto: make a PodMonitor if the Prometheus operator is installed.
	// +kubebuilder:validation:Enum=Auto;"Off"
	// +kubebuilder:default=Auto
	// +optional
	PodMonitor string `json:"podMonitor,omitempty"`
	// Labels by which your Prometheus finds the PodMonitor.
	// +optional
	PodMonitorLabels map[string]string `json:"podMonitorLabels,omitempty"`
}

type NetworkPolicySpec struct {
	// Only proxies and cache nodes reach the cache nodes and a managed FoundationDB, where the results and rules of all server
	// groups are. Needs a network plugin that enforces policies.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// ComponentStatus counts pods.
type ComponentStatus struct {
	// +optional
	Size int32 `json:"size"`
	// +optional
	Ready int32 `json:"ready"`
	// +optional
	Updated int32 `json:"updated"`
	// For kubectl scale and autoscalers.
	// +optional
	Selector string `json:"selector,omitempty"`
	// The image that all pods run, or that they are changing from.
	// +optional
	Image string `json:"image,omitempty"`
}

type FunCacheClusterStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +optional
	State State `json:"state,omitempty"`
	// What is wrong or being waited for, in one sentence.
	// +optional
	Message string `json:"message,omitempty"`
	// Standalone: each proxy on its own. Coordinated: with FoundationDB.
	// +optional
	Mode string `json:"mode,omitempty"`
	// The version that the proxies report.
	// +optional
	Version string `json:"version,omitempty"`
	// +optional
	Proxy ComponentStatus `json:"proxy,omitempty"`
	// +optional
	CacheNodes ComponentStatus `json:"cacheNodes,omitempty"`
	// +optional
	ServerGroups int32 `json:"serverGroups,omitempty"`
	// The port that was given out last. A port is not used again soon, so that no client of one group can reach another.
	// +optional
	LastPort int32 `json:"lastPort,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// FunCacheCluster is a caching tier for databases that run anywhere.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:subresource:scale:specpath=.spec.proxy.size,statuspath=.status.proxy.size,selectorpath=.status.proxy.selector
// +kubebuilder:resource:shortName=fcc,categories=funcache
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Mode",type=string,JSONPath=`.status.mode`
// +kubebuilder:printcolumn:name="Proxies",type=integer,JSONPath=`.status.proxy.ready`
// +kubebuilder:printcolumn:name="Nodes",type=integer,JSONPath=`.status.cacheNodes.ready`
// +kubebuilder:printcolumn:name="Groups",type=integer,JSONPath=`.status.serverGroups`
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.status.version`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:printcolumn:name="Message",type=string,priority=1,JSONPath=`.status.message`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="the name may have at most 40 characters"
type FunCacheCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunCacheClusterSpec   `json:"spec"`
	Status FunCacheClusterStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FunCacheClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FunCacheCluster `json:"items"`
}
