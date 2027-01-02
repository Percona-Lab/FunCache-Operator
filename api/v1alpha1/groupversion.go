// SPDX-License-Identifier: Apache-2.0

// Package v1alpha1 has the resources of the FunCache operator.
// +kubebuilder:object:generate=true
// +groupName=funcache.fundataworks.com
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	GroupVersion  = schema.GroupVersion{Group: "funcache.fundataworks.com", Version: "v1alpha1"}
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &FunCacheCluster{}, &FunCacheClusterList{}, &FunCacheServerGroup{}, &FunCacheServerGroupList{}, &FunCacheRules{}, &FunCacheRulesList{})
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})
	AddToScheme = SchemeBuilder.AddToScheme
)
