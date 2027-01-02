// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// FunCacheRulesSpec says what may be cached and for how long, and what users and queries may do. Rules that somebody sets live
// stay beside these. Several resources can have rules for one group, but not the same ones.
type FunCacheRulesSpec struct {
	// The FunCacheServerGroup that the rules are for, in the same namespace.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="serverGroupRef cannot be changed"
	ServerGroupRef ServerGroupRef `json:"serverGroupRef"`

	// What to do if one of these rules was set live before: false reports a conflict and changes nothing, true takes it over.
	// Rules of another resource are never taken.
	// +optional
	TakeOver bool `json:"takeOver,omitempty"`

	// +listType=map
	// +listMapKey=name
	// +optional
	Tables []TableRule `json:"tables,omitempty"`
	// +listType=map
	// +listMapKey=name
	// +optional
	Users []UserRule `json:"users,omitempty"`
	// +optional
	Queries []QueryRule `json:"queries,omitempty"`

	// For all users of the group together. Counts more than limits of the FunCacheServerGroup.
	// +optional
	Limits *Limits `json:"limits,omitempty"`
	// For single users, or "*" for every user.
	// +listType=map
	// +listMapKey=name
	// +optional
	UserLimits []UserLimits `json:"userLimits,omitempty"`
}

type ServerGroupRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

type TableRule struct {
	// database.table, database.* or *. For PostgreSQL also database.schema.table and database.schema.*. The most specific counts.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// Data of this table may be this old. 0s: never cache.
	TTL metav1.Duration `json:"ttl"`
	// Changes of the table do not matter until a result is this old.
	// +optional
	MinTTL *metav1.Duration `json:"minTTL,omitempty"`
	// The limit also counts for rules for queries and for comments.
	// +optional
	Hard bool `json:"hard,omitempty"`
}

type UserRule struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// All queries of the user that can be cached may be this old. 0s: never cache.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`
	// +optional
	MinTTL *metav1.Duration `json:"minTTL,omitempty"`
	// Users with the same word here share results. Otherwise each user has its own.
	// +optional
	ShareGroup string `json:"shareGroup,omitempty"`
	// Ignore what the queries of this user say about caching in comments.
	// +optional
	IgnoreComments bool `json:"ignoreComments,omitempty"`
	// Never: no results from the cache in transactions. UntilWrite: until the first write.
	// +kubebuilder:validation:Enum=Never;UntilWrite
	// +optional
	InTransaction string `json:"inTransaction,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.id) != has(self.sql)",message="set one of sql and id"
// +kubebuilder:validation:XValidation:rule="!has(self.message) || (has(self.blocked) && self.blocked)",message="message is for blocked queries"
// +kubebuilder:validation:XValidation:rule="!has(self.databaseWait) || has(self.databaseRunning)",message="databaseWait needs databaseRunning"
type QueryRule struct {
	// The query, with ? or any values. Not for MongoDB.
	// +optional
	SQL string `json:"sql,omitempty"`
	// The default database of the sessions that run it.
	// +optional
	Database string `json:"database,omitempty"`
	// The 16 digits by which FunCache knows the query. They can be different in another release, so better use sql.
	// +kubebuilder:validation:Pattern=`^[0-9a-fA-F]{16}$`
	// +optional
	ID string `json:"id,omitempty"`
	// Results may be this old. 0s: never cache.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`
	// +optional
	MinTTL *metav1.Duration `json:"minTTL,omitempty"`
	// Make the result again before its time is over.
	// +optional
	Prefetch *bool `json:"prefetch,omitempty"`
	// Do not run it: clients get an error.
	// +optional
	Blocked bool `json:"blocked,omitempty"`
	// What the error says.
	// +kubebuilder:validation:MaxLength=300
	// +optional
	Message string `json:"message,omitempty"`
	// So often at the same time on the database. Others wait.
	// +kubebuilder:validation:Minimum=1
	// +optional
	DatabaseRunning *int64 `json:"databaseRunning,omitempty"`
	// How long they wait before they fail. 0s: as long as it takes.
	// +optional
	DatabaseWait *metav1.Duration `json:"databaseWait,omitempty"`
	// The longest run time. 0s: no limit.
	// +optional
	DatabaseTimeout *metav1.Duration `json:"databaseTimeout,omitempty"`
	// For people. The query itself if empty.
	// +optional
	Note string `json:"note,omitempty"`
}

type UserLimits struct {
	// +kubebuilder:validation:MinLength=1
	Name   string `json:"name"`
	Limits `json:",inline"`
}

type FunCacheRulesStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +optional
	State State `json:"state,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// The ids of spec.queries, in the same order.
	// +optional
	QueryIDs []string `json:"queryIDs,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// FunCacheRules are rules and limits for a FunCacheServerGroup, such as from files in Git.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=funcacherules,singular=funcacherules,shortName=fcr,categories=funcache
// +kubebuilder:printcolumn:name="Server group",type=string,JSONPath=`.spec.serverGroupRef.name`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:printcolumn:name="Message",type=string,priority=1,JSONPath=`.status.message`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 100",message="the name may have at most 100 characters"
type FunCacheRules struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunCacheRulesSpec   `json:"spec"`
	Status FunCacheRulesStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FunCacheRulesList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FunCacheRules `json:"items"`
}
