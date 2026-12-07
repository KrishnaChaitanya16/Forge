// Command operator runs the Forge Environment controller and lifecycle manager.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/capacity"
	"github.com/KrishnaChaitanya16/Forge/pkg/controller"
	"github.com/KrishnaChaitanya16/Forge/pkg/lifecycle"
	"github.com/KrishnaChaitanya16/Forge/pkg/provisioner"
)

func main() {
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("setup")

	if err := run(); err != nil {
		log.Error(err, "operator exited")
		os.Exit(1)
	}
}

func run() error {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return fmt.Errorf("add client-go scheme: %w", err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return fmt.Errorf("add forge scheme: %w", err)
	}

	var (
		domain           string
		gatewayNamespace string
		registry         string
		maxActive        int
	)
	// Flags match charts/forge/templates/operator-deployment.yaml.
	flag.StringVar(&domain, "domain", "", "preview URL domain suffix; must match the gateway's --domain")
	flag.StringVar(&gatewayNamespace, "gateway-namespace", "forge-system", "namespace the gateway runs in")
	flag.StringVar(&registry, "registry", "host.minikube.internal:5000", "registry address as seen from inside the cluster")
	flag.IntVar(&maxActive, "max-active", 10, "maximum concurrently active environments")
	flag.Parse()
	if domain == "" {
		return fmt.Errorf("--domain must be set")
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: ":8080"},
		HealthProbeBindAddress: ":8081",
		LeaderElection:         true,
		LeaderElectionID:       "forge-operator-leader",
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}

	// The capacity worker is the single goroutine that makes admission decisions. It
	// runs under the manager (leader-elected, like the reconciler that calls it), so
	// it stops cleanly on shutdown.
	worker := capacity.NewWorker(mgr.GetClient(), maxActive)
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		worker.Run(ctx)
		return nil
	})); err != nil {
		return fmt.Errorf("add capacity worker: %w", err)
	}

	if err := (&controller.EnvironmentReconciler{
		Client:         mgr.GetClient(),
		Domain:         domain,
		Provisioner:    provisioner.New(mgr.GetClient(), gatewayNamespace, registry),
		CapacityWorker: worker,
		Recorder:       mgr.GetEventRecorderFor("forge-operator"),
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup controller: %w", err)
	}
	if err := mgr.Add(lifecycle.NewManager(mgr.GetClient(), lifecycle.DefaultInterval)); err != nil {
		return fmt.Errorf("add lifecycle manager: %w", err)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}

	return mgr.Start(context.Background())
}
