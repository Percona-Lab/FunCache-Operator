// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
)

const day = 24 * time.Hour

// names under which applications connect.
func (p *pass) names() []string {
	var out []string
	for _, g := range p.groups {
		for _, n := range []string{"", "-reads"} {
			if n != "" && !g.reads() {
				continue
			}
			h := g.g.Name + "-" + p.c.Name + n
			ns := p.c.Namespace
			out = append(out, h, h+"."+ns, h+"."+ns+".svc", h+"."+ns+".svc.cluster.local")
		}
	}
	slices.Sort(out)
	return out
}

// certificate gives the name of the Secret with the certificate of the proxies, and what is in it. Empty: none yet.
func (p *pass) certificate(ctx context.Context) (string, []byte, error) {
	t := &p.c.Spec.TLS
	secret := func(name string) ([]byte, error) {
		s := &corev1.Secret{}
		if err := p.Live.Get(ctx, p.key(name), s); err != nil {
			return nil, err
		}
		if _, err := tls.X509KeyPair(s.Data["tls.crt"], s.Data["tls.key"]); err != nil {
			return nil, fmt.Errorf("Secret %s: %w", name, err)
		}
		return s.Data["tls.crt"], nil
	}
	name := p.c.Name + "-tls"
	switch {
	case t.Mode == v1.TLSOff:
		return "", nil, nil
	case t.Mode == v1.TLSSecret:
		name = t.SecretName
	case t.IssuerRef != nil:
		name = p.c.Name + "-cert"
		c := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
			"secretName": name,
			"dnsNames":   anys(p.names()),
			"issuerRef":  map[string]any{"name": t.IssuerRef.Name, "kind": t.IssuerRef.Kind, "group": t.IssuerRef.Group},
			"usages":     []any{"server auth", "digital signature"},
		}}}
		c.SetAPIVersion("cert-manager.io/v1")
		c.SetKind("Certificate")
		c.SetNamespace(p.c.Namespace)
		c.SetName(name)
		c.SetLabels(p.labels(""))
		if len(p.groups) > 0 {
			if err := p.apply(ctx, c, p.c); meta.IsNoMatchError(err) {
				p.say(v1.ConditionTLSReady, false, "CertManagerMissing", "tls.issuerRef needs cert-manager, which is not installed")
				return "", nil, nil
			} else if err != nil {
				return "", nil, err
			}
		}
	default:
		if err := p.ownCertificate(ctx, name); err != nil {
			return "", nil, err
		}
	}
	crt, err := secret(name)
	if apierrors.IsNotFound(err) {
		p.say(v1.ConditionTLSReady, false, "WaitingForCertificate", "there is no Secret %s yet", name)
		return "", nil, nil
	}
	if err != nil {
		p.say(v1.ConditionTLSReady, false, "CertificateInvalid", "%s", err)
		return "", nil, nil
	}
	b, _ := pem.Decode(crt)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return "", nil, err
	}
	if time.Now().After(c.NotAfter) {
		p.say(v1.ConditionTLSReady, false, "CertificateExpired", "the certificate in Secret %s ended on %s", name, c.NotAfter.Format(time.DateOnly))
	} else {
		p.say(v1.ConditionTLSReady, true, "Ready", "valid until %s", c.NotAfter.Format(time.DateOnly))
	}
	return name, crt, nil
}

// ownCertificate is signed by an authority for this cluster alone, and renewed 30 days before its end. The authority is
// in the same Secret as ca.crt, for clients that check the server.
func (p *pass) ownCertificate(ctx context.Context, name string) error {
	ca, err := p.authority(ctx)
	if err != nil {
		return err
	}
	old := &corev1.Secret{}
	err = p.Live.Get(ctx, p.key(name), old)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	names := p.names()
	if pair, err := tls.X509KeyPair(old.Data["tls.crt"], old.Data["tls.key"]); err == nil {
		if c := pair.Leaf; c != nil && slices.Equal(slices.Sorted(slices.Values(c.DNSNames)), names) && time.Until(c.NotAfter) > 30*day &&
			bytes.Equal(old.Data["ca.crt"], ca.pem) {
			return nil
		}
	}
	crt, key, err := sign(&x509.Certificate{Subject: pkix.Name{CommonName: "FunCache " + p.c.Name}, DNSNames: names,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}, 365*day, ca)
	if err != nil {
		return err
	}
	return p.apply(ctx, &corev1.Secret{ObjectMeta: p.meta(name, ""), Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{"tls.crt": crt, "tls.key": key, "ca.crt": ca.pem}}, p.c)
}

type authority struct {
	crt *x509.Certificate
	key any
	pem []byte
}

func (p *pass) authority(ctx context.Context) (*authority, error) {
	name := p.c.Name + "-ca"
	s := &corev1.Secret{}
	err := p.Live.Get(ctx, p.key(name), s)
	if apierrors.IsNotFound(err) {
		crt, key, err := sign(&x509.Certificate{Subject: pkix.Name{CommonName: "FunCache " + p.c.Namespace + "/" + p.c.Name + " CA"},
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}, 3650*day, nil)
		if err != nil {
			return nil, err
		}
		s = &corev1.Secret{ObjectMeta: p.meta(name, ""), Type: corev1.SecretTypeTLS, Data: map[string][]byte{"tls.crt": crt, "tls.key": key}}
		s.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(p.c, v1.GroupVersion.WithKind("FunCacheCluster"))}
		if err := p.Create(ctx, s); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(s.Data["tls.crt"], s.Data["tls.key"])
	if err != nil {
		return nil, fmt.Errorf("Secret %s: %w", name, err)
	}
	return &authority{pair.Leaf, pair.PrivateKey, s.Data["tls.crt"]}, nil
}

func sign(t *x509.Certificate, life time.Duration, by *authority) (crt, key []byte, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if t.SerialNumber, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127)); err != nil {
		return nil, nil, err
	}
	// Clocks are not always right.
	t.NotBefore, t.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(life)
	parent, signer := t, any(k)
	if by != nil {
		parent, signer = by.crt, by.key
	}
	der, err := x509.CreateCertificate(rand.Reader, t, parent, k.Public(), signer)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), err
}

func anys(s []string) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}
