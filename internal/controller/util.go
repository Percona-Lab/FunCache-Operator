// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"errors"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8sintstr "k8s.io/apimachinery/pkg/util/intstr"
)

func intstr(n int) k8sintstr.IntOrString { return k8sintstr.FromInt32(int32(n)) }

func ptr[T any](v T) *T { return &v }

func join(errs ...error) error { return errors.Join(errs...) }

func ports(n ...int) []networkingv1.NetworkPolicyPort {
	tcp := corev1.ProtocolTCP
	var out []networkingv1.NetworkPolicyPort
	for _, x := range n {
		v := intstr(x)
		out = append(out, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: &v})
	}
	return out
}
