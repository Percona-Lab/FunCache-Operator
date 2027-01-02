// SPDX-License-Identifier: Apache-2.0

// The FunCache operator.
package main

import (
	"flag"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
	"github.com/percona-lab/funcache-operator/internal/controller"
)

func main() {
	metrics := flag.String("metrics-bind-address", ":8080", "address for metrics, 0 for none")
	health := flag.String("health-probe-bind-address", ":8081", "address for health checks")
	elect := flag.Bool("leader-elect", true, "let only one of several operators work")
	opts := zap.Options{}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	log := ctrl.Log.WithName("setup")
	fail := func(err error, what string) {
		if err != nil {
			log.Error(err, what)
			os.Exit(1)
		}
	}
	scheme := runtime.NewScheme()
	fail(clientgoscheme.AddToScheme(scheme), "scheme")
	fail(v1.AddToScheme(scheme), "scheme")

	// Empty: all namespaces.
	var only map[string]cache.Config
	for _, n := range strings.Split(os.Getenv("WATCH_NAMESPACE"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			if only == nil {
				only = map[string]cache.Config{}
			}
			only[n] = cache.Config{}
		}
	}
	m, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme: scheme, Metrics: server.Options{BindAddress: *metrics}, HealthProbeBindAddress: *health,
		LeaderElection: *elect, LeaderElectionID: "funcache-operator.fundataworks.com", LeaderElectionReleaseOnCancel: true,
		Cache: cache.Options{DefaultNamespaces: only},
		// Secrets are read one by one, so the operator needs no right to list them.
		Client: client.Options{Cache: &client.CacheOptions{DisableFor: []client.Object{&corev1.Secret{}, &corev1.ConfigMap{}}}},
	})
	fail(err, "manager")
	r := controller.New(controller.Reconciler{Client: m.GetClient(), Live: m.GetAPIReader(), Scheme: scheme, Events: m.GetEventRecorder("funcache-operator"),
		FDBOperatorNamespace: os.Getenv("FDB_OPERATOR_NAMESPACE"), Namespace: os.Getenv("POD_NAMESPACE")})
	fail(r.SetupWithManager(m), "controller")
	fail((&controller.RulesReconciler{Reconciler: r}).SetupWithManager(m), "controller of rules")
	fail(m.AddHealthzCheck("live", healthz.Ping), "health")
	fail(m.AddReadyzCheck("ready", healthz.Ping), "health")
	log.Info("starting", "version", controller.Version, "namespaces", os.Getenv("WATCH_NAMESPACE"))
	fail(m.Start(ctrl.SetupSignalHandler()), "ended")
}
