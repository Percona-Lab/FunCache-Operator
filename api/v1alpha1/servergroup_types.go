// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Conditions of a FunCacheServerGroup, besides Ready.
const (
	// The group is part of the configuration.
	ConditionAccepted = "Accepted"
	// All proxies use the configuration as it is now.
	ConditionApplied = "Applied"
	// The proxies have a primary server for the group.
	ConditionBackendReachable = "BackendReachable"
	// Changes in the database are followed. Only with invalidation.
	ConditionChangesFollowed = "ChangesFollowed"
)

// +kubebuilder:validation:Enum=mysql;postgresql;mongodb
type Protocol string

const (
	MySQL      Protocol = "mysql"
	PostgreSQL Protocol = "postgresql"
	MongoDB    Protocol = "mongodb"
)

// DefaultPort is where clients expect a database of this kind.
func (p Protocol) DefaultPort() int32 {
	return map[Protocol]int32{MySQL: 3306, PostgreSQL: 5432, MongoDB: 27017}[p]
}

// FunCacheServerGroupSpec is one database behind the tier: a server, or the members of a replication group.
// +kubebuilder:validation:XValidation:rule="self.protocol != 'mongodb' || !has(self.monitor)",message="mongodb needs no monitor: servers tell their role without a login"
// +kubebuilder:validation:XValidation:rule="self.protocol == 'mongodb' || has(self.monitor) || !has(self.backend.hosts) || size(self.backend.hosts) < 2",message="several hosts need monitor, to find out which one is the primary"
// +kubebuilder:validation:XValidation:rule="self.protocol == 'mongodb' || has(self.monitor) || !has(self.reads) || !self.reads.enabled",message="reads needs monitor, to find the replicas and how far they are behind"
// +kubebuilder:validation:XValidation:rule="!has(self.invalidation) || !self.invalidation.enabled || has(self.invalidation.credentialsSecretRef) || has(self.monitor)",message="invalidation needs an account that may read the log: set invalidation.credentialsSecretRef or monitor"
type FunCacheServerGroupSpec struct {
	// The FunCacheCluster that this group belongs to, in the same namespace.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="clusterRef cannot be changed"
	ClusterRef ClusterRef `json:"clusterRef"`

	// What FunCache has to speak. mysql also stands for MariaDB and Percona Server.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="protocol cannot be changed"
	Protocol Protocol `json:"protocol"`

	Backend BackendSpec `json:"backend"`

	// An account that finds out which server is the primary, and which replicas can be read.
	// +optional
	Monitor *AccountSpec `json:"monitor,omitempty"`

	// End results when their data changes.
	// +optional
	Invalidation *InvalidationSpec `json:"invalidation,omitempty"`

	// A second Service for sessions that read from replicas.
	// +optional
	Reads *ReadsSpec `json:"reads,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Expose ExposeSpec `json:"expose,omitempty"`

	// First values. Those that were changed live count more.
	// +optional
	Limits *LimitsSpec `json:"limits,omitempty"`

	// More settings of FunCache for this group, in TOML, as they would be below [[group]]. Settings that belong to the operator
	// are refused.
	// +optional
	Configuration string `json:"configuration,omitempty"`

	// What happens to rules, limits and usage in FoundationDB when the group is deleted. With Retain, a later group with the same
	// name has them again.
	// +kubebuilder:default=Delete
	// +optional
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
}

type ClusterRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// +kubebuilder:validation:XValidation:rule="has(self.hosts) != has(self.hostsFrom)",message="set one of hosts and hostsFrom"
type BackendSpec struct {
	// Where the database is, as host:port. Everything that the proxies can reach. The port can be left out if it is the usual one.
	// With monitor, a name that leads to several addresses, such as a headless Service, stands for all servers behind it.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MaxLength=300
	// +kubebuilder:validation:items:Pattern=`^(\[[0-9a-fA-F:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?$`
	// +optional
	Hosts []string `json:"hosts,omitempty"`
	// The same from a Secret or ConfigMap in which something else publishes the address; several with commas between them.
	// +optional
	HostsFrom *HostsSource `json:"hostsFrom,omitempty"`
	// +kubebuilder:default={}
	// +optional
	TLS BackendTLS `json:"tls,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.secretKeyRef) != has(self.configMapKeyRef)",message="set one of secretKeyRef and configMapKeyRef"
type HostsSource struct {
	// +optional
	SecretKeyRef *KeyRef `json:"secretKeyRef,omitempty"`
	// +optional
	ConfigMapKeyRef *KeyRef `json:"configMapKeyRef,omitempty"`
	// If the port has a key of its own.
	// +optional
	PortKey string `json:"portKey,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'verify' || has(self.caSecretRef)",message="mode verify needs caSecretRef"
type BackendTLS struct {
	// preferred and required encrypt without checking the certificate of the server; verify checks it.
	// +kubebuilder:validation:Enum=disabled;preferred;required;verify
	// +kubebuilder:default=preferred
	// +optional
	Mode string `json:"mode,omitempty"`
	// The certificate authority of the server.
	// +optional
	CASecretRef *KeyRef `json:"caSecretRef,omitempty"`
}

type AccountSpec struct {
	CredentialsSecretRef CredentialsRef `json:"credentialsSecretRef"`
}

type CredentialsRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:default=username
	// +optional
	UsernameKey string `json:"usernameKey,omitempty"`
	// +kubebuilder:default=password
	// +optional
	PasswordKey string `json:"passwordKey,omitempty"`
}

type InvalidationSpec struct {
	// +kubebuilder:default=true
	// +optional
	Enabled bool `json:"enabled"`
	// An account that may read the log of the database, and so all data. Without it, the account of monitor is used.
	// +optional
	CredentialsSecretRef *CredentialsRef `json:"credentialsSecretRef,omitempty"`
}

type ReadsSpec struct {
	// +kubebuilder:default=true
	// +optional
	Enabled bool `json:"enabled"`
	// Replicas that are further behind are left out.
	// +kubebuilder:default="10s"
	// +optional
	MaxLag metav1.Duration `json:"maxLag,omitempty"`
	// What to do if no replica can be used.
	// +kubebuilder:validation:Enum=primary;refuse
	// +kubebuilder:default=primary
	// +optional
	Fallback string `json:"fallback,omitempty"`
}

type ExposeSpec struct {
	// +kubebuilder:validation:Enum=ClusterIP;NodePort;LoadBalancer
	// +kubebuilder:default=ClusterIP
	// +optional
	Type corev1.ServiceType `json:"type,omitempty"`
	// The usual port of the database if empty.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
	// +optional
	Labels map[string]string `json:"labels,omitempty"`
	// +optional
	LoadBalancerSourceRanges []string `json:"loadBalancerSourceRanges,omitempty"`
}

// LimitsSpec without foundationdb holds for each proxy, with it for all together.
type LimitsSpec struct {
	// For all users of the group together.
	// +optional
	Group *Limits `json:"group,omitempty"`
	// For every user on its own.
	// +optional
	EveryUser *Limits `json:"everyUser,omitempty"`
}

type Limits struct {
	// +optional
	LocalSize *resource.Quantity `json:"localSize,omitempty"`
	// +optional
	SharedSize *resource.Quantity `json:"sharedSize,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxConnections *int64 `json:"maxConnections,omitempty"`
	// Queries on the database at the same time.
	// +kubebuilder:validation:Minimum=1
	// +optional
	DatabaseRunning *int64 `json:"databaseRunning,omitempty"`
	// Queries on the database per second.
	// +kubebuilder:validation:Minimum=1
	// +optional
	DatabaseQueries *int64 `json:"databaseQueries,omitempty"`
	// The longest run time of a query on the database.
	// +optional
	DatabaseTimeout *metav1.Duration `json:"databaseTimeout,omitempty"`
	// How long queries wait for one of the limits of the database before they fail. 10s if empty.
	// +optional
	DatabaseWait *metav1.Duration `json:"databaseWait,omitempty"`
	// Only count what the limits of the database would do.
	// +optional
	DatabaseTrial *bool `json:"databaseTrial,omitempty"`
	// What the cache does, in request units per second.
	// +kubebuilder:validation:Minimum=1
	// +optional
	RequestUnits *int64 `json:"requestUnits,omitempty"`
}

type FunCacheServerGroupStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +optional
	State State `json:"state,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// Where applications connect.
	// +optional
	Host string `json:"host,omitempty"`
	// +optional
	Port int32 `json:"port,omitempty"`
	// Where sessions for replicas connect.
	// +optional
	ReadsHost string `json:"readsHost,omitempty"`
	// The server that the proxies use as the primary.
	// +optional
	Primary string `json:"primary,omitempty"`
	// Ports of the proxies behind the Services.
	// +optional
	ProxyPort int32 `json:"proxyPort,omitempty"`
	// +optional
	ProxyReadsPort int32 `json:"proxyReadsPort,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// FunCacheServerGroup is a database behind a FunCacheCluster, with a Service of its own.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=fcg,categories=funcache
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterRef.name`
// +kubebuilder:printcolumn:name="Protocol",type=string,JSONPath=`.spec.protocol`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=`.status.host`
// +kubebuilder:printcolumn:name="Port",type=integer,JSONPath=`.status.port`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:printcolumn:name="Message",type=string,priority=1,JSONPath=`.status.message`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z]([a-z0-9-]*[a-z0-9])?$') && size(self.metadata.name) + size(self.spec.clusterRef.name) <= 56",message="the name has to start with a letter, without dots, and with the name of the cluster have at most 56 characters"
type FunCacheServerGroup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunCacheServerGroupSpec   `json:"spec"`
	Status FunCacheServerGroupStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FunCacheServerGroupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FunCacheServerGroup `json:"items"`
}
